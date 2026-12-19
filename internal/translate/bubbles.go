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
)

// Group gathers each page's recognised lines into bubbles. Lines are
// taken in reading order by (y, x), and each joins the most recent group
// whose last line sits just above it and roughly centred on it; this
// keeps neighbouring balloons apart even when their lines interleave in
// y. Bubble IDs number each page's groups from 01 in the order they
// start. A page with no lines gives no bubbles.
func Group(pages []PageLines) []Bubble {
	var bubbles []Bubble
	for _, p := range pages {
		bubbles = append(bubbles, groupPage(p)...)
	}
	return bubbles
}

func groupPage(p PageLines) []Bubble {
	lines := append([]Line(nil), p.Lines...)
	sort.SliceStable(lines, func(i, j int) bool {
		if lines[i].Y != lines[j].Y {
			return lines[i].Y < lines[j].Y
		}
		return lines[i].X < lines[j].X
	})

	var groups [][]Line
	for _, l := range lines {
		joined := false
		for g := len(groups) - 1; g >= 0; g-- {
			if follows(groups[g][len(groups[g])-1], l) {
				groups[g] = append(groups[g], l)
				joined = true
				break
			}
		}
		if !joined {
			groups = append(groups, []Line{l})
		}
	}

	groups = mergeOverlapping(groups)

	stem := strings.TrimSuffix(p.Page, filepath.Ext(p.Page))
	bubbles := make([]Bubble, len(groups))
	for i, g := range groups {
		bubbles[i] = Bubble{
			ID:         fmt.Sprintf("%s-%02d", stem, i+1),
			Page:       p.Page,
			Box:        unionBox(g),
			LineHeight: meanHeight(g),
			EN:         joinText(g),
		}
	}
	return bubbles
}

// follows reports whether next continues the bubble whose last line is
// last.
func follows(last, next Line) bool {
	gap := next.Y - (last.Y + last.H)
	h := math.Max(last.H, next.H)
	if gap <= minGapRatio*h || gap >= maxGapRatio*h {
		return false
	}
	centreDiff := math.Abs((next.X + next.W/2) - (last.X + last.W/2))
	return centreDiff < math.Max(last.W, next.W)*centreGapRatio
}

// mergeOverlapping joins groups whose boxes overlap: lettering them
// separately would draw one text block over the other. A merged group
// keeps the earlier group's place and reads its lines in (y, x) order.
func mergeOverlapping(groups [][]Line) [][]Line {
	for merged := true; merged; {
		merged = false
		for i := 0; i < len(groups) && !merged; i++ {
			for j := i + 1; j < len(groups); j++ {
				if !overlaps(unionBox(groups[i]), unionBox(groups[j])) {
					continue
				}
				g := append(groups[i], groups[j]...)
				sort.SliceStable(g, func(a, b int) bool {
					if g[a].Y != g[b].Y {
						return g[a].Y < g[b].Y
					}
					return g[a].X < g[b].X
				})
				groups[i] = g
				groups = append(groups[:j], groups[j+1:]...)
				merged = true
				break
			}
		}
	}
	return groups
}

func overlaps(a, b [4]float64) bool {
	return a[0] < b[0]+b[2] && b[0] < a[0]+a[2] && a[1] < b[1]+b[3] && b[1] < a[1]+a[3]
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
