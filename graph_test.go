package main

import "testing"

func TestAuthorizedPathsPreserveTenantAndEvidence(t *testing.T) {
	nodes := map[string]GraphNode{"a": {ID: "a", Tenant: "beichen", Active: true}, "b": {ID: "b", Tenant: "beichen", Active: true}, "c": {ID: "c", Tenant: "other-company", Active: true}}
	edges := []GraphEdge{{ID: "ab", Tenant: "beichen", From: "a", To: "b", Relation: "depends_on", Active: true, EvidenceChunk: "chunk-a"}, {ID: "ac", Tenant: "other-company", From: "a", To: "c", Relation: "depends_on", Active: true, EvidenceChunk: "chunk-c"}}
	paths, err := AuthorizedPaths(SearchPrincipal{Tenant: "beichen"}, nodes, edges, "a", 1)
	if err != nil || len(paths) != 1 || paths[0][0].To != "b" {
		t.Fatalf("paths=%+v err=%v", paths, err)
	}
}

func TestAuthorizedPathsRejectsMissingEvidenceAndCycles(t *testing.T) {
	nodes := map[string]GraphNode{"a": {ID: "a", Tenant: "beichen", Active: true}, "b": {ID: "b", Tenant: "beichen", Active: true}}
	edges := []GraphEdge{{ID: "ab", Tenant: "beichen", From: "a", To: "b", Active: true}, {ID: "ba", Tenant: "beichen", From: "b", To: "a", Active: true, EvidenceChunk: "chunk-ba"}}
	paths, err := AuthorizedPaths(SearchPrincipal{Tenant: "beichen"}, nodes, edges, "a", 2)
	if err != nil || len(paths) != 0 {
		t.Fatalf("unsupported path survived: %+v err=%v", paths, err)
	}
}

func dependencyNodes() map[string]GraphNode {
	return map[string]GraphNode{
		"a": {ID: "a", Tenant: "beichen", Label: "下单服务", Active: true, EvidenceChunk: "chunk-a"},
		"b": {ID: "b", Tenant: "beichen", Label: "库存服务", Active: true, EvidenceChunk: "chunk-a"},
		"c": {ID: "c", Tenant: "beichen", Label: "库存数据库", Active: true, EvidenceChunk: "chunk-b"},
	}
}

func TestExpandGraphCandidatesRequiresAuthorizedEvidenceForEveryEdge(t *testing.T) {
	principal := SearchPrincipal{Tenant: "beichen"}
	path := []GraphEdge{
		{ID: "ab", Tenant: "beichen", From: "a", To: "b", Active: true, EvidenceChunk: "chunk-a"},
		{ID: "bc", Tenant: "beichen", From: "b", To: "c", Active: true, EvidenceChunk: "chunk-b"},
	}
	hits := map[string]SearchHit{
		"chunk-a": {Tenant: "beichen", ChunkID: "chunk-a", DocumentID: "manual", Version: 2, State: string(DocumentActive), SourceRef: "manual#p1", PageNo: 1, Body: "下单服务依赖库存服务。"},
	}
	got, err := ExpandGraphCandidates(principal, dependencyNodes(), [][]GraphEdge{path}, hits)
	if err != nil || len(got) != 0 {
		t.Fatalf("partial evidence path survived: got=%+v err=%v", got, err)
	}
	hits["chunk-b"] = SearchHit{Tenant: "beichen", ChunkID: "chunk-b", DocumentID: "policy", Version: 1, State: string(DocumentActive), SourceRef: "policy#p2", PageNo: 2, Body: "库存服务依赖库存数据库。"}
	got, err = ExpandGraphCandidates(principal, dependencyNodes(), [][]GraphEdge{path}, hits)
	if err != nil || len(got) != 2 || got[0].ChunkID != "chunk-a" || got[1].ChunkID != "chunk-b" {
		t.Fatalf("authorized path evidence mismatch: got=%+v err=%v", got, err)
	}
}

func TestExpandGraphCandidatesRejectsStaleAndCrossTenantEvidence(t *testing.T) {
	principal := SearchPrincipal{Tenant: "beichen"}
	path := []GraphEdge{{ID: "ab", Tenant: "beichen", From: "a", To: "b", Active: true, EvidenceChunk: "chunk-a"}}
	for _, hit := range []SearchHit{
		{Tenant: "other-company", ChunkID: "chunk-a", DocumentID: "manual", Version: 1, State: string(DocumentActive), SourceRef: "manual#p1", PageNo: 1, Body: "secret"},
		{Tenant: "beichen", ChunkID: "chunk-a", DocumentID: "manual", Version: 1, State: string(DocumentWithdrawn), SourceRef: "manual#p1", PageNo: 1, Body: "stale"},
	} {
		got, err := ExpandGraphCandidates(principal, dependencyNodes(), [][]GraphEdge{path}, map[string]SearchHit{"chunk-a": hit})
		if err != nil || len(got) != 0 {
			t.Fatalf("invalid source survived: got=%+v err=%v", got, err)
		}
	}
}

func TestGraphEvidenceIDsReturnsUniqueSortedIDs(t *testing.T) {
	paths := [][]GraphEdge{
		{{EvidenceChunk: "chunk-b"}, {EvidenceChunk: "chunk-a"}},
		{{EvidenceChunk: "chunk-a"}, {EvidenceChunk: ""}},
	}
	got := GraphEvidenceIDs(dependencyNodes(), paths)
	if len(got) != 2 || got[0] != "chunk-a" || got[1] != "chunk-b" {
		t.Fatalf("evidence IDs=%v", got)
	}
}

func TestGraphNodeSourceControlsTheWholePath(t *testing.T) {
	who := SearchPrincipal{Tenant: "beichen", Groups: []string{"oncall"}}
	nodes := dependencyNodes()
	edges := []GraphEdge{
		{ID: "ab", From: "a", To: "b", Tenant: "beichen", Relation: "depends_on", Active: true, EvidenceChunk: "chunk-a"},
		{ID: "bc", From: "b", To: "c", Tenant: "beichen", Relation: "depends_on", Active: true, EvidenceChunk: "chunk-b"},
	}
	paths, err := AuthorizedPaths(who, nodes, edges, "a", 2)
	if err != nil || len(paths) != 1 {
		t.Fatalf("paths=%v err=%v", paths, err)
	}
	visible := map[string]SearchHit{
		"chunk-a": {Tenant: "beichen", ChunkID: "chunk-a", DocumentID: "manual", Version: 2, State: "active", SourceRef: "manual#p1", PageNo: 1, Body: "下单服务依赖库存服务。"},
	}
	check := func(want int) {
		t.Helper()
		got, err := ExpandGraphCandidates(who, nodes, paths, visible)
		if err != nil || len(got) != want {
			t.Fatalf("got=%v err=%v", got, err)
		}
		t.Logf("paths=%d visible=%d passages=%d", len(paths), len(visible), len(got))
	}
	check(0)
	visible["chunk-b"] = SearchHit{Tenant: "beichen", ChunkID: "chunk-b", DocumentID: "deployment", Version: 1, State: "active", SourceRef: "deployment#p2", PageNo: 2, Body: "库存服务依赖库存数据库。"}
	check(2)
	db := nodes["c"]
	db.EvidenceChunk = "chunk-inventory"
	nodes["c"] = db
	if len(GraphEvidenceIDs(nodes, paths)) != 3 {
		t.Fatal("missing node source")
	}
	check(0)
	db.EvidenceChunk = ""
	nodes["c"] = db
	check(0)
}
