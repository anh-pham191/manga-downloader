package translate

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Grouping thresholds, tuned on trial chapters. A line joins a group
// when it starts no more than half a line above the group's last line
// ends (Vision boxes overlap, and one line's box can be twice as tall as
// its neighbour's) and less than 1.2 lines below it, which still allows
// a blank line inside one balloon; and when the two centres sit within
// 0.6 of the wider line's width. Line height is the taller of the two.
const (
	minGapRatio    = -0.5
	maxGapRatio    = 1.2
	centreGapRatio = 0.6
	// Lines of one balloon share a lettering size; Vision can return one
	// line's box at about twice its neighbour's height, but a heading over
	// a caption differs by more.
	maxHeightRatio = 2.5
	// Groups merge only when their boxes share at least this much of the
	// smaller box's area; a graze between a heading and a label does not.
	minOverlapShare = 0.25
)

// Group gathers each page's recognised lines into bubbles. Lines are
// taken in reading order by (y, x), and each joins the most recent group
// whose last line sits just above it and roughly centred on it; this
// keeps neighbouring balloons apart even when their lines interleave in
// y. Bubble IDs number each page's groups from 01 in the order they
// start, and each bubble lists the ids of its lines (see lineID). A page
// with no lines gives no bubbles.
//
// The grouping is geometry only, so it is a hint for the translator,
// which decides the blocks that are erased and lettered together.
func Group(pages []PageLines) []Bubble {
	var bubbles []Bubble
	for _, p := range pages {
		bubbles = append(bubbles, groupPage(p)...)
	}
	return bubbles
}

func groupPage(p PageLines) []Bubble {
	lines := readingOrder(p.Lines)

	var groups [][]int // indexes into lines, each group in reading order
	for i, l := range lines {
		joined := false
		for g := len(groups) - 1; g >= 0; g-- {
			if follows(lines[groups[g][len(groups[g])-1]], l) {
				groups[g] = append(groups[g], i)
				joined = true
				break
			}
		}
		if !joined {
			groups = append(groups, []int{i})
		}
	}

	groups = mergeOverlapping(lines, groups)

	stem := pageStem(p.Page)
	bubbles := make([]Bubble, len(groups))
	for i, g := range groups {
		members := make([]Line, len(g))
		ids := make([]string, len(g))
		for j, k := range g {
			members[j] = lines[k]
			ids[j] = lineID(stem, k)
		}
		bubbles[i] = bubbleFrom(fmt.Sprintf("%s-%02d", stem, i+1), p.Page, members)
		bubbles[i].Lines = ids
	}
	return bubbles
}

// readingOrder returns a copy of lines sorted by (y, x). Line ids and
// the hint grouping both number lines in this order.
func readingOrder(lines []Line) []Line {
	out := append([]Line(nil), lines...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Y != out[j].Y {
			return out[i].Y < out[j].Y
		}
		return out[i].X < out[j].X
	})
	return out
}

// bubbleFrom builds a bubble covering lines, which are in reading order.
func bubbleFrom(id, page string, lines []Line) Bubble {
	return Bubble{
		ID:         id,
		Page:       page,
		Box:        unionBox(lines),
		LineHeight: meanHeight(lines),
		EN:         joinText(lines),
	}
}

func pageStem(page string) string {
	return strings.TrimSuffix(page, filepath.Ext(page))
}

// lineID names the i-th line (from 0) of a page in reading order.
func lineID(stem string, i int) string {
	return fmt.Sprintf("%s-L%02d", stem, i+1)
}

// follows reports whether next continues the bubble whose last line is
// last.
func follows(last, next Line) bool {
	gap := next.Y - (last.Y + last.H)
	h := math.Max(last.H, next.H)
	if h > maxHeightRatio*math.Min(last.H, next.H) {
		return false
	}
	if gap <= minGapRatio*h || gap >= maxGapRatio*h {
		return false
	}
	centreDiff := math.Abs((next.X + next.W/2) - (last.X + last.W/2))
	return centreDiff < math.Max(last.W, next.W)*centreGapRatio
}

// mergeOverlapping joins groups whose boxes overlap: lettering them
// separately would draw one text block over the other. A merged group
// keeps the earlier group's place and reads its lines in (y, x) order,
// which is index order because lines is sorted.
func mergeOverlapping(lines []Line, groups [][]int) [][]int {
	pick := func(g []int) []Line {
		out := make([]Line, len(g))
		for i, k := range g {
			out[i] = lines[k]
		}
		return out
	}
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(groups) && !merged; i++ {
			for j := i + 1; j < len(groups); j++ {
				if !sameBlock(pick(groups[i]), pick(groups[j])) {
					continue
				}
				g := append(groups[i], groups[j]...)
				sort.Ints(g)
				groups[i] = g
				groups = append(groups[:j], groups[j+1:]...)
				merged = true
				break
			}
		}
	}
	return groups
}

// sameBlock reports whether two groups are one balloon split in two:
// their boxes overlap by a real share of the smaller one, and their
// lettering is about the same size.
func sameBlock(a, b []Line) bool {
	ha, hb := meanHeight(a), meanHeight(b)
	if math.Max(ha, hb) > maxHeightRatio*math.Min(ha, hb) {
		return false
	}
	ba, bb := unionBox(a), unionBox(b)
	w := math.Min(ba[0]+ba[2], bb[0]+bb[2]) - math.Max(ba[0], bb[0])
	h := math.Min(ba[1]+ba[3], bb[1]+bb[3]) - math.Max(ba[1], bb[1])
	if w <= 0 || h <= 0 {
		return false
	}
	smaller := math.Min(ba[2]*ba[3], bb[2]*bb[3])
	return w*h >= minOverlapShare*smaller
}

func unionBox(lines []Line) [4]float64 {
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, l := range lines {
		minX = math.Min(minX, l.X)
		minY = math.Min(minY, l.Y)
		maxX = math.Max(maxX, l.X+l.W)
		maxY = math.Max(maxY, l.Y+l.H)
	}
	return [4]float64{minX, minY, maxX - minX, maxY - minY}
}

func meanHeight(lines []Line) float64 {
	var sum float64
	for _, l := range lines {
		sum += l.H
	}
	return sum / float64(len(lines))
}

// joinText joins the lines with spaces. A line ending in a letter and a
// hyphen is a word the letterer broke across lines, so it joins the next
// line with no space and loses the hyphen; Vision returns such a word
// as "SAM-" and "PLE", which would otherwise read as two words.
func joinText(lines []Line) string {
	var b strings.Builder
	for i, l := range lines {
		text := l.Text
		if i < len(lines)-1 && brokenWord(text) {
			b.WriteString(strings.TrimSuffix(text, "-"))
			continue
		}
		b.WriteString(text)
		if i < len(lines)-1 {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

func brokenWord(text string) bool {
	rest, ok := strings.CutSuffix(text, "-")
	if !ok {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(rest)
	return unicode.IsLetter(r)
}
