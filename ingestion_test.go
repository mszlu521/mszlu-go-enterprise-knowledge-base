package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIngestIsIdempotentAndNewVersionWithdrawsOld(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "runbook.md")
	if err := os.WriteFile(source, []byte("version one"), 0600); err != nil {
		t.Fatal(err)
	}
	store := FileObjectStore{Root: filepath.Join(root, "objects")}
	catalog := &CatalogFile{Path: filepath.Join(root, "meta", "catalog.json")}
	req := IngestRequest{Tenant: "beichen", DocumentID: "runbook", Version: 1, SourcePath: source, ContentType: "text/markdown"}
	one, err := IngestDocument(store, catalog, req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := IngestDocument(store, catalog, req)
	if err != nil {
		t.Fatal(err)
	}
	if one.ObjectKey != replay.ObjectKey || one.CreatedAt != replay.CreatedAt {
		t.Fatalf("replay changed record: first=%+v replay=%+v", one, replay)
	}
	if err := os.WriteFile(source, []byte("version two"), 0600); err != nil {
		t.Fatal(err)
	}
	req.Version = 2
	two, err := IngestDocument(store, catalog, req)
	if err != nil {
		t.Fatal(err)
	}
	if two.State != DocumentActive || two.Version != 2 {
		t.Fatalf("new version not active: %+v", two)
	}
	got, err := catalog.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Documents) != 2 || got.Documents[0].State != DocumentWithdrawn || got.Documents[1].State != DocumentActive {
		t.Fatalf("unexpected lifecycle: %+v", got.Documents)
	}
}

func TestIngestRejectsChangedImmutableVersion(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "policy.md")
	if err := os.WriteFile(source, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	store := FileObjectStore{Root: filepath.Join(root, "objects")}
	catalog := &CatalogFile{Path: filepath.Join(root, "catalog.json")}
	req := IngestRequest{Tenant: "beichen", DocumentID: "policy", Version: 1, SourcePath: source}
	if _, err := IngestDocument(store, catalog, req); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := IngestDocument(store, catalog, req)
	if err == nil || !strings.Contains(err.Error(), "immutable") {
		t.Fatalf("error=%v, want immutable rejection", err)
	}
}

func TestIngestRejectsTraversalAndUnsupportedType(t *testing.T) {
	root := t.TempDir()
	store := FileObjectStore{Root: filepath.Join(root, "objects")}
	catalog := &CatalogFile{Path: filepath.Join(root, "catalog.json")}
	source := filepath.Join(root, "file.txt")
	if err := os.WriteFile(source, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, req := range []IngestRequest{{Tenant: "../other", DocumentID: "x", Version: 1, SourcePath: source}, {Tenant: "beichen", DocumentID: "x", Version: 1, SourcePath: source, ContentType: "application/x-executable"}} {
		if _, err := IngestDocument(store, catalog, req); err == nil {
			t.Fatal("unsafe request accepted")
		}
	}
	if _, err := store.Put("../outside", strings.NewReader("x")); err == nil {
		t.Fatal("path traversal accepted")
	}
}

type failingObjectStore struct{ err error }

func (s failingObjectStore) Put(string, io.Reader) (int64, error) { return 0, s.err }
func (s failingObjectStore) Delete(string) error                  { return nil }

func TestIngestDoesNotWriteCatalogWhenObjectWriteFails(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "manual.md")
	if err := os.WriteFile(source, []byte("manual"), 0600); err != nil {
		t.Fatal(err)
	}
	catalog := &CatalogFile{Path: filepath.Join(root, "catalog.json")}
	_, err := IngestDocument(failingObjectStore{err: errors.New("object store offline")}, catalog, IngestRequest{Tenant: "beichen", DocumentID: "manual", Version: 1, SourcePath: source})
	if err == nil || !strings.Contains(err.Error(), "offline") {
		t.Fatalf("error=%v, want object failure", err)
	}
	got, readErr := catalog.Read()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if len(got.Documents) != 0 {
		t.Fatalf("catalog changed after object failure: %+v", got.Documents)
	}
}
