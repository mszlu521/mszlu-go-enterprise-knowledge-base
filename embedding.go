package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	embeddingDimensions = 1024
	embeddingBatchSize  = 32
	embeddingMaxChunks  = 5000
	embeddingMaxText    = 16 << 10
	embeddingMaxBody    = 2 << 20
	defaultOllamaModel  = "bge-m3"
)

type EmbeddingProvider interface {
	Embed(context.Context, []string) ([][]float64, error)
}

type OllamaEmbedder struct {
	endpoint string
	model    string
	client   *http.Client
}

type ollamaEmbedRequest struct {
	Model string   `json:"model"`
	Input []string `json:"input"`
}

type ollamaEmbedResponse struct {
	Model      string      `json:"model"`
	Embeddings [][]float64 `json:"embeddings"`
}

func NewOllamaEmbedder(endpoint, model string) (*OllamaEmbedder, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path != "/api/embed" || parsed.Port() == "" {
		return nil, errors.New("embedding endpoint must be an HTTP /api/embed URL on loopback")
	}
	host := strings.ToLower(parsed.Hostname())
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, errors.New("embedding endpoint must use loopback")
	}
	if strings.TrimSpace(model) == "" || len(model) > 128 {
		return nil, errors.New("embedding model must contain 1 to 128 characters")
	}
	return &OllamaEmbedder{
		endpoint: endpoint,
		model:    model,
		client: &http.Client{
			Timeout: 90 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

func (e *OllamaEmbedder) Embed(ctx context.Context, input []string) ([][]float64, error) {
	if e == nil || e.client == nil || ctx == nil || len(input) == 0 || len(input) > embeddingBatchSize {
		return nil, errors.New("embedding client or input batch is invalid")
	}
	for _, text := range input {
		if strings.TrimSpace(text) == "" || len(text) > embeddingMaxText {
			return nil, errors.New("embedding text must contain 1 to 16384 bytes")
		}
	}
	body, err := json.Marshal(ollamaEmbedRequest{Model: e.model, Input: input})
	if err != nil || len(body) > embeddingMaxBody {
		return nil, errors.New("embedding request exceeds 2 MiB")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, errors.New("cannot create embedding request")
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := e.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call local embedding service: %w", err)
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, embeddingMaxBody+1))
	if err != nil || len(raw) > embeddingMaxBody {
		return nil, errors.New("embedding response is unreadable or exceeds 2 MiB")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedding service returned HTTP %d", response.StatusCode)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	var decoded ollamaEmbedResponse
	if err := decoder.Decode(&decoded); err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("embedding response JSON is invalid")
	}
	if decoded.Model != e.model || len(decoded.Embeddings) != len(input) {
		return nil, errors.New("embedding model or vector count does not match request")
	}
	for _, vector := range decoded.Embeddings {
		if err := validateEmbeddingVector(vector); err != nil {
			return nil, err
		}
	}
	return decoded.Embeddings, nil
}

func validateEmbeddingVector(vector []float64) error {
	if len(vector) != embeddingDimensions {
		return fmt.Errorf("embedding has %d dimensions; want %d", len(vector), embeddingDimensions)
	}
	var norm float64
	for _, value := range vector {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return errors.New("embedding contains a non-finite value")
		}
		norm += value * value
	}
	if norm == 0 || math.IsInf(norm, 0) {
		return errors.New("embedding vector has no finite non-zero norm")
	}
	return nil
}

func vectorLiteral(vector []float64) (string, error) {
	if err := validateEmbeddingVector(vector); err != nil {
		return "", err
	}
	var builder strings.Builder
	builder.Grow(len(vector) * 8)
	builder.WriteByte('[')
	for i, value := range vector {
		if i > 0 {
			builder.WriteByte(',')
		}
		builder.WriteString(strconv.FormatFloat(value, 'g', -1, 64))
	}
	builder.WriteByte(']')
	return builder.String(), nil
}

type indexChunk struct {
	id   string
	body string
}

func IndexActiveChunkEmbeddings(ctx context.Context, pool *pgxpool.Pool, provider EmbeddingProvider, modelID string) (int, error) {
	if ctx == nil || pool == nil || provider == nil || strings.TrimSpace(modelID) == "" || len(modelID) > 128 {
		return 0, errors.New("context, database, embedding provider and model ID are required")
	}
	rows, err := pool.Query(ctx, `
SELECT c.chunk_id, c.body
FROM kb_chunks c
JOIN kb_documents d ON d.tenant = c.tenant AND d.document_id = c.document_id AND d.version = c.version
WHERE d.state = 'active'
ORDER BY c.chunk_id`)
	if err != nil {
		return 0, fmt.Errorf("load active chunks for embedding: %w", err)
	}
	chunks := make([]indexChunk, 0)
	for rows.Next() {
		var chunk indexChunk
		if err := rows.Scan(&chunk.id, &chunk.body); err != nil {
			rows.Close()
			return 0, fmt.Errorf("read chunk for embedding: %w", err)
		}
		chunks = append(chunks, chunk)
		if len(chunks) > embeddingMaxChunks {
			rows.Close()
			return 0, fmt.Errorf("active chunk count exceeds teaching limit %d", embeddingMaxChunks)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return 0, fmt.Errorf("iterate chunks for embedding: %w", err)
	}
	rows.Close()
	indexed := 0
	for start := 0; start < len(chunks); start += embeddingBatchSize {
		end := min(start+embeddingBatchSize, len(chunks))
		batch := chunks[start:end]
		texts := make([]string, len(batch))
		for i := range batch {
			texts[i] = batch[i].body
		}
		vectors, err := provider.Embed(ctx, texts)
		if err != nil {
			return indexed, fmt.Errorf("embed chunk batch starting at %d: %w", start, err)
		}
		if len(vectors) != len(batch) {
			return indexed, errors.New("embedding count does not match chunk batch")
		}
		tx, err := pool.Begin(ctx)
		if err != nil {
			return indexed, fmt.Errorf("begin embedding batch: %w", err)
		}
		for i, vector := range vectors {
			literal, err := vectorLiteral(vector)
			if err != nil {
				_ = tx.Rollback(ctx)
				return indexed, fmt.Errorf("validate embedding for %s: %w", batch[i].id, err)
			}
			_, err = tx.Exec(ctx, `
INSERT INTO kb_embeddings (chunk_id, model_id, embedding)
VALUES ($1, $2, $3::vector)
ON CONFLICT (chunk_id, model_id) DO UPDATE SET embedding = EXCLUDED.embedding, created_at = now()`, batch[i].id, modelID, literal)
			if err != nil {
				_ = tx.Rollback(ctx)
				return indexed, fmt.Errorf("save embedding for %s: %w", batch[i].id, err)
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return indexed, fmt.Errorf("commit embedding batch: %w", err)
		}
		indexed += len(batch)
	}
	return indexed, nil
}

func VectorCandidates(ctx context.Context, pool *pgxpool.Pool, principal SearchPrincipal, queryVector []float64, modelID string, limit int) ([]RankedCandidate, error) {
	if ctx == nil || pool == nil || principal.Tenant == "" || len(principal.Groups) == 0 || strings.TrimSpace(modelID) == "" || len(modelID) > 128 {
		return nil, errors.New("database, tenant, groups and model ID are required")
	}
	if limit < 1 || limit > 100 {
		return nil, errors.New("limit must be between 1 and 100")
	}
	literal, err := vectorLiteral(queryVector)
	if err != nil {
		return nil, fmt.Errorf("validate query embedding: %w", err)
	}
	rows, err := pool.Query(ctx, `
SELECT c.chunk_id, c.tenant, c.source_ref, c.body,
       1 - (e.embedding <=> $4::vector) AS cosine_similarity
FROM kb_embeddings e
JOIN kb_chunks c ON c.chunk_id = e.chunk_id
JOIN kb_documents d ON d.tenant = c.tenant AND d.document_id = c.document_id AND d.version = c.version
WHERE d.tenant = $1
  AND d.state = 'active'
  AND d.allowed_groups && $2::text[]
  AND e.model_id = $3
ORDER BY e.embedding <=> $4::vector, c.chunk_id
LIMIT $5`, principal.Tenant, principal.Groups, modelID, literal, limit)
	if err != nil {
		return nil, fmt.Errorf("search authorized vector candidates: %w", err)
	}
	defer rows.Close()
	results := make([]RankedCandidate, 0)
	for rows.Next() {
		var candidate RankedCandidate
		if err := rows.Scan(&candidate.ChunkID, &candidate.Tenant, &candidate.Source, &candidate.Text, &candidate.Score); err != nil {
			return nil, fmt.Errorf("read vector candidate: %w", err)
		}
		candidate.Rank = len(results) + 1
		candidate.Allowed = true
		results = append(results, candidate)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate vector candidates: %w", err)
	}
	return results, nil
}

func SearchVectorAuthorized(ctx context.Context, pool *pgxpool.Pool, provider EmbeddingProvider, principal SearchPrincipal, query, modelID string, limit int) ([]RankedCandidate, error) {
	if provider == nil {
		return nil, errors.New("embedding provider is required")
	}
	vectors, err := provider.Embed(ctx, []string{query})
	if err != nil {
		return nil, fmt.Errorf("embed search query: %w", err)
	}
	if len(vectors) != 1 {
		return nil, errors.New("embedding service returned an unexpected vector count")
	}
	return VectorCandidates(ctx, pool, principal, vectors[0], modelID, limit)
}
