package translate

import (
	"bytes"
	"embed"
	"encoding/json"
	"math"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed prompts/*.md
var promptFS embed.FS

var prompts = template.Must(template.ParseFS(promptFS, "prompts/*.md"))

// The schemas go to --json-schema, so the CLI holds the model to the
// shape; the Go checks then cover what a schema cannot (which ids).
var (
	translateSchema = compactJSON(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["blocks"],
  "properties": {
    "blocks": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["lines", "vi", "skip"],
        "properties": {
          "lines": {"type": "array", "items": {"type": "string"}},
          "vi": {"type": "string"},
          "skip": {"type": "boolean"}
        }
      }
    }
  }
}`)

	reviewSchema = compactJSON(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["fixes", "hold", "reasons"],
  "properties": {
    "fixes": {
      "type": "array",
      "items": {
        "type": "object",
        "additionalProperties": false,
        "required": ["id", "vi", "reason"],
        "properties": {
          "id": {"type": "string"},
          "vi": {"type": "string"},
          "reason": {"type": "string"}
        }
      }
    },
    "hold": {"type": "boolean"},
    "reasons": {"type": "array", "items": {"type": "string"}}
  }
}`)
)

// promptData fills the prompt templates. Page paths are absolute so the
// model can hand them straight to the Read tool; it has no tool to list
// a folder.
type promptData struct {
	Target, Style                               string
	SrcPages, OutPages                          []string
	LinesJSON, BubblesJSON, TextsJSON, FitsJSON string
}

// The JSON the model reads and writes: lowercase keys, and no layout
// fields it has no use for.
type bubbleJSON struct {
	ID   string `json:"id"`
	Page string `json:"page"`
	EN   string `json:"en"`
}

// lineJSON rounds the box to whole pixels: fractions only cost tokens.
type lineJSON struct {
	ID   string `json:"id"`
	Page string `json:"page"`
	Box  [4]int `json:"box"`
	Text string `json:"text"`
	Hint string `json:"hint"`
}

type blockJSON struct {
	Lines []string `json:"lines"`
	VI    string   `json:"vi"`
	Skip  bool     `json:"skip"`
}

type textJSON struct {
	ID   string `json:"id"`
	VI   string `json:"vi"`
	Skip bool   `json:"skip"`
}

type fitJSON struct {
	ID   string  `json:"id"`
	Size float64 `json:"size"`
	Fit  bool    `json:"fit"`
}

type fixJSON struct {
	ID     string `json:"id"`
	VI     string `json:"vi"`
	Reason string `json:"reason"`
}

type translateReply struct {
	Blocks []blockJSON `json:"blocks"`
}

type reviewReply struct {
	Fixes   []fixJSON `json:"fixes"`
	Hold    bool      `json:"hold"`
	Reasons []string  `json:"reasons"`
}

func translatePrompt(dir string, r TranslateRequest) (string, error) {
	return renderPrompt("translate.md", promptData{
		Target:    TargetLang,
		Style:     r.Style,
		SrcPages:  pagePaths(filepath.Join(dir, "src"), linePages(r.Lines)),
		LinesJSON: linesJSON(r.Lines),
	})
}

func reviewPrompt(dir string, r ReviewRequest) (string, error) {
	texts := make([]textJSON, len(r.Texts))
	for i, t := range r.Texts {
		texts[i] = textJSON{ID: t.ID, VI: t.VI, Skip: t.Skip}
	}
	fits := make([]fitJSON, len(r.Fits))
	for i, f := range r.Fits {
		fits[i] = fitJSON{ID: f.ID, Size: f.Size, Fit: f.Fit}
	}
	return renderPrompt("review.md", promptData{
		Target:      TargetLang,
		Style:       r.Style,
		SrcPages:    pagePaths(filepath.Join(dir, "src"), bubblePages(r.Bubbles)),
		OutPages:    outPagePaths(filepath.Join(dir, "out"), r.Bubbles, r.OutNames),
		BubblesJSON: bubblesJSON(r.Bubbles),
		TextsJSON:   jsonLines(texts),
		FitsJSON:    jsonLines(fits),
	})
}

func renderPrompt(name string, d promptData) (string, error) {
	var b strings.Builder
	if err := prompts.ExecuteTemplate(&b, name, d); err != nil {
		return "", err
	}
	return b.String(), nil
}

// pagePaths lists each page once, in first-seen order. Only pages with
// text are passed in: a page without text needs nothing from the model.
func pagePaths(dir string, pages []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range pages {
		if !seen[p] {
			seen[p] = true
			out = append(out, filepath.Join(dir, p))
		}
	}
	return out
}

func bubblePages(bubbles []Bubble) []string {
	out := make([]string, len(bubbles))
	for i, b := range bubbles {
		out[i] = b.Page
	}
	return out
}

func linePages(lines []TextLine) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Page
	}
	return out
}

// outPagePaths is pagePaths for the lettered pages, under their out/
// names.
func outPagePaths(dir string, bubbles []Bubble, names map[string]string) []string {
	src := pagePaths("", bubblePages(bubbles))
	out := make([]string, len(src))
	for i, p := range src {
		if n, ok := names[p]; ok {
			p = n
		}
		out[i] = filepath.Join(dir, p)
	}
	return out
}

func linesJSON(lines []TextLine) string {
	ls := make([]lineJSON, len(lines))
	for i, l := range lines {
		var box [4]int
		for j, v := range l.Box {
			box[j] = int(math.Round(v))
		}
		ls[i] = lineJSON{ID: l.ID, Page: l.Page, Box: box, Text: l.Text, Hint: l.Hint}
	}
	return jsonLines(ls)
}

func bubblesJSON(bubbles []Bubble) string {
	bs := make([]bubbleJSON, len(bubbles))
	for i, b := range bubbles {
		bs[i] = bubbleJSON{ID: b.ID, Page: b.Page, EN: b.EN}
	}
	return jsonLines(bs)
}

// jsonLines writes a list one object per line, which reads more easily
// than indented JSON for a chapter of sixty bubbles. Only the plain
// structs above reach it, and they cannot fail to marshal.
func jsonLines[T any](items []T) string {
	if len(items) == 0 {
		return "[]"
	}
	lines := make([]string, len(items))
	for i, it := range items {
		b, err := json.Marshal(it)
		if err != nil {
			panic(err)
		}
		lines[i] = "  " + string(b)
	}
	return "[\n" + strings.Join(lines, ",\n") + "\n]"
}

// compactJSON puts a schema on one line so it passes as one argv entry.
func compactJSON(s string) string {
	var b bytes.Buffer
	if err := json.Compact(&b, []byte(s)); err != nil {
		panic(err)
	}
	return b.String()
}
