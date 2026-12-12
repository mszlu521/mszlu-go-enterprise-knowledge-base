package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresGraphEvidenceRespectsACL(t *testing.T) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set DATABASE_URL to the isolated course PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to course PostgreSQL: %v", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("ping course PostgreSQL: %v", err)
	}

	ids := []string{"seed-runbook-v2", "seed-security-1", "seed-vendor-1"}
	oncall := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	visible, err := LoadAuthorizedChunks(ctx, pool, oncall, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 1 || visible["seed-runbook-v2"].Tenant != "beichen" {
		t.Fatalf("oncall graph evidence crossed ACL: %+v", visible)
	}

	security := SearchPrincipal{Tenant: "beichen", Groups: []string{"security"}}
	visible, err = LoadAuthorizedChunks(ctx, pool, security, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(visible) != 1 || visible["seed-security-1"].State != string(DocumentActive) {
		t.Fatalf("security graph evidence mismatch: %+v", visible)
	}

	nodes := map[string]GraphNode{
		"a": {ID: "a", Tenant: "beichen", Active: true, EvidenceChunk: "seed-runbook-v2"},
		"b": {ID: "b", Tenant: "beichen", Active: true, EvidenceChunk: "seed-security-1"},
	}
	edges := []GraphEdge{{ID: "ab", Tenant: "beichen", From: "a", To: "b", Active: true, Relation: "related_to", EvidenceChunk: "seed-runbook-v2"}}
	for _, tc := range []struct {
		groups []string
		want   int
	}{
		{[]string{"oncall"}, 0}, {[]string{"security"}, 0}, {[]string{"oncall", "security"}, 2},
	} {
		who := SearchPrincipal{Tenant: "beichen", Groups: tc.groups}
		hits, err := SearchGraph(ctx, pool, who, nodes, edges, "a", 1)
		if err != nil || len(hits) != tc.want {
			t.Fatalf("groups=%v hits=%v err=%v", tc.groups, hits, err)
		}
		t.Logf("groups=%v passages=%d", tc.groups, len(hits))
	}
}
