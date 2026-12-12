package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var taskIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,160}$`)

const (
	maxParserUploadBytes   int64 = 5 << 20
	maxParserResponseBytes int64 = 2 << 20
)

type DoclingClient struct {
	BaseURL     *url.URL
	HTTPClient  *http.Client
	PollEvery   time.Duration
	PollTimeout time.Duration
}

type parserTask struct {
	TaskID     string `json:"task_id"`
	TaskStatus string `json:"task_status"`
}

type ParsedDocument struct {
	TaskID         string
	Status         string
	Markdown       string
	JSON           json.RawMessage
	ProcessingTime float64
	Errors         []json.RawMessage
}

type parserResult struct {
	Document struct {
		Markdown string          `json:"md_content"`
		JSON     json.RawMessage `json:"json_content"`
	} `json:"document"`
	Status         string            `json:"status"`
	ProcessingTime float64           `json:"processing_time"`
	Errors         []json.RawMessage `json:"errors"`
}

func NewDoclingClient(rawBaseURL string, httpClient *http.Client) (*DoclingClient, error) {
	base, err := url.Parse(strings.TrimRight(rawBaseURL, "/"))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, errors.New("parser URL must include scheme and host")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &DoclingClient{BaseURL: base, HTTPClient: httpClient, PollEvery: 250 * time.Millisecond, PollTimeout: 2 * time.Minute}, nil
}

func (c *DoclingClient) ConvertFile(ctx context.Context, filename string) (ParsedDocument, error) {
	if c == nil || c.BaseURL == nil || c.HTTPClient == nil {
		return ParsedDocument{}, errors.New("parser client is not initialized")
	}
	file, err := os.Open(filename)
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("open document: %w", err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("stat document: %w", err)
	}
	if info.Size() > maxParserUploadBytes {
		return ParsedDocument{}, fmt.Errorf("document exceeds %d bytes", maxParserUploadBytes)
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("files", filepath.Base(filename))
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("create multipart file: %w", err)
	}
	written, err := io.Copy(part, io.LimitReader(file, maxParserUploadBytes+1))
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("read document: %w", err)
	}
	if written > maxParserUploadBytes {
		return ParsedDocument{}, fmt.Errorf("document exceeds %d bytes", maxParserUploadBytes)
	}
	_ = writer.WriteField("to_formats", "json")
	_ = writer.WriteField("do_ocr", "true")
	_ = writer.WriteField("do_table_structure", "true")
	_ = writer.WriteField("abort_on_error", "true")
	if err := writer.Close(); err != nil {
		return ParsedDocument{}, fmt.Errorf("close multipart: %w", err)
	}

	endpoint := c.endpoint("/v1/convert/file/async")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return ParsedDocument{}, err
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := c.HTTPClient.Do(req)
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("submit parser task: %w", err)
	}
	taskBody, readErr := readResponse(response)
	if readErr != nil {
		return ParsedDocument{}, readErr
	}
	var task parserTask
	if err := json.Unmarshal(taskBody, &task); err != nil {
		return ParsedDocument{}, fmt.Errorf("decode parser task: %w", err)
	}
	if !taskIDPattern.MatchString(task.TaskID) {
		return ParsedDocument{}, errors.New("parser returned an invalid task ID")
	}
	result, err := c.waitResult(ctx, task.TaskID)
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("task %s: %w", task.TaskID, err)
	}
	return result, nil
}

func (c *DoclingClient) waitResult(ctx context.Context, taskID string) (ParsedDocument, error) {
	interval := c.PollEvery
	if interval <= 0 {
		interval = 250 * time.Millisecond
	}
	waitCtx := ctx
	var cancel context.CancelFunc
	if c.PollTimeout > 0 {
		waitCtx, cancel = context.WithTimeout(ctx, c.PollTimeout)
		defer cancel()
	}
	for {
		status, err := c.poll(waitCtx, taskID)
		if err != nil {
			return ParsedDocument{}, err
		}
		switch status.TaskStatus {
		case "success":
			return c.result(waitCtx, taskID)
		case "failure":
			return ParsedDocument{}, fmt.Errorf("parser task %s failed", taskID)
		case "pending", "started":
		case "":
			return ParsedDocument{}, errors.New("parser returned an empty task status")
		default:
			return ParsedDocument{}, fmt.Errorf("parser returned unknown task status %q", status.TaskStatus)
		}
		timer := time.NewTimer(interval)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return ParsedDocument{}, fmt.Errorf("wait for parser task: %w", waitCtx.Err())
		case <-timer.C:
		}
	}
}

func (c *DoclingClient) poll(ctx context.Context, taskID string) (parserTask, error) {
	endpoint := c.endpoint("/v1/status/poll/" + url.PathEscape(taskID))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return parserTask{}, err
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return parserTask{}, fmt.Errorf("poll parser task: %w", err)
	}
	body, err := readResponse(response)
	if err != nil {
		return parserTask{}, err
	}
	var task parserTask
	if err := json.Unmarshal(body, &task); err != nil {
		return parserTask{}, fmt.Errorf("decode parser status: %w", err)
	}
	if task.TaskID != taskID {
		return parserTask{}, errors.New("parser status task ID does not match request")
	}
	return task, nil
}

func (c *DoclingClient) result(ctx context.Context, taskID string) (ParsedDocument, error) {
	endpoint := c.endpoint("/v1/result/" + url.PathEscape(taskID))
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ParsedDocument{}, err
	}
	response, err := c.HTTPClient.Do(request)
	if err != nil {
		return ParsedDocument{}, fmt.Errorf("fetch parser result: %w", err)
	}
	body, err := readResponse(response)
	if err != nil {
		return ParsedDocument{}, err
	}
	var result parserResult
	if err := json.Unmarshal(body, &result); err != nil {
		return ParsedDocument{}, fmt.Errorf("decode parser result: %w", err)
	}
	if result.Status != "success" && result.Status != "partial_success" {
		return ParsedDocument{}, fmt.Errorf("parser result status %q", result.Status)
	}
	if len(result.Document.JSON) == 0 || result.Document.JSON[0] != '{' {
		return ParsedDocument{}, errors.New("parser result has no json document")
	}
	return ParsedDocument{TaskID: taskID, Status: result.Status, Markdown: result.Document.Markdown, JSON: result.Document.JSON, ProcessingTime: result.ProcessingTime, Errors: result.Errors}, nil
}

func (c *DoclingClient) endpoint(suffix string) string {
	copyURL := *c.BaseURL
	copyURL.Path = path.Join(copyURL.Path, suffix)
	return copyURL.String()
}

func readResponse(response *http.Response) ([]byte, error) {
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, maxParserResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read parser response: %w", err)
	}
	if int64(len(body)) > maxParserResponseBytes {
		return nil, fmt.Errorf("parser response exceeds %d bytes", maxParserResponseBytes)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("parser HTTP %d", response.StatusCode)
	}
	return body, nil
}

// A review file is deliberately not a Docling document.
func SaveParseResult(directory, source string, result ParsedDocument) (string, error) {
	if !taskIDPattern.MatchString(result.TaskID) || (result.Status != "success" && result.Status != "partial_success") {
		return "", errors.New("invalid parser task or result status")
	}
	data := bytes.TrimSpace(result.JSON)
	if !json.Valid(data) || data[0] != '{' {
		return "", errors.New("parser result has no json document")
	}
	name := filepath.Base(source) + ".docling.json"
	review := result.Status != "success" || len(result.Errors) > 0
	if review {
		name = filepath.Base(source) + "." + result.TaskID + ".review.json"
		report := map[string]any{
			"task_id": result.TaskID, "status": result.Status,
			"errors": result.Errors, "json_content": result.JSON,
		}
		var err error
		data, err = json.MarshalIndent(report, "", "  ")
		if err != nil {
			return "", err
		}
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		return "", err
	}
	file, err := os.CreateTemp(directory, ".parse-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return "", err
	}
	target := filepath.Join(directory, name)
	if err := os.Rename(file.Name(), target); err != nil {
		return "", err
	}
	if review {
		return target, fmt.Errorf("task %s: status=%s errors=%d; review %s", result.TaskID, result.Status, len(result.Errors), target)
	}
	return target, nil
}
