package translate

import (
	"reflect"
	"testing"
)

func stack(x float64, ys []float64, texts []string) []Line {
	lines := make([]Line, len(ys))
	for i, y := range ys {
		lines[i] = Line{X: x, Y: y, W: 80, H: 20, Text: texts[i]}
	}
	return lines
}

func TestGroup_StackedLinesFormOneBubble(t *testing.T) {
	got := Group([]PageLines{{
		Page:  "001.jpg",
		Lines: stack(100, []float64{100, 122, 144}, []string{"A", "B", "C"}),
	}})
	want := []Bubble{{
		ID:         "001-01",
		Page:       "001.jpg",
		Box:        [4]float64{100, 100, 80, 64},
		LineHeight: 20,
		EN:         "A B C",
		Lines:      []string{"001-L01", "001-L02", "001-L03"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Group() = %+v, want %+v", got, want)
	}
}

func TestGroup_SideBySideBubblesStaySeparate(t *testing.T) {
	ys := []float64{100, 122, 144}
	// The right-hand stack comes first so the result cannot depend on
	// input order.
	lines := append(stack(400, ys, []string{"D", "E", "F"}),
		stack(100, ys, []string{"A", "B", "C"})...)
	got := Group([]PageLines{{Page: "002.png", Lines: lines}})

	if len(got) != 2 {
		t.Fatalf("got %d bubbles, want 2: %+v", len(got), got)
	}
	for i, want := range []struct{ id, en string }{
		{"002-01", "A B C"},
		{"002-02", "D E F"},
	} {
		if got[i].ID != want.id || got[i].EN != want.en {
			t.Errorf("bubble %d = %q %q, want %q %q", i, got[i].ID, got[i].EN, want.id, want.en)
		}
	}
}

func TestGroup_LargeGapSplits(t *testing.T) {
	// The second line starts one and a half line heights below the
	// first: separate balloons, each with its own border and margin.
	lines := []Line{
		{X: 100, Y: 100, W: 80, H: 20, Text: "TOP"},
		{X: 100, Y: 150, W: 80, H: 20, Text: "BOTTOM"},
	}
	got := Group([]PageLines{{Page: "003.webp", Lines: lines}})
	if len(got) != 2 {
		t.Fatalf("got %d bubbles, want 2: %+v", len(got), got)
	}
}

func TestGroup_HyphenatedLineJoinsWithoutSpace(t *testing.T) {
	tests := []struct {
		name  string
		texts []string
		want  string
	}{
		{"word broken across lines", []string{"SAM-", "PLE"}, "SAMPLE"},
		{"dash on its own keeps the space", []string{"WAIT -", "NO"}, "WAIT - NO"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Group([]PageLines{{
				Page:  "004.jpg",
				Lines: stack(100, []float64{100, 122}, tt.texts),
			}})
			if len(got) != 1 || got[0].EN != tt.want {
				t.Fatalf("Group() = %+v, want one bubble %q", got, tt.want)
			}
		})
	}
}

func TestGroup_EmptyPageGivesNoBubbles(t *testing.T) {
	got := Group([]PageLines{{Page: "005.jpg", Width: 800, Height: 1200}})
	if len(got) != 0 {
		t.Fatalf("got %d bubbles, want none: %+v", len(got), got)
	}
}

func TestGroup_TallLineBoxStillJoinsNextLine(t *testing.T) {
	// Vision gives one line a box twice the height of the next, so the
	// boxes overlap by more than half the shorter line.
	got := Group([]PageLines{{Page: "003.jpg", Lines: []Line{
		{X: 590, Y: 1027, W: 184, H: 34, Text: "LINE ONE"},
		{X: 594, Y: 1053, W: 164, H: 16, Text: "LINE TWO"},
	}}})
	if len(got) != 1 {
		t.Fatalf("got %d bubbles, want 1: %+v", len(got), got)
	}
}

func TestGroup_OverlappingGroupsMerge(t *testing.T) {
	// Two groups whose boxes overlap are one balloon, even when their
	// lines' centres are too far apart to chain.
	got := Group([]PageLines{{Page: "006.jpg", Lines: []Line{
		{X: 593, Y: 651, W: 82, H: 30, Text: "LINE ONE"},
		{X: 594, Y: 671, W: 71, H: 30, Text: "LINE TWO"},
		{X: 640, Y: 684, W: 30, H: 30, Text: "LINE THREE"},
		{X: 594, Y: 703, W: 71, H: 30, Text: "LINE FOUR"},
	}}})
	if len(got) != 1 {
		t.Fatalf("got %d bubbles, want 1: %+v", len(got), got)
	}
	if got[0].ID != "006-01" {
		t.Errorf("ID = %q, want 006-01", got[0].ID)
	}
}

func TestGroup_ParagraphBreakInsideBalloonJoins(t *testing.T) {
	// A blank line's worth of space inside one balloon (gap ≈ 1.05 lines)
	// still reads as one bubble.
	got := Group([]PageLines{{Page: "003.jpg", Lines: []Line{
		{X: 666, Y: 387, W: 62, H: 20, Text: "LINE ONE"},
		{X: 668, Y: 428, W: 58, H: 18, Text: "LINE TWO"},
	}}})
	if len(got) != 1 {
		t.Fatalf("got %d bubbles, want 1: %+v", len(got), got)
	}
}

func TestGroup_SlightOverlapOfDifferentSizesStaysApart(t *testing.T) {
	// A large heading whose box grazes a small label below it: two blocks.
	got := Group([]PageLines{{Page: "006.jpg", Lines: []Line{
		{X: 100, Y: 100, W: 400, H: 50, Text: "LARGE HEADING"},
		{X: 250, Y: 146, W: 120, H: 15, Text: "SMALL LABEL"},
	}}})
	if len(got) != 2 {
		t.Fatalf("got %d bubbles, want 2: %+v", len(got), got)
	}
}
