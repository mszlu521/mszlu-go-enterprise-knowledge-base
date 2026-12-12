package main

import (
	"strings"
	"testing"
)

func TestChunkLayoutKeepsSourceAndOverlap(t *testing.T) {
	items := []LayoutItem{{Kind: "text", Text: "一二三四五六七八九十", PageNo: 3, SourceRef: "#/texts/1"}}
	chunks, err := ChunkLayout(items, "beichen", "runbook", 2, ChunkPolicy{MaxRunes: 5, OverlapRunes: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 3 {
		t.Fatalf("chunks=%d, want 3", len(chunks))
	}
	if chunks[0].Text != "一二三四五" || chunks[1].Text != "四五六七八" || chunks[2].Text != "七八九十" {
		t.Fatalf("unexpected overlap: %+v", chunks)
	}
	for i, chunk := range chunks {
		if chunk.Ordinal != i || chunk.SourceRef != "#/texts/1" || chunk.PageNo != 3 || chunk.ID == "" {
			t.Fatalf("lost provenance: %+v", chunk)
		}
	}
}

func TestChunkLayoutDoesNotJoinSources(t *testing.T) {
	items := []LayoutItem{{Kind: "text", Text: "甲乙", PageNo: 1, SourceRef: "#/texts/0"}, {Kind: "table_cell", Text: "丙丁", PageNo: 2, SourceRef: "#/tables/0"}}
	chunks, err := ChunkLayout(items, "beichen", "runbook", 1, ChunkPolicy{MaxRunes: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 || chunks[0].SourceRef == chunks[1].SourceRef || strings.Contains(chunks[0].Text, "丙") {
		t.Fatalf("sources were joined: %+v", chunks)
	}
}

func TestChunkLayoutRejectsInvalidPolicy(t *testing.T) {
	for _, policy := range []ChunkPolicy{{MaxRunes: 0}, {MaxRunes: 5, OverlapRunes: 5}, {MaxRunes: 5, OverlapRunes: -1}} {
		if _, err := ChunkLayout(nil, "beichen", "runbook", 1, policy); err == nil {
			t.Fatal("invalid policy accepted")
		}
	}
}

func TestChunkLayoutPreservesCellAndOriginalRuneOffsets(t *testing.T) {
	items := []LayoutItem{{Kind: "table_cell", Text: "  步骤一二三  ", PageNo: 2, SourceRef: "#/tables/0", Row: 3, Column: 1, Header: true}}
	chunks, err := ChunkLayout(items, "beichen", "runbook", 1, ChunkPolicy{MaxRunes: 3, OverlapRunes: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(chunks) != 2 {
		t.Fatalf("chunks=%+v, want two", chunks)
	}
	first := chunks[0]
	if first.Text != "步骤一" || first.RuneStart != 2 || first.RuneEnd != 5 || first.Row != 3 || first.Column != 1 || !first.Header {
		t.Fatalf("cell source mapping was lost: %+v", first)
	}
	if chunks[1].Text != "一二三" || chunks[1].RuneStart != 4 || chunks[1].RuneEnd != 7 {
		t.Fatalf("overlap offsets refer to normalized text: %+v", chunks[1])
	}
}

func TestChunkIDDoesNotDependOnOtherSourcesOrdinal(t *testing.T) {
	item := LayoutItem{Kind: "text", Text: "same content", SourceRef: "#/texts/1"}
	one, err := ChunkLayout([]LayoutItem{item}, "beichen", "runbook", 1, ChunkPolicy{MaxRunes: 20})
	if err != nil {
		t.Fatal(err)
	}
	withEarlierSource, err := ChunkLayout([]LayoutItem{{Kind: "text", Text: "other", SourceRef: "#/texts/0"}, item}, "beichen", "runbook", 1, ChunkPolicy{MaxRunes: 20})
	if err != nil {
		t.Fatal(err)
	}
	if one[0].ID != withEarlierSource[1].ID || one[0].Ordinal == withEarlierSource[1].Ordinal {
		t.Fatalf("ID followed display order: single=%+v combined=%+v", one[0], withEarlierSource[1])
	}
}
