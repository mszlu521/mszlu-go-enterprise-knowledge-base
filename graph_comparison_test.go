package main

import "testing"

func TestGraphExpansionImprovesTheSameAuthorizedQuestion(t *testing.T) {
	principal := SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}
	nodes := map[string]GraphNode{
		"device-bc204":       {ID: "device-bc204", Tenant: "beichen", Active: true, EvidenceChunk: "chunk-policy-v2"},
		"policy-maintenance": {ID: "policy-maintenance", Tenant: "beichen", Active: true, EvidenceChunk: "chunk-policy-v2"},
	}
	edges := []GraphEdge{{ID: "firmware-policy", Tenant: "beichen", From: "device-bc204", To: "policy-maintenance", Relation: "governed_by", Active: true, EvidenceChunk: "chunk-policy-v2"}}
	paths, err := AuthorizedPaths(principal, nodes, edges, "device-bc204", 1)
	if err != nil {
		t.Fatal(err)
	}
	evidence := map[string]SearchHit{
		"chunk-policy-v2": {Tenant: "beichen", ChunkID: "chunk-policy-v2", DocumentID: "maintenance-policy", Version: 2, State: string(DocumentActive), SourceRef: "policy.pdf#page=4", PageNo: 4, Body: "BC-204 的固件 2.4 只允许在周三 02:00 至 03:00 UTC 的维护窗口升级。"},
	}
	graphHits, err := ExpandGraphCandidates(principal, nodes, paths, evidence)
	if err != nil || len(graphHits) != 1 {
		t.Fatalf("graph evidence=%+v err=%v", graphHits, err)
	}

	cases := []EvaluationCase{{ID: "q-firmware-window", Relevant: []string{"chunk-policy-v2"}, Answerable: true}}
	authorized := map[string]map[string]bool{"q-firmware-window": {"chunk-runbook": true, "chunk-policy-v2": true}}
	baseline, err := EvaluateRankings(cases, map[string][]string{"q-firmware-window": {"chunk-runbook"}}, map[string][]string{}, authorized, 2)
	if err != nil {
		t.Fatal(err)
	}
	graphRanking := []string{"chunk-runbook", graphHits[0].ChunkID}
	graphResult, err := EvaluateRankings(cases, map[string][]string{"q-firmware-window": graphRanking}, map[string][]string{"q-firmware-window": {"chunk-policy-v2"}}, authorized, 2)
	if err != nil {
		t.Fatal(err)
	}
	if baseline[0].RecallAtK != 0 || baseline[0].NDCGAtK != 0 || baseline[0].CitationOK {
		t.Fatalf("unexpected baseline: %+v", baseline[0])
	}
	if graphResult[0].RecallAtK != 1 || graphResult[0].ReciprocalRank != 0.5 || graphResult[0].NDCGAtK < 0.63 || graphResult[0].NDCGAtK > 0.64 || !graphResult[0].CitationOK || graphResult[0].Unauthorized != 0 {
		t.Fatalf("unexpected graph result: %+v", graphResult[0])
	}
}
