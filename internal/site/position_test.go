package site

import (
	"reflect"
	"testing"
)

func numbers(items []Numbered) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Number
	}
	return out
}

func TestNumberByPosition_AllNumbered(t *testing.T) {
	items := []Numbered{
		{URL: "https://example.com/c/2", Number: "2", HasNumber: true},
		{URL: "https://example.com/c/1", Number: "1", HasNumber: true},
	}
	notes := NumberByPosition(items)
	if len(notes) != 0 {
		t.Errorf("notes = %q, want none", notes)
	}
	if got, want := numbers(items), []string{"2", "1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("numbers = %q, want %q", got, want)
	}
}

func TestNumberByPosition_NoneNumbered(t *testing.T) {
	// Newest first: the last item is the oldest and becomes "1".
	items := []Numbered{
		{URL: "https://example.com/c/c"},
		{URL: "https://example.com/c/b"},
		{URL: "https://example.com/c/a"},
	}
	notes := NumberByPosition(items)
	if got, want := numbers(items), []string{"3", "2", "1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("numbers = %q, want %q", got, want)
	}
	wantNotes := []string{
		"numbered by position: https://example.com/c/a -> 1",
		"numbered by position: https://example.com/c/b -> 2",
		"numbered by position: https://example.com/c/c -> 3",
	}
	if !reflect.DeepEqual(notes, wantNotes) {
		t.Errorf("notes = %q, want %q", notes, wantNotes)
	}
}

func TestNumberByPosition_MixedSkipsTakenNumbers(t *testing.T) {
	// Numberless items sit in gaps between numbered neighbours, and one
	// item already holds "0.1", so the oldest numberless item takes "0.2".
	items := []Numbered{
		{URL: "https://example.com/c/3", Number: "3", HasNumber: true},
		{URL: "https://example.com/c/extra-b"},
		{URL: "https://example.com/c/2", Number: "2", HasNumber: true},
		{URL: "https://example.com/c/extra-a"},
		{URL: "https://example.com/c/0-1", Number: "0.1", HasNumber: true},
	}
	notes := NumberByPosition(items)
	if got, want := numbers(items), []string{"3", "0.3", "2", "0.2", "0.1"}; !reflect.DeepEqual(got, want) {
		t.Errorf("numbers = %q, want %q", got, want)
	}
	wantNotes := []string{
		"numbered by position: https://example.com/c/extra-a -> 0.2",
		"numbered by position: https://example.com/c/extra-b -> 0.3",
	}
	if !reflect.DeepEqual(notes, wantNotes) {
		t.Errorf("notes = %q, want %q", notes, wantNotes)
	}
	for _, it := range items {
		if it.URL == "https://example.com/c/extra-a" && it.HasNumber {
			t.Errorf("HasNumber changed for %s; only Number is filled", it.URL)
		}
	}
}
