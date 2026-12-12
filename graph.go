package main

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

type GraphNode struct {
	ID, Tenant, Label string
	Active            bool
	EvidenceChunk     string
}
type GraphEdge struct {
	ID, Tenant, From, To, Relation string
	Active                         bool
	EvidenceChunk                  string
}

func graphSources(nodes map[string]GraphNode, edge GraphEdge) [3]string {
	return [3]string{nodes[edge.From].EvidenceChunk, edge.EvidenceChunk, nodes[edge.To].EvidenceChunk}
}

func GraphEvidenceIDs(nodes map[string]GraphNode, paths [][]GraphEdge) []string {
	seen := make(map[string]bool)
	ids := make([]string, 0)
	for _, path := range paths {
		for _, edge := range path {
			for _, id := range graphSources(nodes, edge) {
				if strings.TrimSpace(id) != "" && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	sort.Strings(ids)
	return ids
}

func AuthorizedPaths(principal SearchPrincipal, nodes map[string]GraphNode, edges []GraphEdge, start string, depth int) ([][]GraphEdge, error) {
	if principal.Tenant == "" || start == "" || depth < 1 || depth > 5 {
		return nil, errors.New("tenant, start and depth 1-5 are required")
	}
	root, ok := nodes[start]
	if !ok || root.ID != start || !root.Active || root.Tenant != principal.Tenant {
		return nil, fmt.Errorf("start node is not authorized")
	}
	paths := make([][]GraphEdge, 0)
	var walk func(string, int, []GraphEdge, map[string]bool)
	walk = func(current string, remaining int, path []GraphEdge, visited map[string]bool) {
		if remaining == 0 {
			if len(path) > 0 {
				copyPath := append([]GraphEdge(nil), path...)
				paths = append(paths, copyPath)
			}
			return
		}
		for _, edge := range edges {
			if !edge.Active || edge.Tenant != principal.Tenant || edge.From != current {
				continue
			}
			next, exists := nodes[edge.To]
			if !exists || next.ID != edge.To || !next.Active || next.Tenant != principal.Tenant || strings.TrimSpace(edge.EvidenceChunk) == "" || visited[next.ID] {
				continue
			}
			visited[next.ID] = true
			walk(next.ID, remaining-1, append(path, edge), visited)
			delete(visited, next.ID)
		}
	}
	walk(start, depth, nil, map[string]bool{start: true})
	sort.Slice(paths, func(i, j int) bool { return paths[i][0].ID < paths[j][0].ID })
	return paths, nil
}

// Only complete paths contribute passages. The caller supplies freshly authorized rows.
func ExpandGraphCandidates(principal SearchPrincipal, nodes map[string]GraphNode, paths [][]GraphEdge, authorizedEvidence map[string]SearchHit) ([]SearchHit, error) {
	if principal.Tenant == "" {
		return nil, errors.New("tenant is required")
	}
	byID := make(map[string]SearchHit)
	for _, path := range paths {
		pathHits := make([]SearchHit, 0, len(path))
		valid := len(path) > 0
		for i, edge := range path {
			from, to := nodes[edge.From], nodes[edge.To]
			if !edge.Active || edge.Tenant != principal.Tenant || !from.Active || !to.Active ||
				from.ID != edge.From || to.ID != edge.To || from.Tenant != principal.Tenant || to.Tenant != principal.Tenant ||
				(i > 0 && path[i-1].To != edge.From) {
				valid = false
				break
			}
			for _, id := range graphSources(nodes, edge) {
				hit, ok := authorizedEvidence[id]
				if !ok || strings.TrimSpace(id) == "" || hit.ChunkID != id || hit.Tenant != principal.Tenant ||
					hit.State != "active" || hit.Version < 1 || hit.PageNo < 1 || strings.TrimSpace(hit.DocumentID) == "" ||
					strings.TrimSpace(hit.SourceRef) == "" || strings.TrimSpace(hit.Body) == "" {
					valid = false
					break
				}
				pathHits = append(pathHits, hit)
			}
			if !valid {
				break
			}
		}
		if !valid {
			continue
		}
		for _, hit := range pathHits {
			byID[hit.ChunkID] = hit
		}
	}
	result := make([]SearchHit, 0, len(byID))
	for _, hit := range byID {
		result = append(result, hit)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ChunkID < result[j].ChunkID })
	return result, nil
}

func SearchGraph(ctx context.Context, pool *pgxpool.Pool, who SearchPrincipal, nodes map[string]GraphNode, edges []GraphEdge, start string, depth int) ([]SearchHit, error) {
	paths, err := AuthorizedPaths(who, nodes, edges, start, depth)
	if err != nil {
		return nil, err
	}
	ids := GraphEvidenceIDs(nodes, paths)
	if len(ids) == 0 {
		return nil, nil
	}
	visible, err := LoadAuthorizedChunks(ctx, pool, who, ids)
	if err != nil {
		return nil, err
	}
	return ExpandGraphCandidates(who, nodes, paths, visible)
}
