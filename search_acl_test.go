package main

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSearchRespectsACL(t *testing.T) {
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

	engineering := SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}
	currentHits, err := SearchAuthorized(ctx, pool, engineering, "production timeout", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(currentHits) != 1 || currentHits[0].ChunkID != "seed-runbook-v2" || currentHits[0].Version != 2 {
		t.Fatalf("search returned a stale or unexpected version: %+v", currentHits)
	}

	oncall := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	secretHits, err := SearchAuthorized(ctx, pool, oncall, "database credentials", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(secretHits) != 0 {
		t.Fatalf("oncall search exposed a security-only chunk: %+v", secretHits)
	}

	security := SearchPrincipal{Tenant: "beichen", Groups: []string{"security"}}
	securityHits, err := SearchAuthorized(ctx, pool, security, "database credentials", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(securityHits) != 1 || securityHits[0].ChunkID != "seed-security-1" || securityHits[0].Tenant != "beichen" || securityHits[0].State != string(DocumentActive) || securityHits[0].PageNo != 1 {
		t.Fatalf("security search returned unexpected evidence: %+v", securityHits)
	}

	beichenMaintenance, err := SearchAuthorized(ctx, pool, engineering, "vendor maintenance", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(beichenMaintenance) != 0 {
		t.Fatalf("search crossed tenant boundary: %+v", beichenMaintenance)
	}

}
