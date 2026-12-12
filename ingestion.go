package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const maxDocumentBytes int64 = 5 << 20

var identifierPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

type DocumentState string

const (
	DocumentActive    DocumentState = "active"
	DocumentWithdrawn DocumentState = "withdrawn"
)

type DocumentRecord struct {
	ID          string        `json:"id"`
	Tenant      string        `json:"tenant"`
	Version     int           `json:"version"`
	ObjectKey   string        `json:"object_key"`
	SHA256      string        `json:"sha256"`
	Bytes       int64         `json:"bytes"`
	ContentType string        `json:"content_type"`
	State       DocumentState `json:"state"`
	CreatedAt   time.Time     `json:"created_at"`
	WithdrawnAt *time.Time    `json:"withdrawn_at,omitempty"`
}

type Catalog struct {
	SchemaVersion int              `json:"schema_version"`
	Documents     []DocumentRecord `json:"documents"`
}

// FileObjectStore is a local adapter with the same put/delete boundary as an
// S3-compatible store. It keeps the lesson reproducible without contacting a
// cloud service; a later adapter can implement ObjectStore against MinIO.
type ObjectStore interface {
	Put(key string, body io.Reader) (int64, error)
	Delete(key string) error
}

type FileObjectStore struct{ Root string }

func (s FileObjectStore) Put(key string, body io.Reader) (int64, error) {
	path, err := safeObjectPath(s.Root, key)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return 0, fmt.Errorf("create object directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".upload-*")
	if err != nil {
		return 0, fmt.Errorf("create object temp: %w", err)
	}
	tmpName := tmp.Name()
	removeTemp := true
	defer func() {
		_ = tmp.Close()
		if removeTemp {
			_ = os.Remove(tmpName)
		}
	}()
	written, err := io.Copy(tmp, io.LimitReader(body, maxDocumentBytes+1))
	if err != nil {
		return 0, fmt.Errorf("write object: %w", err)
	}
	if written > maxDocumentBytes {
		return 0, fmt.Errorf("document exceeds %d bytes", maxDocumentBytes)
	}
	if err := tmp.Sync(); err != nil {
		return 0, fmt.Errorf("sync object: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return 0, fmt.Errorf("close object: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return 0, fmt.Errorf("commit object: %w", err)
	}
	removeTemp = false
	return written, nil
}

func (s FileObjectStore) Delete(key string) error {
	path, err := safeObjectPath(s.Root, key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("delete object: %w", err)
	}
	return nil
}

type CatalogFile struct {
	Path string
	mu   sync.Mutex
}

func (f *CatalogFile) Read() (Catalog, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readLocked()
}

func (f *CatalogFile) Update(fn func(*Catalog) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	catalog, err := f.readLocked()
	if err != nil {
		return err
	}
	if err := fn(&catalog); err != nil {
		return err
	}
	return f.writeLocked(catalog)
}

func (f *CatalogFile) readLocked() (Catalog, error) {
	if err := os.MkdirAll(filepath.Dir(f.Path), 0700); err != nil {
		return Catalog{}, fmt.Errorf("create catalog directory: %w", err)
	}
	data, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) {
		return Catalog{SchemaVersion: 1, Documents: []DocumentRecord{}}, nil
	}
	if err != nil {
		return Catalog{}, fmt.Errorf("read catalog: %w", err)
	}
	var catalog Catalog
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, fmt.Errorf("decode catalog: %w", err)
	}
	if catalog.SchemaVersion != 1 {
		return Catalog{}, fmt.Errorf("unsupported catalog schema %d", catalog.SchemaVersion)
	}
	return catalog, nil
}

func (f *CatalogFile) writeLocked(catalog Catalog) error {
	data, err := json.MarshalIndent(catalog, "", "  ")
	if err != nil {
		return fmt.Errorf("encode catalog: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.Path), ".catalog-*")
	if err != nil {
		return fmt.Errorf("create catalog temp: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write catalog: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync catalog: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close catalog: %w", err)
	}
	if err := replaceFile(tmpName, f.Path); err != nil {
		return fmt.Errorf("commit catalog: %w", err)
	}
	return nil
}

func replaceFile(temp, target string) error {
	backup := target + ".previous"
	_ = os.Remove(backup)
	if err := os.Rename(target, backup); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(temp, target); err != nil {
		_ = os.Rename(backup, target)
		return err
	}
	_ = os.Remove(backup)
	return nil
}

type IngestRequest struct {
	Tenant      string
	DocumentID  string
	Version     int
	SourcePath  string
	ContentType string
}

func IngestDocument(store ObjectStore, catalog *CatalogFile, request IngestRequest) (DocumentRecord, error) {
	if request.ContentType == "" {
		request.ContentType = mime.TypeByExtension(strings.ToLower(filepath.Ext(request.SourcePath)))
		if request.ContentType == "" && strings.EqualFold(filepath.Ext(request.SourcePath), ".md") {
			request.ContentType = "text/markdown"
		}
	}
	if err := validateIngestRequest(request); err != nil {
		return DocumentRecord{}, err
	}
	file, err := os.Open(request.SourcePath)
	if err != nil {
		return DocumentRecord{}, fmt.Errorf("open source: %w", err)
	}
	defer file.Close()
	stat, err := file.Stat()
	if err != nil {
		return DocumentRecord{}, fmt.Errorf("stat source: %w", err)
	}
	if stat.Size() > maxDocumentBytes {
		return DocumentRecord{}, fmt.Errorf("document exceeds %d bytes", maxDocumentBytes)
	}
	body, err := io.ReadAll(io.LimitReader(file, maxDocumentBytes+1))
	if err != nil {
		return DocumentRecord{}, fmt.Errorf("read source: %w", err)
	}
	if int64(len(body)) > maxDocumentBytes {
		return DocumentRecord{}, fmt.Errorf("document exceeds %d bytes", maxDocumentBytes)
	}
	hash := sha256.Sum256(body)
	digest := hex.EncodeToString(hash[:])
	key := fmt.Sprintf("%s/%s/v%d/%s", request.Tenant, request.DocumentID, request.Version, digest)
	catalogValue, err := catalog.Read()
	if err != nil {
		return DocumentRecord{}, err
	}
	for _, existing := range catalogValue.Documents {
		if existing.Tenant != request.Tenant || existing.ID != request.DocumentID || existing.Version != request.Version {
			continue
		}
		if existing.SHA256 != digest {
			return DocumentRecord{}, fmt.Errorf("document %s v%d is immutable; create a higher version", request.DocumentID, request.Version)
		}
		return existing, nil
	}
	if _, err := store.Put(key, strings.NewReader(string(body))); err != nil {
		return DocumentRecord{}, err
	}
	record := DocumentRecord{ID: request.DocumentID, Tenant: request.Tenant, Version: request.Version, ObjectKey: key, SHA256: digest, Bytes: int64(len(body)), ContentType: request.ContentType, State: DocumentActive, CreatedAt: time.Now().UTC()}
	if err := catalog.Update(func(c *Catalog) error {
		for i := range c.Documents {
			if c.Documents[i].Tenant == request.Tenant && c.Documents[i].ID == request.DocumentID && c.Documents[i].State == DocumentActive {
				withdrawn := time.Now().UTC()
				c.Documents[i].State = DocumentWithdrawn
				c.Documents[i].WithdrawnAt = &withdrawn
			}
		}
		c.Documents = append(c.Documents, record)
		sort.Slice(c.Documents, func(i, j int) bool {
			if c.Documents[i].Tenant != c.Documents[j].Tenant {
				return c.Documents[i].Tenant < c.Documents[j].Tenant
			}
			if c.Documents[i].ID != c.Documents[j].ID {
				return c.Documents[i].ID < c.Documents[j].ID
			}
			return c.Documents[i].Version < c.Documents[j].Version
		})
		return nil
	}); err != nil {
		_ = store.Delete(key)
		return DocumentRecord{}, fmt.Errorf("catalog update failed: %w", err)
	}
	return record, nil
}

func validateIngestRequest(request IngestRequest) error {
	if !identifierPattern.MatchString(request.Tenant) || !identifierPattern.MatchString(request.DocumentID) {
		return errors.New("tenant and document ID must use lowercase letters, digits, dot, underscore or hyphen")
	}
	if request.Version < 1 {
		return errors.New("version must be at least 1")
	}
	if strings.TrimSpace(request.SourcePath) == "" {
		return errors.New("source path is required")
	}
	if request.ContentType == "" {
		return errors.New("content type cannot be determined; pass text/plain, text/markdown or application/pdf explicitly")
	}
	if request.ContentType != "text/plain" && request.ContentType != "text/markdown" && request.ContentType != "application/pdf" {
		return fmt.Errorf("unsupported content type %q", request.ContentType)
	}
	return nil
}

func safeObjectPath(root, key string) (string, error) {
	if root == "" || key == "" || filepath.IsAbs(key) || strings.Contains(key, "..") {
		return "", errors.New("unsafe object path")
	}
	path := filepath.Join(root, filepath.FromSlash(key))
	cleanRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	cleanPath, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if cleanPath != cleanRoot && !strings.HasPrefix(cleanPath, cleanRoot+string(os.PathSeparator)) {
		return "", errors.New("object path escapes store root")
	}
	return cleanPath, nil
}
