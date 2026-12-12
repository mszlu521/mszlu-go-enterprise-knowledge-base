package main

import (
	"errors"
	"sort"
)

type RankedCandidate struct {
	ChunkID string
	Tenant  string
	Source  string
	Text    string
	Rank    int
	Score   float64
	Allowed bool
}

type HybridCandidate struct {
	ChunkID string
	Tenant  string
	Source  string
	Score   float64
	Ranks   map[string]int
}

func FuseAuthorized(principal SearchPrincipal, lists map[string][]RankedCandidate, rrfK int, limit int) ([]HybridCandidate, error) {
	if principal.Tenant == "" || rrfK < 1 || limit < 1 || limit > 100 {
		return nil, errors.New("tenant, positive rrfK and limit are required")
	}
	scores := make(map[string]*HybridCandidate)
	for name, list := range lists {
		for index, candidate := range list {
			rank := candidate.Rank
			if rank < 1 {
				rank = index + 1
			}
			if !candidate.Allowed || candidate.Tenant != principal.Tenant {
				continue
			}
			result := scores[candidate.ChunkID]
			if result == nil {
				result = &HybridCandidate{ChunkID: candidate.ChunkID, Tenant: candidate.Tenant, Source: candidate.Source, Ranks: map[string]int{}}
				scores[candidate.ChunkID] = result
			}
			result.Score += 1.0 / float64(rrfK+rank)
			result.Ranks[name] = rank
		}
	}
	results := make([]HybridCandidate, 0, len(scores))
	for _, candidate := range scores {
		results = append(results, *candidate)
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].ChunkID < results[j].ChunkID
	})
	if len(results) > limit {
		results = results[:limit]
	}
	return results, nil
}
