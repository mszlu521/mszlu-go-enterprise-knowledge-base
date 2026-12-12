package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
)

type Box struct {
	Left        float64 `json:"l"`
	Top         float64 `json:"t"`
	Right       float64 `json:"r"`
	Bottom      float64 `json:"b"`
	CoordOrigin string  `json:"coord_origin"`
}

type LayoutItem struct {
	Kind      string
	Label     string
	Text      string
	PageNo    int
	Box       Box
	Row       int
	Column    int
	Header    bool
	SourceRef string
}

type doclingProvenance struct {
	PageNo int `json:"page_no"`
	BBox   Box `json:"bbox"`
}

type doclingText struct {
	SelfRef string              `json:"self_ref"`
	Label   string              `json:"label"`
	Text    string              `json:"text"`
	Prov    []doclingProvenance `json:"prov"`
}

type doclingCell struct {
	BBox         Box    `json:"bbox"`
	Text         string `json:"text"`
	StartRow     int    `json:"start_row_offset_idx"`
	StartColumn  int    `json:"start_col_offset_idx"`
	ColumnHeader bool   `json:"column_header"`
}

type doclingTable struct {
	SelfRef string              `json:"self_ref"`
	Prov    []doclingProvenance `json:"prov"`
	Data    struct {
		TableCells []doclingCell `json:"table_cells"`
	} `json:"data"`
}

type doclingPage struct {
	Size struct {
		Height float64 `json:"height"`
	} `json:"size"`
}

type doclingDocument struct {
	Pages    map[int]doclingPage `json:"pages"`
	Texts    []doclingText       `json:"texts"`
	Tables   []doclingTable      `json:"tables"`
	Pictures []struct {
		SelfRef string              `json:"self_ref"`
		Prov    []doclingProvenance `json:"prov"`
	} `json:"pictures"`
}

func ReadLayout(filename string) ([]LayoutItem, error) {
	if filename == "" {
		return nil, fmt.Errorf("supply a Docling JSON file with -source")
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	return ExtractLayout(data)
}

func ExtractLayout(data []byte) ([]LayoutItem, error) {
	var document doclingDocument
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode Docling document: %w", err)
	}
	if len(document.Texts)+len(document.Tables)+len(document.Pictures) == 0 {
		return nil, fmt.Errorf("no layout elements: expected texts, tables or pictures in a Docling document")
	}
	items := make([]LayoutItem, 0, len(document.Texts)+len(document.Tables))
	for index, text := range document.Texts {
		if text.SelfRef != fmt.Sprintf("#/texts/%d", index) {
			return nil, fmt.Errorf("invalid self_ref for texts[%d]", index)
		}
		if len(text.Prov) == 0 {
			return nil, fmt.Errorf("text %s has no provenance", text.SelfRef)
		}
		if len(text.Prov) != 1 || text.Prov[0].PageNo < 1 {
			return nil, fmt.Errorf("%s: expected one source region with a positive page number", text.SelfRef)
		}
		prov := text.Prov[0]
		if _, ok := document.Pages[prov.PageNo]; !ok {
			return nil, fmt.Errorf("text %s references page %d missing from Docling pages", text.SelfRef, prov.PageNo)
		}
		if err := validateBox(prov.BBox); err != nil {
			return nil, fmt.Errorf("text %s: %w", text.SelfRef, err)
		}
		items = append(items, LayoutItem{Kind: "text", Label: text.Label, Text: text.Text, PageNo: prov.PageNo, Box: prov.BBox, SourceRef: text.SelfRef})
	}
	for index, table := range document.Tables {
		if table.SelfRef != fmt.Sprintf("#/tables/%d", index) {
			return nil, fmt.Errorf("invalid self_ref for tables[%d]", index)
		}
		if len(table.Prov) == 0 {
			return nil, fmt.Errorf("table %s has no provenance", table.SelfRef)
		}
		if len(table.Prov) != 1 || table.Prov[0].PageNo < 1 {
			return nil, fmt.Errorf("%s: expected one source region with a positive page number", table.SelfRef)
		}
		prov := table.Prov[0]
		if _, ok := document.Pages[prov.PageNo]; !ok {
			return nil, fmt.Errorf("table %s references page %d missing from Docling pages", table.SelfRef, prov.PageNo)
		}
		if err := validateBox(prov.BBox); err != nil {
			return nil, fmt.Errorf("table %s: %w", table.SelfRef, err)
		}
		items = append(items, LayoutItem{Kind: "table", PageNo: prov.PageNo, Box: prov.BBox, SourceRef: table.SelfRef})
		for _, cell := range table.Data.TableCells {
			if err := validateBox(cell.BBox); err != nil {
				return nil, fmt.Errorf("table %s cell: %w", table.SelfRef, err)
			}
			items = append(items, LayoutItem{Kind: "table_cell", Text: cell.Text, PageNo: prov.PageNo, Box: cell.BBox, Row: cell.StartRow, Column: cell.StartColumn, Header: cell.ColumnHeader, SourceRef: table.SelfRef})
		}
	}
	for index, picture := range document.Pictures {
		if picture.SelfRef != fmt.Sprintf("#/pictures/%d", index) {
			return nil, fmt.Errorf("invalid self_ref for pictures[%d]", index)
		}
		if len(picture.Prov) == 0 {
			return nil, fmt.Errorf("picture %s has no provenance", picture.SelfRef)
		}
		if len(picture.Prov) != 1 || picture.Prov[0].PageNo < 1 {
			return nil, fmt.Errorf("%s: expected one source region with a positive page number", picture.SelfRef)
		}
		prov := picture.Prov[0]
		if _, ok := document.Pages[prov.PageNo]; !ok {
			return nil, fmt.Errorf("picture %s references page %d missing from Docling pages", picture.SelfRef, prov.PageNo)
		}
		if err := validateBox(prov.BBox); err != nil {
			return nil, fmt.Errorf("picture %s: %w", picture.SelfRef, err)
		}
		items = append(items, LayoutItem{Kind: "picture", PageNo: prov.PageNo, Box: prov.BBox, SourceRef: picture.SelfRef})
	}
	// Sorting uses distance from the top, but citations keep the original box.
	origins := make(map[int]map[string]bool)
	for _, item := range items {
		if origins[item.PageNo] == nil {
			origins[item.PageNo] = make(map[string]bool)
		}
		origins[item.PageNo][item.Box.CoordOrigin] = true
	}
	for pageNo, pageOrigins := range origins {
		needsHeight := pageOrigins["BOTTOMLEFT"] || len(pageOrigins) > 1
		if !needsHeight {
			continue
		}
		height := document.Pages[pageNo].Size.Height
		if math.IsNaN(height) || math.IsInf(height, 0) || height <= 0 {
			if len(pageOrigins) > 1 {
				return nil, fmt.Errorf("page %d: mixed origins require positive page height", pageNo)
			}
			return nil, fmt.Errorf("page %d: BOTTOMLEFT origin requires positive page height", pageNo)
		}
	}
	top := func(item LayoutItem) float64 {
		if item.Box.CoordOrigin == "TOPLEFT" {
			return item.Box.Top
		}
		return document.Pages[item.PageNo].Size.Height - item.Box.Top
	}
	sort.SliceStable(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.PageNo != b.PageNo {
			return a.PageNo < b.PageNo
		}
		if top(a) != top(b) {
			return top(a) < top(b)
		}
		return a.Box.Left < b.Box.Left
	})
	return items, nil
}

func validateBox(box Box) error {
	for _, value := range []float64{box.Left, box.Top, box.Right, box.Bottom} {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return fmt.Errorf("bbox has non-finite coordinate")
		}
	}
	if box.Right < box.Left {
		return fmt.Errorf("bbox has inverted coordinates")
	}
	switch box.CoordOrigin {
	case "TOPLEFT":
		if box.Top > box.Bottom {
			return fmt.Errorf("bbox has inverted vertical coordinates for TOPLEFT origin")
		}
	case "BOTTOMLEFT":
		if box.Top < box.Bottom {
			return fmt.Errorf("bbox has inverted vertical coordinates for BOTTOMLEFT origin")
		}
	default:
		return fmt.Errorf("unknown coordinate origin %q", box.CoordOrigin)
	}
	return nil
}
