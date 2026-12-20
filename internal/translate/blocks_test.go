package translate

import (
	"reflect"
	"strings"
	"testing"
)

func TestTextLines_IDsFollowReadingOrderAndCarryHints(t *testing.T) {
	// Two balloons side by side, given out of order: ids follow (y, x)
	// and each line's hint is the Group bubble it fell in.
	pages := []PageLines{
		{Page: "001.jpg", Lines: append(stack(400, []float64{100, 122}, []string{"C", "D"}),
			stack(100, []float64{100, 122}, []string{"A", "B"})...)},
		{Page: "002.png", Lines: []Line{{X: 10.4, Y: 20.6, W: 30, H: 12, Text: "E"}}},
	}
	got := textLines(pages)
	want := []TextLine{
		{ID: "001-L01", Page: "001.jpg", Box: [4]float64{100, 100, 80, 20}, Text: "A", Hint: "001-01"},
		{ID: "001-L02", Page: "001.jpg", Box: [4]float64{400, 100, 80, 20}, Text: "C", Hint: "001-02"},
		{ID: "001-L03", Page: "001.jpg", Box: [4]float64{100, 122, 80, 20}, Text: "B", Hint: "001-01"},
		{ID: "001-L04", Page: "001.jpg", Box: [4]float64{400, 122, 80, 20}, Text: "D", Hint: "001-02"},
		{ID: "002-L01", Page: "002.png", Box: [4]float64{10.4, 20.6, 30, 12}, Text: "E", Hint: "002-01"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("textLines() =\n%+v\nwant\n%+v", got, want)
	}
}

// blockLines is two pages of lines: a title over a caption on 001 and
// one line on 002.
func blockLines() []TextLine {
	return []TextLine{
		{ID: "001-L01", Page: "001.jpg", Box: [4]float64{100, 50, 200, 40}, Text: "TITLE"},
		{ID: "001-L02", Page: "001.jpg", Box: [4]float64{100, 120, 80, 20}, Text: "SAM-"},
		{ID: "001-L03", Page: "001.jpg", Box: [4]float64{110, 142, 60, 30}, Text: "PLE TEXT"},
		{ID: "002-L01", Page: "002.png", Box: [4]float64{10, 10, 50, 10}, Text: "COVER"},
	}
}

func TestBuildBubbles_NumbersBlocksPerPageInReadingOrder(t *testing.T) {
	// Blocks come back in any order and list their lines in any order.
	blocks := []Block{
		{Lines: []string{"002-L01"}, Skip: true},
		{Lines: []string{"001-L03", "001-L02"}, VI: " MẪU "},
		{Lines: []string{"001-L01"}, VI: "TỰA"},
	}
	bubbles, texts, err := buildBubbles(blockLines(), blocks)
	if err != nil {
		t.Fatal(err)
	}
	wantBubbles := []Bubble{
		{ID: "001-01", Page: "001.jpg", Box: [4]float64{100, 50, 200, 40}, LineHeight: 40, EN: "TITLE", Lines: []string{"001-L01"}},
		{ID: "001-02", Page: "001.jpg", Box: [4]float64{100, 120, 80, 52}, LineHeight: 25, EN: "SAMPLE TEXT", Lines: []string{"001-L02", "001-L03"}},
		{ID: "002-01", Page: "002.png", Box: [4]float64{10, 10, 50, 10}, LineHeight: 10, EN: "COVER", Lines: []string{"002-L01"}},
	}
	if !reflect.DeepEqual(bubbles, wantBubbles) {
		t.Errorf("bubbles =\n%+v\nwant\n%+v", bubbles, wantBubbles)
	}
	wantTexts := []Text{
		{ID: "001-01", VI: "TỰA"},
		{ID: "001-02", VI: "MẪU"},
		{ID: "002-01", Skip: true},
	}
	if !reflect.DeepEqual(texts, wantTexts) {
		t.Errorf("texts = %+v, want %+v", texts, wantTexts)
	}
}

func TestBuildBubbles_RejectsBadBlocks(t *testing.T) {
	ok := func() []Block {
		return []Block{
			{Lines: []string{"001-L01"}, VI: "A"},
			{Lines: []string{"001-L02", "001-L03"}, VI: "B"},
			{Lines: []string{"002-L01"}, Skip: true},
		}
	}
	tests := []struct {
		name   string
		change func([]Block) []Block
		want   []string
	}{
		{"missing line", func(b []Block) []Block { b[1].Lines = []string{"001-L02"}; return b },
			[]string{"missing line ids 001-L03"}},
		{"unknown line", func(b []Block) []Block { b[0].Lines = append(b[0].Lines, "009-L09"); return b },
			[]string{"unknown line ids 009-L09"}},
		{"repeated across blocks", func(b []Block) []Block { b[0].Lines = append(b[0].Lines, "001-L02"); return b },
			[]string{"repeated line ids 001-L02"}},
		{"repeated in one block", func(b []Block) []Block { b[0].Lines = append(b[0].Lines, "001-L01"); return b },
			[]string{"repeated line ids 001-L01"}},
		{"cross-page block", func(b []Block) []Block {
			return []Block{{Lines: []string{"001-L01", "002-L01"}, VI: "A"}, b[1]}
		}, []string{"blocks across pages starting at 001-L01"}},
		{"empty text", func(b []Block) []Block { b[1].VI = "  "; return b },
			[]string{"empty text for blocks starting at 001-L02"}},
		{"block with no lines", func(b []Block) []Block { return append(b, Block{VI: "X"}) },
			[]string{"blocks with no lines at positions 4"}},
		{"several faults at once", func(b []Block) []Block { b[0].VI = ""; b[2].Lines = nil; return b },
			[]string{"missing line ids 002-L01", "empty text for blocks starting at 001-L01"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := buildBubbles(blockLines(), tt.change(ok()))
			if err == nil {
				t.Fatal("want an error")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q lacks %q", err, w)
				}
			}
		})
	}
	if _, _, err := buildBubbles(blockLines(), ok()); err != nil {
		t.Errorf("valid blocks: %v", err)
	}
}
