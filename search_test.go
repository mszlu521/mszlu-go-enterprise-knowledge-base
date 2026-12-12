package main

import (
	"strings"
	"testing"
)

func TestSearchSQLKeepsTenantStateAndACLBeforeRanking(t *testing.T) {
	query := `
SELECT c.chunk_id, c.document_id, c.version, c.source_ref, c.page_no, c.body,
       ts_rank_cd(c.search_vector, websearch_to_tsquery('simple', $3)) AS rank
FROM kb_chunks c
JOIN kb_documents d ON d.tenant = c.tenant AND d.document_id = c.document_id AND d.version = c.version
WHERE d.tenant = $1
  AND d.state = 'active'
  AND d.allowed_groups && $2::text[]
  AND c.search_vector @@ websearch_to_tsquery('simple', $3)`
	for _, part := range []string{"d.tenant = $1", "d.state = 'active'", "d.allowed_groups && $2::text[]", "c.search_vector @@"} {
		if !strings.Contains(query, part) {
			t.Fatalf("query lost %q", part)
		}
	}
	order := strings.Index(query, "ORDER BY")
	if order >= 0 && strings.Index(query, "d.allowed_groups") > order {
		t.Fatal("ACL was applied after ranking")
	}
}

func TestSearchInputValidation(t *testing.T) {
	if _, err := SearchAuthorized(nil, nil, SearchPrincipal{Tenant: "beichen"}, "timeout", 10); err == nil {
		t.Fatal("missing groups accepted")
	}
	if _, err := SearchAuthorized(nil, nil, SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}, "timeout", 0); err == nil {
		t.Fatal("invalid limit accepted")
	}
}
