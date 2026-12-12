package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	command := flag.String("command", "check-corpus", "check-corpus, ingest, parse, layout, chunks, search, embed-index, vector-search, hybrid-search or rerank-eval")
	path := flag.String("data", "data/corpus.json", "path to the labeled corpus")
	tenant := flag.String("tenant", "", "document tenant")
	documentID := flag.String("document-id", "", "document ID")
	version := flag.Int("version", 0, "document version")
	source := flag.String("source", "", "input file for ingest, parse, layout or chunks")
	objects := flag.String("objects", "objects", "local object store directory")
	catalogPath := flag.String("catalog", "catalog.json", "catalog JSON path")
	parserURL := flag.String("parser-url", os.Getenv("DOCLING_URL"), "Docling Serve base URL for parse")
	derived := flag.String("derived", "derived", "directory for parser JSON output")
	databaseURL := flag.String("database-url", os.Getenv("DATABASE_URL"), "PostgreSQL URL for search")
	query := flag.String("query", "", "full-text query")
	principal := flag.String("principal", "", "comma-separated authorized groups")
	embeddingURL := flag.String("embedding-url", envOr("EMBEDDING_URL", "http://127.0.0.1:11434/api/embed"), "loopback Ollama embedding endpoint")
	embeddingModel := flag.String("embedding-model", envOr("EMBEDDING_MODEL", defaultOllamaModel), "Ollama model ID; keep it stable for an index")
	rerankerURL := flag.String("reranker-url", envOr("RERANKER_URL", "http://127.0.0.1:15002/rerank"), "Text Embeddings Inference rerank endpoint")
	maxRunes := flag.Int("max-runes", 300, "maximum runes per chunk")
	overlap := flag.Int("overlap", 0, "overlap in runes")
	flag.Parse()
	if *command == "rerank-eval" {
		corpus, err := LoadCorpus(*path)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		candidates := make([]RankedCandidate, 0)
		for _, document := range corpus.Documents {
			if document.Tenant == "beichen" && contains(document.Audience, "engineering") {
				candidates = append(candidates, RankedCandidate{ChunkID: document.ID, Tenant: document.Tenant, Source: document.Source, Text: document.Text, Rank: len(candidates) + 1, Allowed: true})
			}
		}
		if len(candidates) < 2 {
			fmt.Fprintln(os.Stderr, "rerank evaluation needs at least two engineering-visible documents")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		reranker := HTTPReranker{URL: *rerankerURL, Client: &http.Client{Timeout: 10 * time.Second}}
		principal := SearchPrincipal{Tenant: "beichen", Groups: []string{"engineering"}}
		beforeCorrect, afterCorrect, evaluated := 0, 0, 0
		for _, question := range corpus.Questions {
			if question.Tenant != principal.Tenant || question.Answer == "" || len(question.Evidence) == 0 {
				continue
			}
			expected := question.Evidence[0].DocumentID
			before := candidates[0].ChunkID
			if before == expected {
				beforeCorrect++
			}
			got, err := RerankAuthorized(ctx, principal, question.Question, candidates, reranker, len(candidates))
			if err != nil {
				fmt.Fprintf(os.Stderr, "%s: %v\n", question.ID, err)
				os.Exit(1)
			}
			if len(got) == 0 {
				fmt.Fprintf(os.Stderr, "%s: reranker returned no authorized candidates\n", question.ID)
				os.Exit(1)
			}
			evaluated++
			correct := got[0].ChunkID == expected
			if correct {
				afterCorrect++
			}
			fmt.Printf("%s before_top1=%s\n", question.ID, before)
			for i, candidate := range got {
				fmt.Printf("  rank=%d id=%s score=%.4f expected=%t\n", i+1, candidate.ChunkID, candidate.Score, candidate.ChunkID == expected)
			}
		}
		if evaluated == 0 {
			fmt.Fprintln(os.Stderr, "corpus has no answerable evaluation questions")
			os.Exit(1)
		}
		fmt.Printf("top1_accuracy before=%d/%d after=%d/%d\n", beforeCorrect, evaluated, afterCorrect, evaluated)
		return
	}
	if *command == "layout" {
		items, err := ReadLayout(*source)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for _, item := range items {
			fmt.Printf("p%d %s %s", item.PageNo, item.SourceRef, item.Kind)
			if item.Label != "" {
				fmt.Printf(" label=%s", item.Label)
			}
			if item.Kind == "table_cell" {
				fmt.Printf(" row=%d col=%d header=%t", item.Row, item.Column, item.Header)
			}
			fmt.Printf(" %q\n", item.Text)
		}
		return
	}
	if *command == "chunks" {
		items, err := ReadLayout(*source)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		policy := ChunkPolicy{MaxRunes: *maxRunes, OverlapRunes: *overlap}
		chunks, err := ChunkLayout(items, *tenant, *documentID, *version, policy)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if len(chunks) == 0 {
			fmt.Fprintln(os.Stderr, "no text to split; check OCR and source pages")
			os.Exit(1)
		}
		for _, chunk := range chunks {
			fmt.Printf("%s p%d %s", chunk.ID, chunk.PageNo, chunk.SourceRef)
			if chunk.Kind == "table_cell" {
				fmt.Printf(" row=%d col=%d", chunk.Row, chunk.Column)
			}
			fmt.Printf(" [%d,%d) %q\n", chunk.RuneStart, chunk.RuneEnd, chunk.Text)
		}
		return
	}
	if *command == "ingest" {
		store := FileObjectStore{Root: *objects}
		catalog := &CatalogFile{Path: *catalogPath}
		record, err := IngestDocument(store, catalog, IngestRequest{Tenant: *tenant, DocumentID: *documentID, Version: *version, SourcePath: *source})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("stored %s v%d: %s (%d bytes)\n", record.ID, record.Version, record.ObjectKey, record.Bytes)
		return
	}
	if *command == "search" {
		if *databaseURL == "" || *tenant == "" || *query == "" || *principal == "" {
			fmt.Fprintln(os.Stderr, "search requires DATABASE_URL, -tenant, -principal and -query")
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		pool, err := pgxpool.New(ctx, *databaseURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		defer pool.Close()
		hits, err := SearchAuthorized(ctx, pool, SearchPrincipal{Tenant: *tenant, Groups: strings.Split(*principal, ",")}, *query, 10)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for i, hit := range hits {
			fmt.Printf("%s v%d p%d rank=%d score=%.3f id=%s source=%s %s\n", hit.DocumentID, hit.Version, hit.PageNo, i+1, hit.Rank, hit.ChunkID, hit.SourceRef, hit.Body)
		}
		fmt.Printf("hits=%d\n", len(hits))
		return
	}
	if *command == "embed-index" {
		if *databaseURL == "" {
			fmt.Fprintln(os.Stderr, "embed-index requires DATABASE_URL")
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		pool, err := pgxpool.New(ctx, *databaseURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		defer pool.Close()
		provider, err := NewOllamaEmbedder(*embeddingURL, *embeddingModel)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		count, err := IndexActiveChunkEmbeddings(ctx, pool, provider, *embeddingModel)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("indexed %d active chunks with model %s\n", count, *embeddingModel)
		return
	}
	if *command == "vector-search" || *command == "hybrid-search" {
		if *databaseURL == "" || *tenant == "" || strings.TrimSpace(*query) == "" || strings.TrimSpace(*principal) == "" {
			fmt.Fprintln(os.Stderr, "vector search requires DATABASE_URL, -tenant, -principal and -query")
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		pool, err := pgxpool.New(ctx, *databaseURL)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		defer pool.Close()
		provider, err := NewOllamaEmbedder(*embeddingURL, *embeddingModel)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		groups := splitGroups(*principal)
		searchPrincipal := SearchPrincipal{Tenant: *tenant, Groups: groups}
		vectorHits, err := SearchVectorAuthorized(ctx, pool, provider, searchPrincipal, *query, *embeddingModel, 10)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if *command == "vector-search" {
			printCandidates(vectorHits)
			return
		}
		fullTextHits, err := SearchAuthorized(ctx, pool, searchPrincipal, *query, 10)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fullText := make([]RankedCandidate, 0, len(fullTextHits))
		for i, hit := range fullTextHits {
			fullText = append(fullText, RankedCandidate{ChunkID: hit.ChunkID, Tenant: hit.Tenant, Source: hit.SourceRef, Text: hit.Body, Rank: i + 1, Score: float64(hit.Rank), Allowed: true})
		}
		fused, err := FuseAuthorized(searchPrincipal, map[string][]RankedCandidate{"fulltext": fullText, "vector": vectorHits}, 60, 10)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		for i, candidate := range fused {
			fmt.Printf("rank=%d rrf=%.5f fulltext=%d vector=%d id=%s source=%s\n", i+1, candidate.Score, candidate.Ranks["fulltext"], candidate.Ranks["vector"], candidate.ChunkID, candidate.Source)
		}
		fmt.Printf("hits=%d\n", len(fused))
		return
	}
	if *command == "parse" {
		if *parserURL == "" || *source == "" {
			fmt.Fprintln(os.Stderr, "parse requires -parser-url (or DOCLING_URL) and -source")
			os.Exit(2)
		}
		client, err := NewDoclingClient(*parserURL, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		result, err := client.ConvertFile(ctx, *source)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		target, err := SaveParseResult(*derived, *source, result)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("parsed task=%s status=%s processing_seconds=%.3f file=%s\n", result.TaskID, result.Status, result.ProcessingTime, target)
		return
	}

	corpus, err := LoadCorpus(*path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	withEvidence, abstentions := 0, 0
	for _, question := range corpus.Questions {
		if question.Answer == "" {
			abstentions++
			fmt.Printf("%s: abstain (%s)\n", question.ID, question.AbstainReason)
			continue
		}
		withEvidence++
		fmt.Printf("%s: %d evidence reference(s)\n", question.ID, len(question.Evidence))
	}
	fmt.Printf("checked %d documents, %d questions; %d answerable, %d abstain\n",
		len(corpus.Documents), len(corpus.Questions), withEvidence, abstentions)
}

func envOr(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func splitGroups(value string) []string {
	parts := strings.Split(value, ",")
	groups := make([]string, 0, len(parts))
	for _, part := range parts {
		if group := strings.TrimSpace(part); group != "" {
			groups = append(groups, group)
		}
	}
	return groups
}

func printCandidates(candidates []RankedCandidate) {
	for _, candidate := range candidates {
		fmt.Printf("rank=%d cosine=%.4f id=%s source=%s %s\n", candidate.Rank, candidate.Score, candidate.ChunkID, candidate.Source, candidate.Text)
	}
	fmt.Printf("hits=%d\n", len(candidates))
}
