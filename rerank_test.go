package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRerankAuthorizedFiltersBeforeCallingProvider(t *testing.T) {
	called := 0
	reranker := fakeReranker{fn: func(_ context.Context, _ string, candidates []RankedCandidate) (map[string]float64, error) {
		called++
		if len(candidates) != 1 || candidates[0].ChunkID != "allowed" {
			t.Fatalf("provider saw unauthorized candidates: %+v", candidates)
		}
		return map[string]float64{"allowed": 0.8}, nil
	}}
	results, err := RerankAuthorized(context.Background(), SearchPrincipal{Tenant: "beichen"}, "timeout", []RankedCandidate{{ChunkID: "allowed", Tenant: "beichen", Allowed: true}, {ChunkID: "secret", Tenant: "beichen", Allowed: false}, {ChunkID: "vendor", Tenant: "other-company", Allowed: true}}, reranker, 10)
	if err != nil {
		t.Fatal(err)
	}
	if called != 1 || len(results) != 1 || results[0].ChunkID != "allowed" {
		t.Fatalf("unexpected results: %+v calls=%d", results, called)
	}
}

func TestHTTPRerankerValidatesResponseCandidateSet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"index":0,"score":0.9},{"index":1,"score":0.8}]`))
	}))
	defer server.Close()
	r := HTTPReranker{URL: server.URL, Client: server.Client()}
	_, err := r.Rank(context.Background(), "q", []RankedCandidate{{ChunkID: "a", Text: "check alert scope"}})
	if err == nil {
		t.Fatal("provider-added candidate accepted")
	}
}

func TestHTTPRerankerUsesTextEmbeddingsInferenceContract(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rerank" || r.Method != http.MethodPost {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		var body rerankPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.Query != "BC-204" || len(body.Texts) != 2 || body.Texts[0] != "runbook" || body.Texts[1] != "ticket" || !body.RawScore {
			t.Fatalf("unexpected TEI request: %+v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"index":1,"score":0.91},{"index":0,"score":0.12}]`))
	}))
	defer server.Close()
	r := HTTPReranker{URL: server.URL + "/rerank", Client: server.Client()}
	got, err := r.Rank(context.Background(), "BC-204", []RankedCandidate{{ChunkID: "a", Text: "runbook"}, {ChunkID: "b", Text: "ticket"}})
	if err != nil || got["a"] != 0.12 || got["b"] != 0.91 {
		t.Fatalf("mapped candidate scores incorrectly: got=%v err=%v", got, err)
	}
}

func TestHTTPRerankerRejectsJSONNumberOutsideFloatRange(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"index":0,"score":1e10000}]`))
	}))
	defer server.Close()
	r := HTTPReranker{URL: server.URL, Client: server.Client()}
	_, err := r.Rank(context.Background(), "q", []RankedCandidate{{ChunkID: "a", Text: "check alert scope"}})
	if err == nil {
		t.Fatal("out-of-range JSON score accepted")
	}
}

func TestRerankAuthorizedRejectsNonFiniteScoreFromProvider(t *testing.T) {
	reranker := fakeReranker{fn: func(context.Context, string, []RankedCandidate) (map[string]float64, error) {
		return map[string]float64{"allowed": math.NaN()}, nil
	}}
	_, err := RerankAuthorized(context.Background(), SearchPrincipal{Tenant: "beichen"}, "timeout", []RankedCandidate{{ChunkID: "allowed", Tenant: "beichen", Allowed: true}}, reranker, 10)
	if err == nil {
		t.Fatal("non-finite provider score accepted")
	}
}

type fakeReranker struct {
	fn func(context.Context, string, []RankedCandidate) (map[string]float64, error)
}

func (f fakeReranker) Rank(ctx context.Context, query string, candidates []RankedCandidate) (map[string]float64, error) {
	return f.fn(ctx, query, candidates)
}

func TestHTTPRerankerRequiresAnExplicitScore(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{`[{"index":0,"score":0}]`, true},
		{`[{"index":0}]`, false},
		{`[{"index":0,"score":null}]`, false},
		{`[{"index":0,"score":1},{"index":0,"score":2}]`, false},
		{`[{"index":0,"score":1}]` + strings.Repeat(" ", 1<<20), false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(tc.body))
		}))
		r := HTTPReranker{URL: server.URL, Client: server.Client()}
		got, err := r.Rank(context.Background(), "timeout", []RankedCandidate{{ChunkID: "a", Text: "timeout guide"}})
		server.Close()
		if (err == nil) != tc.ok || (tc.ok && (len(got) != 1 || got["a"] != 0)) {
			t.Fatalf("want success=%t, got=%v err=%v", tc.ok, got, err)
		}
	}
}

func TestRerankAuthorizedChangesTopOne(t *testing.T) {
	corpus, err := LoadCorpus("data/corpus.json")
	if err != nil {
		t.Fatal(err)
	}
	var input []RankedCandidate
	for _, doc := range corpus.Documents {
		if doc.Tenant == "beichen" && contains(doc.Audience, "engineering") {
			input = append(input, RankedCandidate{ChunkID: doc.ID, Text: doc.Text, Tenant: doc.Tenant, Allowed: true, Rank: len(input) + 1})
		}
	}
	if len(input) != 2 || input[0].ChunkID != "doc-runbook-v1" || input[1].ChunkID != "doc-support-v3" {
		t.Fatal("check the two engineering documents in data/corpus.json")
	}
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}
	for _, tc := range []struct{ id, want string }{{"q-oncall-001", "doc-runbook-v1"}, {"q-device-001", "doc-support-v3"}} {
		var query string
		for _, question := range corpus.Questions {
			if question.ID == tc.id {
				query = question.Question
			}
		}
		scorer := fakeReranker{fn: func(_ context.Context, q string, _ []RankedCandidate) (map[string]float64, error) {
			if strings.Contains(q, "BC-204") {
				return map[string]float64{"doc-runbook-v1": 0.1, "doc-support-v3": 0.9}, nil
			}
			return map[string]float64{"doc-runbook-v1": 0.9, "doc-support-v3": 0.1}, nil
		}}
		got, err := RerankAuthorized(context.Background(), who, query, input, scorer, 2)
		if err != nil || len(got) != 2 || got[0].ChunkID != tc.want || got[0].Rank != 1 || got[1].Rank != 2 {
			t.Fatalf("%s: got=%v err=%v", tc.id, got, err)
		}
		t.Logf("%s before=%s after=%s", tc.id, input[0].ChunkID, got[0].ChunkID)
	}
}

func TestPostgresRerankRechecksVisibleText(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("set DATABASE_URL to the isolated course PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body rerankPayload
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Query != "timeout" || len(body.Texts) != 1 ||
			!strings.Contains(body.Texts[0], "latest release") {
			t.Error("expected only the current runbook text")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`[{"index":0,"score":0.8}]`))
	}))
	defer server.Close()
	fused := []HybridCandidate{
		{Tenant: "beichen", ChunkID: "seed-runbook-v1"},
		{Tenant: "beichen", ChunkID: "seed-security-1"},
		{Tenant: "beichen", ChunkID: "seed-runbook-v2"},
	}
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	got, err := RerankFused(ctx, pool, who, "timeout", fused, HTTPReranker{URL: server.URL, Client: server.Client()}, 2)
	if err != nil || len(got) != 1 || got[0].ChunkID != "seed-runbook-v2" || got[0].Score != 0.8 {
		t.Fatalf("got=%v err=%v", got, err)
	}
}
