package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Reranker interface {
	Rank(context.Context, string, []RankedCandidate) (map[string]float64, error)
}

type HTTPReranker struct {
	URL    string
	Client *http.Client
}

type rerankPayload struct {
	Query    string   `json:"query"`
	Texts    []string `json:"texts"`
	RawScore bool     `json:"raw_scores"`
}
type rerankResponse []struct {
	Index int      `json:"index"`
	Score *float64 `json:"score"`
}

func (r HTTPReranker) Rank(ctx context.Context, query string, candidates []RankedCandidate) (map[string]float64, error) {
	if strings.TrimSpace(r.URL) == "" || strings.TrimSpace(query) == "" {
		return nil, errors.New("reranker URL and query are required")
	}
	if r.Client == nil {
		r.Client = &http.Client{}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	payload := rerankPayload{Query: query, Texts: make([]string, 0, len(candidates)), RawScore: true}
	for _, candidate := range candidates {
		text := candidate.Text
		if strings.TrimSpace(text) == "" {
			return nil, fmt.Errorf("candidate %q has no text", candidate.ChunkID)
		}
		payload.Texts = append(payload.Texts, text)
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	response, err := r.Client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call reranker: %w", err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if err != nil {
		return nil, fmt.Errorf("read reranker: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("reranker HTTP %d", response.StatusCode)
	}
	if len(data) > 1<<20 {
		return nil, errors.New("reranker response exceeds 1 MiB")
	}
	var result rerankResponse
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode reranker: %w", err)
	}
	scores := make(map[string]float64, len(result))
	for _, scored := range result {
		if scored.Score == nil || math.IsNaN(*scored.Score) || math.IsInf(*scored.Score, 0) {
			return nil, errors.New("reranker returned invalid score")
		}
		if scored.Index < 0 || scored.Index >= len(candidates) {
			return nil, fmt.Errorf("reranker returned unknown candidate index %d", scored.Index)
		}
		id := candidates[scored.Index].ChunkID
		if _, exists := scores[id]; exists {
			return nil, fmt.Errorf("reranker returned duplicate candidate index %d", scored.Index)
		}
		scores[id] = *scored.Score
	}
	for _, candidate := range candidates {
		if _, ok := scores[candidate.ChunkID]; !ok {
			return nil, fmt.Errorf("reranker omitted candidate %q", candidate.ChunkID)
		}
	}
	return scores, nil
}

func RerankAuthorized(ctx context.Context, principal SearchPrincipal, query string, candidates []RankedCandidate, reranker Reranker, limit int) ([]RankedCandidate, error) {
	if principal.Tenant == "" || strings.TrimSpace(query) == "" || reranker == nil || limit < 1 {
		return nil, errors.New("principal, query, reranker and positive limit are required")
	}
	authorized := make([]RankedCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Allowed && candidate.Tenant == principal.Tenant {
			authorized = append(authorized, candidate)
		}
	}
	if len(authorized) == 0 {
		return []RankedCandidate{}, nil
	}
	scores, err := reranker.Rank(ctx, query, authorized)
	if err != nil {
		return nil, err
	}
	known := make(map[string]struct{}, len(authorized))
	for _, candidate := range authorized {
		known[candidate.ChunkID] = struct{}{}
	}
	for id, score := range scores {
		if _, ok := known[id]; !ok {
			return nil, fmt.Errorf("reranker returned unknown candidate %q", id)
		}
		if math.IsNaN(score) || math.IsInf(score, 0) {
			return nil, fmt.Errorf("reranker returned non-finite score for %q", id)
		}
	}
	for i := range authorized {
		score, ok := scores[authorized[i].ChunkID]
		if !ok {
			return nil, fmt.Errorf("reranker omitted candidate %q", authorized[i].ChunkID)
		}
		authorized[i].Score = score
	}
	sort.SliceStable(authorized, func(i, j int) bool {
		if authorized[i].Score != authorized[j].Score {
			return authorized[i].Score > authorized[j].Score
		}
		return authorized[i].ChunkID < authorized[j].ChunkID
	})
	if len(authorized) > limit {
		authorized = authorized[:limit]
	}
	for i := range authorized {
		authorized[i].Rank = i + 1
	}
	return authorized, nil
}

func RerankFused(ctx context.Context, pool *pgxpool.Pool, principal SearchPrincipal, query string, fused []HybridCandidate, scorer Reranker, limit int) ([]RankedCandidate, error) {
	if len(fused) == 0 {
		return []RankedCandidate{}, nil
	}
	ids := make([]string, 0, len(fused))
	for _, hit := range fused {
		if hit.Tenant != principal.Tenant {
			return nil, errors.New("fusion result belongs to a different tenant")
		}
		ids = append(ids, hit.ChunkID)
	}
	visible, err := LoadAuthorizedChunks(ctx, pool, principal, ids)
	if err != nil {
		return nil, err
	}
	candidates := make([]RankedCandidate, 0, len(visible))
	for _, id := range ids {
		if hit, ok := visible[id]; ok {
			candidates = append(candidates, RankedCandidate{
				ChunkID: id, Tenant: hit.Tenant, Source: hit.SourceRef,
				Text: hit.Body, Allowed: true, Rank: len(candidates) + 1,
			})
		}
	}
	return RerankAuthorized(ctx, principal, query, candidates, scorer, limit)
}
