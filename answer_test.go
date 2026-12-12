package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestValidateAnswerAcceptsOnlyActiveSameTenantCitations(t *testing.T) {
	evidence := map[string]AnswerEvidence{"runbook-1": {ChunkID: "runbook-1", Tenant: "beichen", DocumentID: "runbook", Version: 2, SourceRef: "runbook#fault", PageNo: 1, Body: "check alert", State: "active"}, "old": {ChunkID: "old", Tenant: "beichen", DocumentID: "runbook", Version: 1, SourceRef: "runbook#old", PageNo: 1, Body: "old", State: "withdrawn"}, "other": {ChunkID: "other", Tenant: "other-company", DocumentID: "vendor", Version: 1, SourceRef: "vendor", PageNo: 1, Body: "other", State: "active"}}
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Text: "先确认告警", Citations: []string{"runbook-1"}}, evidence); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{"old"}, {"other"}, {"missing"}, {"runbook-1", "runbook-1"}} {
		if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Text: "回答", Citations: ids}, evidence); err == nil {
			t.Fatalf("citation %v accepted", ids)
		}
	}
}

func TestValidateAnswerRequiresReasonForAbstention(t *testing.T) {
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Abstained: true, Reason: "没有当前版本证据"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Abstained: true}, nil); err == nil || !strings.Contains(err.Error(), "reason") {
		t.Fatalf("error=%v", err)
	}
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Text: "旧回答", Abstained: true, Reason: "没有当前版本证据"}, nil); err == nil {
		t.Fatal("abstention with answer text accepted")
	}
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Abstained: true, Reason: "x", Citations: []string{"a"}}, nil); err == nil {
		t.Fatal("abstention with citation accepted")
	}
}

func TestValidateAnswerChecksCitationIdentity(t *testing.T) {
	evidence := map[string]AnswerEvidence{"runbook-1": {ChunkID: "different-id", Tenant: "beichen", DocumentID: "runbook", Version: 2, SourceRef: "runbook#fault", PageNo: 1, Body: "check alert", State: "active"}}
	if err := ValidateAnswer(SearchPrincipal{Tenant: "beichen"}, AnswerDraft{Text: "先确认告警", Citations: []string{"runbook-1"}}, evidence); err == nil {
		t.Fatal("citation key and evidence ID mismatch accepted")
	}
}

func TestChooseQuoteChecksEveryVersion(t *testing.T) {
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	v2 := SearchHit{Tenant: who.Tenant, ChunkID: "v2", DocumentID: "runbook", Version: 2, State: "active", SourceRef: "v2#timeout", PageNo: 1, Body: "API timeout: check release"}
	v1 := v2
	v1.ChunkID, v1.Version, v1.SourceRef, v1.Body = "v1", 1, "v1#timeout", "API timeout: check alerts"
	ranked := []RankedCandidate{
		{ChunkID: "v2", Tenant: who.Tenant, Text: v2.Body, Source: v2.SourceRef, Allowed: true},
		{ChunkID: "v1", Tenant: who.Tenant, Text: v1.Body, Source: v1.SourceRef, Allowed: true},
	}
	for _, tc := range []struct{ state, phrase, want string }{
		{"active", "timeout", "两个有效版本"},
		{"withdrawn", "TIMEOUT", "v2"},
		{"withdrawn", "banana", "没有匹配的原文"},
	} {
		v1.State = tc.state
		got, err := chooseQuote(who, tc.phrase, ranked, map[string]SearchHit{"v1": v1, "v2": v2})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("v1=%s phrase=%s quote=%q reason=%q", tc.state, tc.phrase, got.Draft.Text, got.Draft.Reason)
		if tc.want == "v2" {
			if got.Source == nil || got.Source.Version != 2 || got.Draft.Text != v2.Body || got.Draft.Abstained {
				t.Fatal(got)
			}
		} else if !got.Draft.Abstained || !strings.Contains(got.Draft.Reason, tc.want) || got.Source != nil || got.Draft.Text != "" || len(got.Draft.Citations) != 0 {
			t.Fatal(got)
		}
	}
	v2.Body = "API timeout: updated instructions"
	got, err := chooseQuote(who, "timeout", ranked, map[string]SearchHit{"v2": v2})
	if err != nil || !got.Draft.Abstained {
		t.Fatalf("changed text: %+v, %v", got, err)
	}
}

func TestPostgresQuoteAfterRerank(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("set DATABASE_URL to the course database kb_lab")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	hits := []HybridCandidate{{Tenant: "beichen", ChunkID: "seed-runbook-v2"}}
	scorer := fakeReranker{fn: func(context.Context, string, []RankedCandidate) (map[string]float64, error) {
		return map[string]float64{"seed-runbook-v2": 0.8}, nil
	}}
	ranked, err := RerankFused(ctx, pool, who, "timeout", hits, scorer, 1)
	if err != nil || len(ranked) != 1 {
		t.Fatalf("ranking: %v, %v", ranked, err)
	}
	got, err := QuoteRanked(ctx, pool, who, "timeout", ranked)
	if err != nil || got.Source == nil || got.Source.Version != 2 || got.Source.PageNo != 1 || got.Source.SourceRef != "研发手册-v2.md#故障处置" || got.Draft.Text != ranked[0].Text || len(got.Draft.Citations) != 1 || got.Draft.Citations[0] != "seed-runbook-v2" {
		t.Fatalf("quote: %+v, %v", got, err)
	}
	t.Logf("%s [v%d p%d %s]", got.Draft.Text, got.Source.Version, got.Source.PageNo, got.Source.SourceRef)
	who.Groups = []string{"security"}
	hidden, err := QuoteRanked(ctx, pool, who, "timeout", ranked)
	if err != nil || !hidden.Draft.Abstained || hidden.Source != nil || hidden.Draft.Text != "" || len(hidden.Draft.Citations) != 0 {
		t.Fatalf("hidden: %+v, %v", hidden, err)
	}
	t.Log(hidden.Draft.Reason)
	cancel()
	if _, err := QuoteRanked(ctx, pool, who, "timeout", ranked); err == nil {
		t.Fatal("canceled query returned a business result")
	}
}
