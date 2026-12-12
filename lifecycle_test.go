package main

import "testing"

func TestWithdrawInvalidatesAllDerivedRecords(t *testing.T) {
	store := LifecycleStore{Documents: []DocumentRecord{{Tenant: "beichen", ID: "runbook", Version: 1, State: DocumentActive}}, Derived: []DerivedRecord{{Kind: "chunk", ID: "c1", Tenant: "beichen", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "c1"}, {Kind: "graph-edge", ID: "e1", Tenant: "beichen", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "c1"}}}
	if err := store.Withdraw("beichen", "runbook", 1); err != nil {
		t.Fatal(err)
	}
	if len(store.ActiveReferences("beichen", "runbook", 1)) != 0 {
		t.Fatal("derived reference remained active")
	}
	if err := ValidateLifecycle(store); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteRemovesDocumentAndDerivedRecords(t *testing.T) {
	store := LifecycleStore{Documents: []DocumentRecord{{Tenant: "beichen", ID: "runbook", Version: 1, State: DocumentActive}}, Derived: []DerivedRecord{{Kind: "vector", ID: "v1", Tenant: "beichen", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "c1"}}}
	if err := store.Delete("beichen", "runbook", 1); err != nil {
		t.Fatal(err)
	}
	if len(store.Documents) != 0 || len(store.Derived) != 0 {
		t.Fatalf("delete incomplete: %+v", store)
	}
}

func TestDeleteOnlyTargetsExactTenantAndVersion(t *testing.T) {
	store := LifecycleStore{
		Documents: []DocumentRecord{
			{Tenant: "beichen", ID: "runbook", Version: 1, State: DocumentActive},
			{Tenant: "other-company", ID: "runbook", Version: 1, State: DocumentActive},
		},
		Derived: []DerivedRecord{
			{Kind: "chunk", ID: "beichen-c1", Tenant: "beichen", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "beichen-c1"},
			{Kind: "chunk", ID: "other-c1", Tenant: "other-company", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "other-c1"},
		},
	}
	if err := store.Delete("beichen", "runbook", 1); err != nil {
		t.Fatal(err)
	}
	if len(store.Documents) != 1 || store.Documents[0].Tenant != "other-company" {
		t.Fatalf("delete crossed tenant boundary: %+v", store.Documents)
	}
	if len(store.Derived) != 1 || store.Derived[0].Tenant != "other-company" {
		t.Fatalf("derived delete crossed tenant boundary: %+v", store.Derived)
	}
}

func TestValidateLifecycleRejectsMultipleActiveVersions(t *testing.T) {
	store := LifecycleStore{Documents: []DocumentRecord{{Tenant: "beichen", ID: "runbook", Version: 1, State: DocumentActive}, {Tenant: "beichen", ID: "runbook", Version: 2, State: DocumentActive}}}
	if err := ValidateLifecycle(store); err == nil {
		t.Fatal("multiple active versions accepted")
	}
}

func TestValidateLifecycleRejectsDerivedRecordFromWithdrawnVersion(t *testing.T) {
	store := LifecycleStore{
		Documents: []DocumentRecord{
			{Tenant: "beichen", ID: "runbook", Version: 1, State: DocumentWithdrawn},
			{Tenant: "beichen", ID: "runbook", Version: 2, State: DocumentActive},
		},
		Derived: []DerivedRecord{{Kind: "vector", ID: "v1", Tenant: "beichen", DocumentID: "runbook", Version: 1, Active: true, SourceChunk: "c1"}},
	}
	if err := ValidateLifecycle(store); err == nil {
		t.Fatal("active derived record from a withdrawn version passed")
	}
	store.Derived[0].Active = false
	if err := ValidateLifecycle(store); err != nil {
		t.Fatalf("inactive derived record from a withdrawn version failed: %v", err)
	}
}

func TestValidateLifecycleKeepsTenantAndIDBoundariesSeparate(t *testing.T) {
	store := LifecycleStore{
		Documents: []DocumentRecord{{Tenant: "a/b", ID: "c", Version: 1, State: DocumentActive}},
		Derived:   []DerivedRecord{{Kind: "chunk", ID: "c1", Tenant: "a", DocumentID: "b/c", Version: 1, Active: true, SourceChunk: "c1"}},
	}
	if err := ValidateLifecycle(store); err == nil {
		t.Fatal("tenant and document IDs with the same slash-joined key were treated as equal")
	}
}
