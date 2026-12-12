package main

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresVectorSearchRespectsACL(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set DATABASE_URL to the isolated course PostgreSQL database")
	}
	modelID := envOr("EMBEDDING_MODEL", defaultOllamaModel)
	endpoint := envOr("EMBEDDING_URL", "http://127.0.0.1:11434/api/embed")
	provider, err := NewOllamaEmbedder(endpoint, modelID)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to course PostgreSQL: %v", err)
	}
	defer pool.Close()

	for _, tc := range []struct {
		groups []string
		query  string
		want   []string
	}{
		{[]string{"engineering"}, "production API timeout rollback", []string{"seed-runbook-v2"}},
		{[]string{"oncall"}, "production API timeout rollback", []string{"seed-runbook-v2"}},
		{[]string{"security"}, "database credentials rotation", []string{"seed-security-1"}},
		{[]string{"engineering", "security"}, "database credentials rotation", []string{"seed-runbook-v2", "seed-security-1"}},
		{[]string{"unassigned"}, "production API timeout", nil},
	} {
		t.Run(strings.Join(tc.groups, "+"), func(t *testing.T) {
			principal := SearchPrincipal{Tenant: "beichen", Groups: tc.groups}
			hits, err := SearchVectorAuthorized(ctx, pool, provider, principal, tc.query, modelID, 10)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for i, hit := range hits {
				if hit.Tenant != principal.Tenant || !hit.Allowed || hit.Rank != i+1 {
					t.Fatalf("unexpected candidate: %+v", hit)
				}
				got = append(got, hit.ChunkID)
			}
			t.Logf("groups=%v ranked=%v", tc.groups, got)
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}
