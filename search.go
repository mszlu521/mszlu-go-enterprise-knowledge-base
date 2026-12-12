package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type SearchPrincipal struct {
	Tenant string
	Groups []string
}

type SearchHit struct {
	Tenant     string
	ChunkID    string
	DocumentID string
	Version    int
	State      string
	SourceRef  string
	PageNo     int
	Body       string
	Rank       float32
}

func ApplySearchSchema(ctx context.Context, pool *pgxpool.Pool, schema string) error {
	if strings.TrimSpace(schema) == "" {
		return errors.New("search schema is empty")
	}
	_, err := pool.Exec(ctx, schema)
	if err != nil {
		return fmt.Errorf("apply search schema: %w", err)
	}
	return nil
}

func InsertSearchDocument(ctx context.Context, tx pgx.Tx, tenant, documentID string, version int, state string, groups []string) error {
	if tenant == "" || documentID == "" || version < 1 || len(groups) == 0 {
		return errors.New("document identity, version and groups are required")
	}
	_, err := tx.Exec(ctx, `INSERT INTO kb_documents (tenant, document_id, version, state, allowed_groups) VALUES ($1,$2,$3,$4,$5)`, tenant, documentID, version, state, groups)
	if err != nil {
		return fmt.Errorf("insert document: %w", err)
	}
	return nil
}

func InsertSearchChunk(ctx context.Context, tx pgx.Tx, chunk SourceChunk) error {
	if chunk.ID == "" || chunk.Tenant == "" || chunk.DocumentID == "" || chunk.Version < 1 || chunk.PageNo < 1 || strings.TrimSpace(chunk.Text) == "" {
		return errors.New("chunk is missing identity, page or text")
	}
	_, err := tx.Exec(ctx, `INSERT INTO kb_chunks (chunk_id, tenant, document_id, version, source_ref, page_no, body) VALUES ($1,$2,$3,$4,$5,$6,$7)`, chunk.ID, chunk.Tenant, chunk.DocumentID, chunk.Version, chunk.SourceRef, chunk.PageNo, chunk.Text)
	if err != nil {
		return fmt.Errorf("insert chunk: %w", err)
	}
	return nil
}

func SearchAuthorized(ctx context.Context, pool *pgxpool.Pool, principal SearchPrincipal, query string, limit int) ([]SearchHit, error) {
	if principal.Tenant == "" || len(principal.Groups) == 0 || strings.TrimSpace(query) == "" {
		return nil, errors.New("tenant, groups and query are required")
	}
	if limit < 1 || limit > 100 {
		return nil, errors.New("limit must be between 1 and 100")
	}
	rows, err := pool.Query(ctx, `
SELECT c.tenant, c.chunk_id, c.document_id, c.version, d.state, c.source_ref, c.page_no, c.body,
       ts_rank_cd(c.search_vector, websearch_to_tsquery('simple', $3)) AS rank
FROM kb_chunks c
JOIN kb_documents d ON d.tenant = c.tenant AND d.document_id = c.document_id AND d.version = c.version
WHERE d.tenant = $1
  AND d.state = 'active'
  AND d.allowed_groups && $2::text[]
  AND c.search_vector @@ websearch_to_tsquery('simple', $3)
ORDER BY rank DESC, c.chunk_id
LIMIT $4`, principal.Tenant, principal.Groups, query, limit)
	if err != nil {
		return nil, fmt.Errorf("search authorized chunks: %w", err)
	}
	defer rows.Close()
	hits := make([]SearchHit, 0)
	for rows.Next() {
		var hit SearchHit
		if err := rows.Scan(&hit.Tenant, &hit.ChunkID, &hit.DocumentID, &hit.Version, &hit.State, &hit.SourceRef, &hit.PageNo, &hit.Body, &hit.Rank); err != nil {
			return nil, fmt.Errorf("scan search hit: %w", err)
		}
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search hits: %w", err)
	}
	return hits, nil
}

// LoadAuthorizedChunks checks graph-edge evidence IDs against the same ACL as
// ordinary search before those chunks can extend a retrieval result.
func LoadAuthorizedChunks(ctx context.Context, pool *pgxpool.Pool, principal SearchPrincipal, chunkIDs []string) (map[string]SearchHit, error) {
	if principal.Tenant == "" || len(principal.Groups) == 0 {
		return nil, errors.New("tenant and groups are required")
	}
	if len(chunkIDs) == 0 || len(chunkIDs) > 100 {
		return nil, errors.New("chunk IDs must contain between 1 and 100 values")
	}
	seen := make(map[string]bool, len(chunkIDs))
	for _, id := range chunkIDs {
		if strings.TrimSpace(id) == "" || len(id) > 160 || seen[id] {
			return nil, errors.New("chunk IDs must be non-empty, unique and at most 160 characters")
		}
		seen[id] = true
	}
	rows, err := pool.Query(ctx, `
SELECT c.tenant, c.chunk_id, c.document_id, c.version, d.state, c.source_ref, c.page_no, c.body
FROM kb_chunks c
JOIN kb_documents d ON d.tenant = c.tenant AND d.document_id = c.document_id AND d.version = c.version
WHERE d.tenant = $1
  AND d.state = 'active'
  AND d.allowed_groups && $2::text[]
  AND c.chunk_id = ANY($3::text[])
ORDER BY c.chunk_id`, principal.Tenant, principal.Groups, chunkIDs)
	if err != nil {
		return nil, fmt.Errorf("load authorized graph evidence: %w", err)
	}
	defer rows.Close()

	result := make(map[string]SearchHit, len(chunkIDs))
	for rows.Next() {
		var hit SearchHit
		if err := rows.Scan(&hit.Tenant, &hit.ChunkID, &hit.DocumentID, &hit.Version, &hit.State, &hit.SourceRef, &hit.PageNo, &hit.Body); err != nil {
			return nil, fmt.Errorf("scan authorized graph evidence: %w", err)
		}
		result[hit.ChunkID] = hit
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate authorized graph evidence: %w", err)
	}
	return result, nil
}
