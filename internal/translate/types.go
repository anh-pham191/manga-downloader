// Package translate turns folders of chapter pages into lettered pages
// in another language and packs approved chapters into an archive.
// See AGENTS.md in this folder for the work-folder contract.
package translate

// Line is one line of text Vision recognised, in pixels with the origin
// at the top left of the page.
type Line struct {
	X, Y, W, H float64
	Text       string
}

// PageLines is every recognised line on one page.
type PageLines struct {
	Page          string // file name, without directory
	Width, Height int
	Lines         []Line
}

// TextLine is one recognised line as the translator sees it. Hint is
// the id of the bubble Group put the line in.
type TextLine struct {
	ID   string // "<page stem>-L<NN>", NN from 01 in (y, x) reading order
	Page string
	Box  [4]float64 // x, y, w, h in pixels, origin top left
	Text string
	Hint string
}

// Block is the translator's grouping of lines that read as one balloon,
// caption or label: they are erased and lettered together. Skip leaves
// them as the original art.
type Block struct {
	Lines []string // line ids, all on one page
	VI    string
	Skip  bool
}

// Bubble is a group of lines that read as one balloon or caption.
type Bubble struct {
	ID         string // "<page stem>-<NN>", NN from 01 in reading order
	Page       string
	Box        [4]float64 // x, y, w, h in pixels, origin top left
	LineHeight float64
	EN         string
	Lines      []string `json:",omitempty"` // line ids; absent in chapters translated before lines.json
}

// LetterBubble is one area to erase and the text to letter into it.
type LetterBubble struct {
	ID         string
	Box        [4]float64
	LineHeight float64
	Text       string
}

// Fit reports the font size a bubble was lettered at and whether the
// text fitted its area.
type Fit struct {
	ID   string
	Size float64
	Fit  bool
}

// Text is the translation of one bubble. Skip leaves the original art
// in place (sound effects drawn as part of the picture).
type Text struct {
	ID   string
	VI   string
	Skip bool
}

// Fix is a reviewer's replacement text for one bubble.
type Fix struct {
	ID, VI, Reason string
}

// ReviewResult is the one review round's verdict on a chapter.
type ReviewResult struct {
	Fixes   []Fix
	Hold    bool
	Reasons []string
}
