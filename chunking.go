package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"unicode"
)

type ChunkPolicy struct {
	MaxRunes     int
	OverlapRunes int
}

type SourceChunk struct {
	ID         string
	Tenant     string
	DocumentID string
	Version    int
	Ordinal    int
	Text       string
	Kind       string
	SourceRef  string
	Row        int
	Column     int
	Header     bool
	PageNo     int
	Box        Box
	RuneStart  int
	RuneEnd    int
}

func ChunkLayout(items []LayoutItem, tenant, documentID string, version int, policy ChunkPolicy) ([]SourceChunk, error) {
	if tenant == "" || documentID == "" || version < 1 {
		return nil, errors.New("tenant, document ID and positive version are required")
	}
	if policy.MaxRunes < 1 || policy.OverlapRunes < 0 || policy.OverlapRunes >= policy.MaxRunes {
		return nil, errors.New("overlap must be non-negative and smaller than max runes")
	}
	chunks := make([]SourceChunk, 0)
	for _, item := range items {
		runes := []rune(item.Text)
		contentStart, contentEnd := 0, len(runes)
		for contentStart < contentEnd && unicode.IsSpace(runes[contentStart]) {
			contentStart++
		}
		for contentEnd > contentStart && unicode.IsSpace(runes[contentEnd-1]) {
			contentEnd--
		}
		if contentStart == contentEnd {
			continue
		}
		step := policy.MaxRunes - policy.OverlapRunes
		for start := contentStart; start < contentEnd; start += step {
			end := start + policy.MaxRunes
			if end > contentEnd {
				end = contentEnd
			}
			part := string(runes[start:end])
			ordinal := len(chunks)
			chunk := SourceChunk{Tenant: tenant, DocumentID: documentID, Version: version, Ordinal: ordinal, Text: part, Kind: item.Kind, SourceRef: item.SourceRef, Row: item.Row, Column: item.Column, Header: item.Header, PageNo: item.PageNo, Box: item.Box, RuneStart: start, RuneEnd: end}
			chunk.ID = chunkID(chunk)
			chunks = append(chunks, chunk)
			if end == contentEnd {
				break
			}
		}
	}
	return chunks, nil
}

func chunkID(chunk SourceChunk) string {
	value := fmt.Sprintf("%s|%s|%d|%s|%s|%d|%d|%t|%d|%d", chunk.Tenant, chunk.DocumentID, chunk.Version, chunk.Kind, chunk.SourceRef, chunk.Row, chunk.Column, chunk.Header, chunk.RuneStart, chunk.RuneEnd)
	digest := sha256.Sum256([]byte(value))
	return "chunk_" + hex.EncodeToString(digest[:])[:24]
}
