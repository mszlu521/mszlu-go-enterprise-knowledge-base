package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDoclingClientSubmitsPollsAndFetchesJSON(t *testing.T) {
	var pollCount int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/convert/file/async":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			files := r.MultipartForm.File["files"]
			if len(files) != 1 || files[0].Filename != "manual.pdf" {
				t.Errorf("unexpected files: %+v", files)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.FormValue("to_formats") != "json" || r.FormValue("do_ocr") != "true" || r.FormValue("do_table_structure") != "true" || r.FormValue("abort_on_error") != "true" {
				t.Errorf("unexpected form: %+v", r.MultipartForm.Value)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"task_id":"task-1","task_status":"pending"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/status/poll/task-1":
			pollCount++
			status := `{"task_id":"task-1","task_status":"started"}`
			if pollCount > 1 {
				status = `{"task_id":"task-1","task_status":"success"}`
			}
			_, _ = w.Write([]byte(status))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/result/task-1":
			_, _ = w.Write([]byte(`{"status":"success","processing_time":0.4,"document":{"md_content":"# 标题","json_content":{"pages":[]}},"errors":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	client.PollEvery = time.Millisecond
	client.PollTimeout = time.Second
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("synthetic pdf bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := client.ConvertFile(context.Background(), file)
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != "success" || result.Markdown != "# 标题" || pollCount != 2 {
		t.Fatalf("unexpected result: %+v polls=%d", result, pollCount)
	}
}

func TestDoclingClientDoesNotAcceptMalformedTaskID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"task_id":"../escape","task_status":"pending"}`))
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = client.ConvertFile(context.Background(), file)
	if err == nil || !strings.Contains(err.Error(), "invalid task ID") {
		t.Fatalf("error=%v", err)
	}
}

func TestDoclingClientStopsOnFailureAndContext(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"task_id":"task-fail","task_status":"pending"}`))
			return
		}
		_, _ = w.Write([]byte(`{"task_id":"task-fail","task_status":"failure"}`))
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	client.PollEvery = time.Millisecond
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = client.ConvertFile(context.Background(), file)
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("error=%v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = client.ConvertFile(ctx, file)
	if err == nil {
		t.Fatal("canceled request returned success")
	}
}

func TestDoclingClientRejectsResultWithoutJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"task_id":"task-1","task_status":"pending"}`))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v1/status/poll/") {
			_, _ = w.Write([]byte(`{"task_id":"task-1","task_status":"success"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"success","document":{"md_content":"text","json_content":null}}`))
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("test file"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = client.ConvertFile(context.Background(), file)
	if err == nil || !strings.Contains(err.Error(), "no json document") {
		t.Fatalf("error=%v, want missing JSON rejection", err)
	}
}

func TestDoclingClientRejectsOversizedDocument(t *testing.T) {
	var requested bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = true
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "large.pdf")
	if err := os.WriteFile(file, make([]byte, maxParserUploadBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = client.ConvertFile(context.Background(), file)
	if err == nil || !strings.Contains(err.Error(), "document exceeds") {
		t.Fatalf("error=%v, want upload limit error", err)
	}
	if requested {
		t.Fatal("oversized document was submitted")
	}
}

func TestDoclingClientRejectsMismatchedPollTaskID(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"task_id":"task-1","task_status":"pending"}`))
			return
		}
		_, _ = w.Write([]byte(`{"task_id":"task-other","task_status":"success"}`))
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	client.PollEvery = time.Millisecond
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("test file"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = client.ConvertFile(context.Background(), file)
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("error=%v, want mismatched task ID error", err)
	}
}

func TestReadResponseRejectsOversizedBody(t *testing.T) {
	response := &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(strings.Repeat("x", int(maxParserResponseBytes+1))))}
	_, err := readResponse(response)
	if err == nil || !strings.Contains(err.Error(), "response exceeds") {
		t.Fatalf("error=%v, want response size error", err)
	}
}

func TestDoclingClientStopsPollingWhenContextIsCanceled(t *testing.T) {
	pollStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`{"task_id":"task-1","task_status":"pending"}`))
			return
		}
		select {
		case <-pollStarted:
		default:
			close(pollStarted)
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(file, []byte("test file"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := client.ConvertFile(ctx, file); done <- err }()
	select {
	case <-pollStarted:
	case <-time.After(time.Second):
		cancel()
		t.Fatal("poll request did not start")
	}
	cancel()
	select {
	case err := <-done:
		t.Logf("poll canceled: %v", err)
		if err == nil || !strings.Contains(err.Error(), "context canceled") || !strings.Contains(err.Error(), "task-1") {
			t.Fatalf("error=%v, want context cancellation", err)
		}
	case <-time.After(time.Second):
		t.Fatal("client continued polling after cancellation")
	}
}

func TestDoclingPartialKeepsPreviousDocument(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/convert/file/async":
			io.WriteString(w, `{"task_id":"task-2","task_status":"pending"}`)
		case "/v1/status/poll/task-2":
			io.WriteString(w, `{"task_id":"task-2","task_status":"success"}`)
		case "/v1/result/task-2":
			io.WriteString(w, `{"status":"partial_success","document":{"json_content":{"texts":[]}},"errors":[{"page":2,"message":"OCR incomplete"}]}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "manual.pdf")
	if err := os.WriteFile(source, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	previous := ParsedDocument{TaskID: "task-1", Status: "success", JSON: json.RawMessage(`{"texts":[{"text":"03:30"}]}`)}
	complete, err := SaveParseResult(dir, source, previous)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.ConvertFile(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	review, err := SaveParseResult(dir, source, result)
	if err == nil || !strings.Contains(err.Error(), "task-2") || filepath.Base(review) != "manual.pdf.task-2.review.json" {
		t.Fatalf("review=%s err=%v", review, err)
	}
	t.Log(err)
	data, err := os.ReadFile(review)
	if err != nil {
		t.Fatal(err)
	}
	var report struct {
		TaskID string `json:"task_id"`
		Status string `json:"status"`
		Errors []struct {
			Page    int
			Message string
		} `json:"errors"`
		Document json.RawMessage `json:"json_content"`
	}
	if err := json.Unmarshal(data, &report); err != nil {
		t.Fatal(err)
	}
	if report.TaskID != "task-2" || report.Status != "partial_success" || len(report.Errors) != 1 || report.Errors[0].Page != 2 || report.Errors[0].Message != "OCR incomplete" || len(report.Document) == 0 {
		t.Fatalf("missing review details: %s", data)
	}
	t.Logf("page=%d message=%s", report.Errors[0].Page, report.Errors[0].Message)
	original, err := os.ReadFile(complete)
	if err != nil || string(original) != string(previous.JSON) {
		t.Fatalf("previous document changed: %s %v", original, err)
	}
}

func TestDoclingKeepsWarningsAndRejectsInvalidDocument(t *testing.T) {
	dir := t.TempDir()
	result := ParsedDocument{TaskID: "task-3", Status: "success", JSON: json.RawMessage(`{"pages":{}}`), Errors: []json.RawMessage{json.RawMessage(`"missing page"`)}}
	path, err := SaveParseResult(dir, "manual.pdf", result)
	if err == nil || !strings.HasSuffix(path, ".review.json") {
		t.Fatalf("warning lost: %s %v", path, err)
	}
	result.Errors = nil
	result.Status = "partial_success"
	if _, err := SaveParseResult(dir, "manual.pdf", result); err == nil {
		t.Fatal("partial result accepted")
	}
	result.Status = "success"
	for _, bad := range []string{"null", "[]", "true", `"text"`, ""} {
		result.JSON = json.RawMessage(bad)
		if _, err := SaveParseResult(dir, "manual.pdf", result); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "manual.pdf.docling.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected complete document")
	}
}

func TestDoclingSubmissionRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/convert/file/async" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		http.Error(w, "internal diagnostic", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	client, err := NewDoclingClient(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(t.TempDir(), "manual.pdf")
	if err := os.WriteFile(source, []byte("sample"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := client.ConvertFile(context.Background(), source)
	if err == nil || err.Error() != "parser HTTP 503" || result.TaskID != "" {
		t.Fatalf("task=%q err=%v", result.TaskID, err)
	}
	t.Log(err)
}
