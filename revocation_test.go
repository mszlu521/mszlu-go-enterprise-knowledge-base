package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRevocationReplayRemovesSearchableVersion(t *testing.T) {
	databaseURL := os.Getenv("RESTORE_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set RESTORE_DATABASE_URL to the isolated restored course PostgreSQL database")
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

	var database string
	if err := pool.QueryRow(ctx, `SELECT current_database()`).Scan(&database); err != nil {
		t.Fatal(err)
	}
	if database != "kb_lab_restore" {
		t.Fatalf("expected kb_lab_restore, got %s", database)
	}
	var activeVersions, withdrawnVersions, matchingChunks, vectors, events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kb_documents WHERE tenant='beichen' AND document_id='runbook' AND version=2 AND state='active'`).Scan(&activeVersions); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kb_chunks WHERE tenant='beichen' AND document_id='runbook' AND version=2`).Scan(&matchingChunks); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kb_revocation_events WHERE event_id='revoke-beichen-runbook-v2' AND tenant='beichen' AND document_id='runbook' AND version=2`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kb_embeddings WHERE chunk_id='seed-runbook-v2'`).Scan(&vectors); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM kb_documents WHERE tenant='beichen' AND document_id='runbook' AND version=2 AND state='withdrawn'`).Scan(&withdrawnVersions); err != nil {
		t.Fatal(err)
	}
	if withdrawnVersions != 1 {
		t.Fatalf("expected one withdrawn runbook v2, got %d", withdrawnVersions)
	}
	if activeVersions != 0 || matchingChunks != 0 || vectors != 0 || events != 1 {
		t.Fatalf("revocation replay incomplete: active=%d chunks=%d vectors=%d events=%d", activeVersions, matchingChunks, vectors, events)
	}

	hits, err := SearchAuthorized(ctx, pool, SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}, "production timeout", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("revoked version is still searchable: %+v", hits)
	}
	cached := []RankedCandidate{{Tenant: "beichen", ChunkID: "seed-runbook-v2", Allowed: true, Source: "研发手册-v2.md#故障处置", Text: "production API timeout: check alert scope and the latest release before rollback"}}
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}
	quote, err := QuoteRanked(ctx, pool, who, "timeout", cached)
	if err != nil || !quote.Draft.Abstained || quote.Draft.Text != "" || quote.Source != nil || len(quote.Draft.Citations) != 0 {
		t.Fatalf("old ranking after replay: %+v, %v", quote, err)
	}
	t.Log(quote.Draft.Reason)
	securityHits, err := SearchAuthorized(ctx, pool, SearchPrincipal{Tenant: "beichen", Groups: []string{"security"}}, "database credentials", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(securityHits) != 1 || securityHits[0].ChunkID != "seed-security-1" {
		t.Fatalf("unrelated policy missing after replay: %+v", securityHits)
	}
}
