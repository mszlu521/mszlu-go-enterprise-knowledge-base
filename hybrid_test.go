package main

import "testing"

func TestFuseAuthorizedCombinesRanksAndDropsUnauthorizedCandidates(t *testing.T) {
	lists := map[string][]RankedCandidate{
		"fulltext": {{ChunkID: "a", Tenant: "beichen", Source: "runbook", Rank: 1, Allowed: true}, {ChunkID: "secret", Tenant: "beichen", Source: "security", Rank: 2, Allowed: false}},
		"vector":   {{ChunkID: "a", Tenant: "beichen", Source: "runbook", Rank: 2, Allowed: true}, {ChunkID: "b", Tenant: "beichen", Source: "support", Rank: 1, Allowed: true}, {ChunkID: "vendor", Tenant: "other-company", Source: "vendor", Rank: 1, Allowed: true}},
	}
	results, err := FuseAuthorized(SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}, lists, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].ChunkID != "a" || results[0].Ranks["fulltext"] != 1 || results[0].Ranks["vector"] != 2 {
		t.Fatalf("unexpected fusion: %+v", results)
	}
	for _, result := range results {
		if result.ChunkID == "secret" || result.ChunkID == "vendor" {
			t.Fatalf("unauthorized candidate survived: %+v", results)
		}
	}
}

func TestFuseAuthorizedHasDeterministicTieBreak(t *testing.T) {
	results, err := FuseAuthorized(SearchPrincipal{Tenant: "beichen"}, map[string][]RankedCandidate{"vector": {{ChunkID: "b", Tenant: "beichen", Rank: 1, Allowed: true}, {ChunkID: "a", Tenant: "beichen", Rank: 1, Allowed: true}}}, 60, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].ChunkID != "a" || results[1].ChunkID != "b" {
		t.Fatalf("tie order changed: %+v", results)
	}
}
