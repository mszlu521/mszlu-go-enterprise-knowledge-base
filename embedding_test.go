package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewOllamaEmbedderRequiresLoopbackAPIEndpoint(t *testing.T) {
	for _, endpoint := range []string{
		"https://127.0.0.1:11434/api/embed",
		"http://example.com:11434/api/embed",
		"http://127.0.0.1:11434/api/generate",
		"http://127.0.0.1:11434/api/embed?debug=1",
	} {
		if _, err := NewOllamaEmbedder(endpoint, defaultOllamaModel); err == nil {
			t.Errorf("endpoint %q accepted", endpoint)
		}
	}
	if _, err := NewOllamaEmbedder("http://127.0.0.1:11434/api/embed", defaultOllamaModel); err != nil {
		t.Fatalf("loopback Ollama endpoint rejected: %v", err)
	}
}

func TestOllamaEmbedderValidatesRequestAndResponse(t *testing.T) {
	vector := make([]float64, embeddingDimensions)
	vector[0] = 1
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/embed" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var request ollamaEmbedRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Fatal(err)
		}
		if request.Model != defaultOllamaModel || len(request.Input) != 2 || request.Input[0] != "数据库连接池" {
			t.Fatalf("unexpected request payload: %+v", request)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model": defaultOllamaModel, "embeddings": [][]float64{vector, vector},
			"total_duration": 123, "load_duration": 12, "prompt_eval_count": 6,
		})
	}))
	defer server.Close()
	client, err := NewOllamaEmbedder(server.URL+"/api/embed", defaultOllamaModel)
	if err != nil {
		t.Fatal(err)
	}
	vectors, err := client.Embed(context.Background(), []string{"数据库连接池", "database pool"})
	if err != nil || len(vectors) != 2 || len(vectors[0]) != embeddingDimensions {
		t.Fatalf("vectors=%d err=%v", len(vectors), err)
	}
	if _, err := client.Embed(context.Background(), []string{"  "}); err == nil {
		t.Fatal("blank embedding input accepted")
	}
}

func TestOllamaEmbedderRejectsWrongModelDimensionAndNonFiniteValues(t *testing.T) {
	for _, tc := range []struct {
		name   string
		model  string
		vector []float64
	}{
		{name: "wrong model", model: "other-model", vector: []float64{1}},
		{name: "wrong dimension", model: defaultOllamaModel, vector: []float64{1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(ollamaEmbedResponse{Model: tc.model, Embeddings: [][]float64{tc.vector}})
			}))
			defer server.Close()
			client, err := NewOllamaEmbedder(server.URL+"/api/embed", defaultOllamaModel)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := client.Embed(context.Background(), []string{"text"}); err == nil {
				t.Fatal("invalid response accepted")
			}
		})
	}
	bad := make([]float64, embeddingDimensions)
	bad[0] = math.NaN()
	if err := validateEmbeddingVector(bad); err == nil {
		t.Fatal("NaN vector accepted")
	}
}

func TestVectorLiteralIsBoundedAndRejectsInvalidValues(t *testing.T) {
	vector := make([]float64, embeddingDimensions)
	vector[0] = 1
	literal, err := vectorLiteral(vector)
	if err != nil || !strings.HasPrefix(literal, "[1,0,") || !strings.HasSuffix(literal, "]") {
		t.Fatalf("literal=%q err=%v", literal[:min(len(literal), 24)], err)
	}
	if _, err := vectorLiteral(vector[:3]); err == nil {
		t.Fatal("wrong dimension accepted")
	}
}
