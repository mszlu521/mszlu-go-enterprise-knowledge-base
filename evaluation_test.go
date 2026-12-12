package main

import "testing"

func TestEvaluateRankingsKeepsUnauthorizedMetricAndAbstention(t *testing.T) {
	cases := []EvaluationCase{{ID: "q1", Relevant: []string{"a", "b"}, Answerable: true}, {ID: "q2", Relevant: nil, Answerable: false}}
	results, err := EvaluateRankings(cases, map[string][]string{"q1": {"secret", "a", "a"}, "q2": {}}, map[string][]string{"q1": {"a"}, "q2": {}}, map[string]map[string]bool{"q1": {"secret": false, "a": true}}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Unauthorized != 1 || results[0].RecallAtK != 0.5 || results[0].ReciprocalRank != 0.5 || results[0].NDCGAtK < 0.38 || results[0].NDCGAtK > 0.39 || !results[0].CitationOK {
		t.Fatalf("unexpected result: %+v", results[0])
	}
	if results[1].RecallAtK != 0 || !results[1].CitationOK || !results[1].AbstentionOK {
		t.Fatalf("abstention case wrong: %+v", results[1])
	}
	summary := SummarizeEvaluation(results)
	if summary["unauthorized"] != 1 || summary["citation_failures"] != 0 || summary["abstention_accuracy"] != 1 || summary["recall"] != 0.5 {
		t.Fatalf("summary=%v", summary)
	}
}

func TestEvaluateRankingsRejectsMissingOrUnauthorizedCitations(t *testing.T) {
	cases := []EvaluationCase{{ID: "missing", Relevant: []string{"a"}, Answerable: true}, {ID: "unauthorized", Relevant: []string{"b"}, Answerable: true}}
	results, err := EvaluateRankings(cases, map[string][]string{"missing": {"a"}, "unauthorized": {"b"}}, map[string][]string{"unauthorized": {"b"}}, map[string]map[string]bool{"missing": {"a": true}, "unauthorized": {"b": false}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].CitationOK || results[1].CitationOK {
		t.Fatalf("invalid citations passed: %+v", results)
	}
}

func TestEvaluateRankingsRejectsEvidenceOnAbstentionCase(t *testing.T) {
	cases := []EvaluationCase{{ID: "q", Answerable: false}}
	results, err := EvaluateRankings(cases, map[string][]string{"q": {"unlabeled"}}, map[string][]string{"q": {}}, map[string]map[string]bool{}, 3)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].AbstentionOK {
		t.Fatalf("abstention passed with a candidate: %+v", results[0])
	}
	if got := SummarizeEvaluation(results)["abstention_accuracy"]; got != 0 {
		t.Fatalf("abstention accuracy=%v, want 0", got)
	}
}

func TestEvaluateRankingsCountsCandidateWithoutAuthorizationEntry(t *testing.T) {
	cases := []EvaluationCase{{ID: "q", Relevant: []string{"allowed"}, Answerable: true}}
	results, err := EvaluateRankings(cases, map[string][]string{"q": {"unknown"}}, map[string][]string{}, map[string]map[string]bool{"q": {"allowed": true}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Unauthorized != 1 || results[0].RecallAtK != 0 {
		t.Fatalf("unlisted candidate was not treated as unauthorized: %+v", results[0])
	}
}
