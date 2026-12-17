package site

import (
	"fmt"
	"strconv"
)

// Numbered is one chapter link as a chapter list gives it: its URL and,
// when the site supplied one, its chapter number.
type Numbered struct {
	URL       string
	Number    string
	HasNumber bool
}

// NumberByPosition gives every item without a number its position
// number, counted from the oldest, and returns a note for each. items
// are in list order, newest first. The number is "K" when no item has
// one of its own and "0.K" when some do, so a positional chapter sorts
// before chapter 1 and never takes a number a later chapter will need.
// A "0.K" an item already holds (chapter 0.5, say) is passed over, so
// the two never clash and neither chapter is dropped.
func NumberByPosition(items []Numbered) (notes []string) {
	taken := map[string]bool{}
	for _, it := range items {
		if it.HasNumber {
			taken[it.Number] = true
		}
	}
	anyNumbered := len(taken) > 0
	k := 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].HasNumber {
			continue
		}
		var number string
		for {
			k++
			number = strconv.Itoa(k)
			if anyNumbered {
				number = "0." + number
			}
			if !taken[number] {
				break
			}
		}
		items[i].Number = number
		notes = append(notes, fmt.Sprintf("numbered by position: %s -> %s", items[i].URL, number))
	}
	return notes
}
