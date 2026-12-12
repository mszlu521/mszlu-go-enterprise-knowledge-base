package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type AnswerEvidence struct {
	ChunkID    string
	Tenant     string
	DocumentID string
	Version    int
	SourceRef  string
	PageNo     int
	Body       string
	State      string
}

type AnswerDraft struct {
	Text      string
	Citations []string
	Abstained bool
	Reason    string
}

func ValidateAnswer(principal SearchPrincipal, draft AnswerDraft, evidence map[string]AnswerEvidence) error {
	if principal.Tenant == "" {
		return errors.New("answer principal tenant is required")
	}
	if draft.Abstained {
		if strings.TrimSpace(draft.Reason) == "" || strings.TrimSpace(draft.Text) != "" || len(draft.Citations) != 0 {
			return errors.New("abstention needs a reason and no answer text or citations")
		}
		return nil
	}
	if strings.TrimSpace(draft.Reason) != "" {
		return errors.New("an answer cannot include an abstention reason")
	}
	if strings.TrimSpace(draft.Text) == "" || len(draft.Citations) == 0 {
		return errors.New("answer needs text and at least one citation")
	}
	seen := make(map[string]struct{}, len(draft.Citations))
	for _, id := range draft.Citations {
		if _, ok := seen[id]; ok {
			return fmt.Errorf("duplicate citation %q", id)
		}
		seen[id] = struct{}{}
		item, ok := evidence[id]
		if !ok {
			return fmt.Errorf("citation %q is not in retrieved evidence", id)
		}
		if item.ChunkID != id || item.Tenant != principal.Tenant || strings.TrimSpace(item.DocumentID) == "" || item.State != "active" || item.Version < 1 || item.PageNo < 1 || strings.TrimSpace(item.SourceRef) == "" || strings.TrimSpace(item.Body) == "" {
			return fmt.Errorf("citation %q is not an active authorized source", id)
		}
	}
	return nil
}

// QuoteResult keeps the page and heading next to the exact passage the reader sees.
type QuoteResult struct {
	Draft  AnswerDraft
	Source *AnswerEvidence
}

func noQuote(reason string) QuoteResult {
	return QuoteResult{Draft: AnswerDraft{Abstained: true, Reason: reason}}
}

func QuoteRanked(ctx context.Context, pool *pgxpool.Pool, who SearchPrincipal, phrase string, ranked []RankedCandidate) (QuoteResult, error) {
	if strings.TrimSpace(who.Tenant) == "" || len(who.Groups) == 0 || strings.TrimSpace(phrase) == "" {
		return QuoteResult{}, errors.New("tenant, groups and search phrase are required")
	}
	if len(ranked) == 0 {
		return noQuote("当前可查的资料里没有匹配的原文。"), nil
	}
	ids := make([]string, 0, len(ranked))
	for _, row := range ranked {
		if row.Tenant != who.Tenant || !row.Allowed {
			return QuoteResult{}, errors.New("unexpected candidate in ranking")
		}
		ids = append(ids, row.ChunkID)
	}
	visible, err := LoadAuthorizedChunks(ctx, pool, who, ids)
	if err != nil {
		return QuoteResult{}, err
	}
	return chooseQuote(who, phrase, ranked, visible)
}

func chooseQuote(who SearchPrincipal, phrase string, ranked []RankedCandidate, visible map[string]SearchHit) (QuoteResult, error) {
	needle := strings.ToLower(strings.TrimSpace(phrase))
	if needle == "" {
		return QuoteResult{}, errors.New("search phrase is required")
	}
	versions := make(map[string]int)
	var first *AnswerEvidence
	for _, row := range ranked {
		hit, ok := visible[row.ChunkID]
		if !ok || hit.State != "active" || hit.Tenant != who.Tenant || hit.ChunkID != row.ChunkID {
			continue
		}
		if v, found := versions[hit.DocumentID]; found && v != hit.Version {
			return noQuote("同一份文档有两个有效版本，请联系资料维护人确认。"), nil
		}
		versions[hit.DocumentID] = hit.Version
		if first != nil || hit.Body != row.Text || hit.SourceRef != row.Source || !strings.Contains(strings.ToLower(hit.Body), needle) {
			continue
		}
		first = &AnswerEvidence{ChunkID: hit.ChunkID, Tenant: hit.Tenant, DocumentID: hit.DocumentID,
			Version: hit.Version, SourceRef: hit.SourceRef, PageNo: hit.PageNo, Body: hit.Body, State: hit.State}
	}
	if first == nil {
		return noQuote("当前可查的资料里没有匹配的原文。"), nil
	}
	draft := AnswerDraft{Text: first.Body, Citations: []string{first.ChunkID}}
	if err := ValidateAnswer(who, draft, map[string]AnswerEvidence{first.ChunkID: *first}); err != nil {
		return QuoteResult{}, err
	}
	return QuoteResult{Draft: draft, Source: first}, nil
}
