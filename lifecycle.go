package main

import (
	"errors"
	"fmt"
	"sort"
)

type DerivedRecord struct {
	Kind, ID, Tenant, DocumentID string
	Version                      int
	Active                       bool
	SourceChunk                  string
}

type LifecycleStore struct {
	Documents []DocumentRecord
	Derived   []DerivedRecord
}

func (s *LifecycleStore) Withdraw(tenant, documentID string, version int) error {
	if tenant == "" || documentID == "" || version < 1 {
		return errors.New("document identity and positive version are required")
	}
	found := false
	for i := range s.Documents {
		if s.Documents[i].Tenant == tenant && s.Documents[i].ID == documentID && s.Documents[i].Version == version {
			s.Documents[i].State = DocumentWithdrawn
			found = true
		}
	}
	if !found {
		return errors.New("document version not found")
	}
	for i := range s.Derived {
		if s.Derived[i].Tenant == tenant && s.Derived[i].DocumentID == documentID && s.Derived[i].Version == version {
			s.Derived[i].Active = false
		}
	}
	return nil
}

func (s *LifecycleStore) Delete(tenant, documentID string, version int) error {
	if err := s.Withdraw(tenant, documentID, version); err != nil {
		return err
	}
	kept := s.Documents[:0]
	for _, doc := range s.Documents {
		if !(doc.Tenant == tenant && doc.ID == documentID && doc.Version == version) {
			kept = append(kept, doc)
		}
	}
	s.Documents = kept
	derived := s.Derived[:0]
	for _, item := range s.Derived {
		if !(item.Tenant == tenant && item.DocumentID == documentID && item.Version == version) {
			derived = append(derived, item)
		}
	}
	s.Derived = derived
	return nil
}

func (s LifecycleStore) ActiveReferences(tenant, documentID string, version int) []DerivedRecord {
	result := make([]DerivedRecord, 0)
	for _, item := range s.Derived {
		if item.Tenant == tenant && item.DocumentID == documentID && item.Version == version && item.Active {
			result = append(result, item)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func ValidateLifecycle(s LifecycleStore) error {
	type documentKey struct{ tenant, id string }
	type versionKey struct {
		documentKey
		version int
	}
	active := make(map[documentKey]int)
	activeVersions := make(map[versionKey]struct{})
	for _, doc := range s.Documents {
		if doc.State == DocumentActive {
			key := documentKey{tenant: doc.Tenant, id: doc.ID}
			active[key]++
			activeVersions[versionKey{documentKey: key, version: doc.Version}] = struct{}{}
		}
	}
	for key, count := range active {
		if count != 1 {
			return fmt.Errorf("document %q in tenant %q has %d active versions", key.id, key.tenant, count)
		}
	}
	for _, item := range s.Derived {
		if item.Active {
			if item.SourceChunk == "" {
				return fmt.Errorf("derived record %q has no source", item.ID)
			}
			key := versionKey{documentKey: documentKey{tenant: item.Tenant, id: item.DocumentID}, version: item.Version}
			if _, exists := activeVersions[key]; !exists {
				return fmt.Errorf("active derived record %q has no matching active document version", item.ID)
			}
		}
	}
	return nil
}
