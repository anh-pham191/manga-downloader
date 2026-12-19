package translate

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// textLines lists every recognised line with its id, page by page in
// (y, x) reading order, and the Group bubble it fell in as a hint.
func textLines(pages []PageLines) []TextLine {
	hint := map[string]string{}
	for _, b := range Group(pages) {
		for _, id := range b.Lines {
			hint[id] = b.ID
		}
	}
	var out []TextLine
	for _, p := range pages {
		stem := pageStem(p.Page)
		for i, l := range readingOrder(p.Lines) {
			id := lineID(stem, i)
			out = append(out, TextLine{ID: id, Page: p.Page, Box: [4]float64{l.X, l.Y, l.W, l.H}, Text: l.Text, Hint: hint[id]})
		}
	}
	return out
}

// buildBubbles turns the translator's blocks into the bubbles to letter
// and their texts. A bubble covers its block's lines; bubbles are
// numbered per page from 01 in the reading order of each block's first
// line, and read their lines in reading order whatever order the block
// lists them in. The blocks are checked first (checkBlocks).
func buildBubbles(lines []TextLine, blocks []Block) ([]Bubble, []Text, error) {
	if err := checkBlocks(lines, blocks); err != nil {
		return nil, nil, err
	}
	pos := make(map[string]int, len(lines)) // reading order across the chapter
	for i, l := range lines {
		pos[l.ID] = i
	}
	type member struct {
		idx   []int // positions in lines, sorted
		block Block
	}
	ms := make([]member, len(blocks))
	for i, b := range blocks {
		idx := make([]int, len(b.Lines))
		for j, id := range b.Lines {
			idx[j] = pos[id]
		}
		sort.Ints(idx)
		ms[i] = member{idx, b}
	}
	sort.SliceStable(ms, func(i, j int) bool { return ms[i].idx[0] < ms[j].idx[0] })

	bubbles := make([]Bubble, 0, len(ms))
	texts := make([]Text, 0, len(ms))
	n := map[string]int{} // bubbles so far per page
	for _, m := range ms {
		page := lines[m.idx[0]].Page
		n[page]++
		group := make([]Line, len(m.idx))
		ids := make([]string, len(m.idx))
		for j, k := range m.idx {
			l := lines[k]
			group[j] = Line{X: l.Box[0], Y: l.Box[1], W: l.Box[2], H: l.Box[3], Text: l.Text}
			ids[j] = l.ID
		}
		b := bubbleFrom(fmt.Sprintf("%s-%02d", pageStem(page), n[page]), page, group)
		b.Lines = ids
		bubbles = append(bubbles, b)
		texts = append(texts, Text{ID: b.ID, VI: strings.TrimSpace(m.block.VI), Skip: m.block.Skip})
	}
	return bubbles, texts, nil
}

// checkBlocks holds the translator's blocks to the lines asked for:
// every line id in exactly one block, no others, each block's lines on
// one page, and text for every block not skipped. Blocks are named by
// their first listed line.
func checkBlocks(lines []TextLine, blocks []Block) error {
	page := make(map[string]string, len(lines))
	for _, l := range lines {
		page[l.ID] = l.Page
	}
	seen := map[string]bool{}
	var unknown, dup, noLines, crossPage, empty []string
	for i, b := range blocks {
		if len(b.Lines) == 0 {
			noLines = append(noLines, strconv.Itoa(i+1))
			continue
		}
		pages := map[string]bool{}
		for _, id := range b.Lines {
			switch p, ok := page[id]; {
			case !ok:
				unknown = append(unknown, id)
			case seen[id]:
				dup = append(dup, id)
			default:
				seen[id] = true
				pages[p] = true
			}
		}
		if len(pages) > 1 {
			crossPage = append(crossPage, b.Lines[0])
		}
		if !b.Skip && strings.TrimSpace(b.VI) == "" {
			empty = append(empty, b.Lines[0])
		}
	}
	var missing []string
	for _, l := range lines {
		if !seen[l.ID] {
			missing = append(missing, l.ID)
		}
	}
	if err := problems([]idProblem{
		{"missing line ids", missing},
		{"unknown line ids", unknown},
		{"repeated line ids", dup},
		{"blocks with no lines at positions", noLines},
		{"blocks across pages starting at", crossPage},
		{"empty text for blocks starting at", empty},
	}); err != nil {
		return fmt.Errorf("translate: %w", err)
	}
	return nil
}
