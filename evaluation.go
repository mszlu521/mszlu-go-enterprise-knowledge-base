package main

import (
	"fmt"
	"math"
	"sort"
)

type EvaluationCase struct {
	ID         string
	Relevant   []string
	Answerable bool
}
type EvaluationResult struct {
	CaseID         string
	Answerable     bool
	Unanswerable   bool
	RecallAtK      float64
	ReciprocalRank float64
	NDCGAtK        float64
	CitationOK     bool
	AbstentionOK   bool
	Unauthorized   int
}

func EvaluateRankings(cases []EvaluationCase, rankings map[string][]string, citations map[string][]string, authorized map[string]map[string]bool, k int) ([]EvaluationResult, error) {
	if k < 1 {
		return nil, fmt.Errorf("k must be positive")
	}
	results := make([]EvaluationResult, 0, len(cases))
	for _, item := range cases {
		relevant := make(map[string]bool)
		for _, id := range item.Relevant {
			relevant[id] = true
		}
		ranking := rankings[item.ID]
		result := EvaluationResult{CaseID: item.ID, Answerable: item.Answerable, Unanswerable: !item.Answerable, CitationOK: true}
		seen := make(map[string]bool, len(ranking))
		hits := 0
		for _, id := range ranking {
			if seen[id] {
				continue
			}
			seen[id] = true
			if !authorized[item.ID][id] {
				result.Unauthorized++
			}
		}
		seen = make(map[string]bool, len(ranking))
		dcg := 0.0
		position := 0
		for _, id := range ranking {
			if seen[id] {
				continue
			}
			seen[id] = true
			if position >= k {
				continue
			}
			if relevant[id] {
				hits++
				if result.ReciprocalRank == 0 {
					result.ReciprocalRank = 1 / float64(position+1)
				}
				dcg += 1 / math.Log2(float64(position+2))
			}
			position++
		}
		if len(relevant) > 0 {
			result.RecallAtK = float64(hits) / float64(len(relevant))
			idealHits := min(k, len(relevant))
			idcg := 0.0
			for position := 0; position < idealHits; position++ {
				idcg += 1 / math.Log2(float64(position+2))
			}
			result.NDCGAtK = dcg / idcg
		}
		if item.Answerable {
			result.CitationOK = len(citations[item.ID]) > 0
			for _, id := range citations[item.ID] {
				if !relevant[id] || !authorized[item.ID][id] {
					result.CitationOK = false
				}
			}
		} else {
			result.CitationOK = len(citations[item.ID]) == 0
			result.AbstentionOK = len(relevant) == 0 && len(ranking) == 0 && len(citations[item.ID]) == 0
		}
		results = append(results, result)
	}
	return results, nil
}

func SummarizeEvaluation(results []EvaluationResult) map[string]float64 {
	summary := map[string]float64{"cases": float64(len(results))}
	if len(results) == 0 {
		return summary
	}
	answerableCases, abstentionCases, correctAbstentions := 0.0, 0.0, 0.0
	for _, result := range results {
		if result.Answerable {
			answerableCases++
			summary["recall"] += result.RecallAtK
			summary["mrr"] += result.ReciprocalRank
			summary["ndcg"] += result.NDCGAtK
		}
		if result.Unanswerable {
			abstentionCases++
			if result.AbstentionOK {
				correctAbstentions++
			}
		}
		summary["unauthorized"] += float64(result.Unauthorized)
		if !result.CitationOK {
			summary["citation_failures"]++
		}
	}
	if answerableCases > 0 {
		summary["recall"] /= answerableCases
		summary["mrr"] /= answerableCases
		summary["ndcg"] /= answerableCases
	}
	if abstentionCases > 0 {
		summary["abstention_accuracy"] = correctAbstentions / abstentionCases
	}
	return summary
}

func StableCaseIDs(cases []EvaluationCase) []string {
	ids := make([]string, 0, len(cases))
	for _, item := range cases {
		ids = append(ids, item.ID)
	}
	sort.Strings(ids)
	return ids
}
