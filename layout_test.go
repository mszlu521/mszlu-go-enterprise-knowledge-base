package main

import (
	"strings"
	"testing"
)

const layoutFixture = `{"pages":{"2":{"size":{"height":100}}},"texts":[{"self_ref":"#/texts/0","label":"text","text":"值班先确认告警","prov":[{"page_no":2,"bbox":{"l":10,"t":90,"r":80,"b":70,"coord_origin":"BOTTOMLEFT"}}]}],"tables":[{"self_ref":"#/tables/0","prov":[{"page_no":2,"bbox":{"l":10,"t":20,"r":80,"b":60,"coord_origin":"TOPLEFT"}}],"data":{"table_cells":[{"bbox":{"l":11,"t":20,"r":30,"b":30,"coord_origin":"TOPLEFT"},"text":"步骤","start_row_offset_idx":0,"start_col_offset_idx":0,"column_header":true}]}}],"pictures":[]}`

func TestExtractLayoutKeepsTextTableCellPageAndCoordinates(t *testing.T) {
	items, err := ExtractLayout([]byte(layoutFixture))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("items=%d, want 3", len(items))
	}
	if items[0].PageNo != 2 || items[0].Kind != "text" || items[0].Label != "text" || items[0].Text != "值班先确认告警" {
		t.Fatalf("unexpected first item: %+v", items[0])
	}
	var cell LayoutItem
	for _, item := range items {
		if item.Kind == "table_cell" {
			cell = item
		}
	}
	if cell.Row != 0 || cell.Column != 0 || !cell.Header || cell.Box.CoordOrigin != "TOPLEFT" {
		t.Fatalf("cell lost structure: %+v", cell)
	}
}

func TestExtractLayoutPreservesRawLabel(t *testing.T) {
	raw := strings.Replace(layoutFixture, `"label":"text"`, `"label":"checkbox_unselected"`, 1)
	items, err := ExtractLayout([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if items[0].Kind != "text" || items[0].Label != "checkbox_unselected" {
		t.Fatalf("kind or raw label lost: %+v", items[0])
	}
}

func TestExtractLayoutRejectsMissingOrInvalidProvenance(t *testing.T) {
	for _, raw := range []string{`{"texts":[{"self_ref":"#/texts/0","label":"text","text":"x","prov":[]}]}`, `{"pages":{"1":{"size":{"height":100}}},"texts":[{"self_ref":"#/texts/0","label":"text","text":"x","prov":[{"page_no":1,"bbox":{"l":1,"t":1,"r":0,"b":2,"coord_origin":"TOPLEFT"}}]}]}`, `{"pages":{"1":{"size":{"height":100}}},"texts":[{"self_ref":"#/texts/0","label":"text","text":"x","prov":[{"page_no":1,"bbox":{"l":1,"t":3,"r":2,"b":1,"coord_origin":"TOPLEFT"}}]}]}`} {
		_, err := ExtractLayout([]byte(raw))
		if err == nil || (!strings.Contains(err.Error(), "provenance") && !strings.Contains(err.Error(), "bbox")) {
			t.Fatalf("error=%v", err)
		}
	}
}

func TestValidateBoxHonorsCoordinateOrigin(t *testing.T) {
	valid := []Box{
		{Left: 10, Top: 20, Right: 80, Bottom: 60, CoordOrigin: "TOPLEFT"},
		{Left: 10, Top: 90, Right: 80, Bottom: 70, CoordOrigin: "BOTTOMLEFT"},
	}
	for _, box := range valid {
		if err := validateBox(box); err != nil {
			t.Fatalf("valid %s box rejected: %v", box.CoordOrigin, err)
		}
	}
	invalid := []Box{
		{Left: 10, Top: 60, Right: 80, Bottom: 20, CoordOrigin: "TOPLEFT"},
		{Left: 10, Top: 20, Right: 80, Bottom: 60, CoordOrigin: "BOTTOMLEFT"},
	}
	for _, box := range invalid {
		if err := validateBox(box); err == nil {
			t.Fatalf("inverted %s box accepted", box.CoordOrigin)
		}
	}
}

func TestExtractLayoutChecksLocationAndReadingOrder(t *testing.T) {
	for _, tc := range []struct{ from, to, want string }{
		{`#/texts/0`, `#/tables/0`, "self_ref"},
		{`#/tables/0`, ``, "self_ref"},
		{`"page_no":2`, `"page_no":0`, "positive page number"},
		{`"height":100`, `"height":0`, "positive page height"},
	} {
		raw := strings.Replace(layoutFixture, tc.from, tc.to, 1)
		if _, err := ExtractLayout([]byte(raw)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("want %s, got %v", tc.want, err)
		}
	}
	// With a taller page, the same bottom-relative text moves below the table.
	taller := strings.Replace(layoutFixture, `"height":100`, `"height":200`, 1)
	items, err := ExtractLayout([]byte(taller))
	if err != nil || len(items) != 3 || items[0].Kind != "table" || items[2].Kind != "text" || items[2].Box.Top != 90 {
		t.Fatalf("order or original coordinates lost: %+v, %v", items, err)
	}
	topLeft := strings.Replace(layoutFixture, `"t":90,"r":80,"b":70,"coord_origin":"BOTTOMLEFT"`, `"t":5,"r":80,"b":15,"coord_origin":"TOPLEFT"`, 1)
	items, err = ExtractLayout([]byte(topLeft))
	if err != nil || len(items) != 3 || items[0].Kind != "text" {
		t.Fatalf("TOPLEFT: %+v, %v", items, err)
	}
}

func TestExtractLayoutRejectsEmptyDocumentAndReviewReport(t *testing.T) {
	for _, raw := range []string{"null", "{}", `{"texts":[],"tables":[],"pictures":[]}`, `{"status":"partial_success","json_content":` + layoutFixture + "}"} {
		if _, err := ExtractLayout([]byte(raw)); err == nil || !strings.Contains(err.Error(), "no layout elements") {
			t.Fatalf("expected a document with layout elements, got %v", err)
		}
	}
}

func TestLayoutTableAcrossPages(t *testing.T) {
	// Two page-local tables. The first row on each page has the same coordinates.
	const raw = `{"pages":{"1":{"size":{"height":100}},"2":{"size":{"height":100}}},"tables":[
		{"self_ref":"#/tables/0","prov":[{"page_no":1,"bbox":{"l":10,"t":20,"r":80,"b":60,"coord_origin":"TOPLEFT"}}],
		 "data":{"table_cells":[{"text":"Orders","start_row_offset_idx":1,"start_col_offset_idx":0,"bbox":{"l":11,"t":30,"r":60,"b":40,"coord_origin":"TOPLEFT"}}]}},
		{"self_ref":"#/tables/1","prov":[{"page_no":2,"bbox":{"l":10,"t":20,"r":80,"b":60,"coord_origin":"TOPLEFT"}}],
		 "data":{"table_cells":[{"text":"Inventory","start_row_offset_idx":1,"start_col_offset_idx":0,"bbox":{"l":11,"t":30,"r":60,"b":40,"coord_origin":"TOPLEFT"}}]}}
	]}`
	items, err := ExtractLayout([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 4 {
		t.Fatalf("want two tables and two cells, got %d records", len(items))
	}
	first, second := items[1], items[3]
	if first.Text != "Orders" || first.PageNo != 1 || first.SourceRef != "#/tables/0" ||
		second.Text != "Inventory" || second.PageNo != 2 || second.SourceRef != "#/tables/1" ||
		first.Row != second.Row || first.Column != second.Column || first.Box != second.Box {
		t.Fatalf("wrong source: %+v / %+v", first, second)
	}
	for _, cell := range []LayoutItem{first, second} {
		t.Logf("%s p%d %s row=%d col=%d", cell.Text, cell.PageNo, cell.SourceRef, cell.Row, cell.Column)
	}
}

func TestLayoutTableAmbiguousPage(t *testing.T) {
	const raw = `{"pages":{"1":{"size":{"height":100}},"2":{"size":{"height":100}}},"tables":[{"self_ref":"#/tables/0","prov":[
		{"page_no":1,"bbox":{"l":10,"t":20,"r":80,"b":60,"coord_origin":"TOPLEFT"}},
		{"page_no":2,"bbox":{"l":10,"t":20,"r":80,"b":60,"coord_origin":"TOPLEFT"}}
	],"data":{"table_cells":[{"text":"Inventory","start_row_offset_idx":1,"start_col_offset_idx":0,
		"bbox":{"l":11,"t":30,"r":60,"b":40,"coord_origin":"TOPLEFT"}}]}}]}`
	items, err := ExtractLayout([]byte(raw))
	if len(items) != 0 || err == nil || !strings.Contains(err.Error(), "#/tables/0: expected one source region") {
		t.Fatalf("ambiguous page: items=%v err=%v", items, err)
	}
	t.Log(err)
}

func TestExtractLayoutRejectsPageMissingFromPageMap(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"page key changed", strings.Replace(layoutFixture, `"2":{`, `"3":{`, 1)},
		{"empty page map", strings.Replace(layoutFixture, `"pages":{"2":{"size":{"height":100}}},`, `"pages":{},`, 1)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExtractLayout([]byte(tc.raw))
			t.Logf("rejected: %v", err)
			if err == nil || !strings.Contains(err.Error(), `missing from Docling pages`) {
				t.Fatalf(`missing page accepted: %v`, err)
			}
		})
	}
}

func TestExtractLayoutRequiresPageHeightForBottomLeftOrder(t *testing.T) {
	bad := strings.Replace(layoutFixture, `"height":100`, `"height":0`, 1)
	_, err := ExtractLayout([]byte(bad))
	t.Logf("BOTTOMLEFT with zero page height: %v", err)
	if err == nil || !strings.Contains(err.Error(), `positive page height`) {
		t.Fatalf(`missing page height accepted: %v`, err)
	}
}

func TestExtractLayoutTopLeftDoesNotNeedPageHeight(t *testing.T) {
	topLeft := strings.Replace(layoutFixture, `"height":100`, `"height":0`, 1)
	topLeft = strings.Replace(topLeft, `"t":90,"r":80,"b":70,"coord_origin":"BOTTOMLEFT"`, `"t":10,"r":80,"b":30,"coord_origin":"TOPLEFT"`, 1)
	items, err := ExtractLayout([]byte(topLeft))
	if err != nil {
		t.Fatalf("TOPLEFT order should work without page height: %v", err)
	}
	if len(items) != 3 || items[0].SourceRef != "#/texts/0" {
		t.Fatalf("unexpected top-to-bottom order: %+v", items)
	}
}
