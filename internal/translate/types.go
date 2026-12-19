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

// Bubble is a group of lines that read as one balloon or caption.
type Bubble struct {
	ID         string // "<page stem>-<NN>", NN from 01 in reading order
	Page       string
	Box        [4]float64 // x, y, w, h in pixels, origin top left
	LineHeight float64
	EN         string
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
