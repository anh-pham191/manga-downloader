package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/pipeline"
)

func TestFormatSummary(t *testing.T) {
	res := pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Gintama", NewChapters: 2, MissingImages: 3, Status: "ok"},
		{Name: "Naruto", Status: "no-archive", Err: pipeline.ErrNoArchive},
		{Name: "One Piece", Status: "failed", Err: errors.New("boom")},
	}}
	s := formatSummary(res)
	for _, want := range []string{"Gintama", "2", "ok", "Naruto", "no-archive", "One Piece", "failed", "boom", "new chapters: 2", "missing images: 3", "failed: 2", "MISSING IMG"} {
		if !strings.Contains(s, want) {
			t.Fatalf("summary missing %q:\n%s", want, s)
		}
	}
}

func TestPromptDomain_ReadsLine(t *testing.T) {
	var out strings.Builder
	ask := promptDomain(strings.NewReader("  truyenqqnew.com \n"), &out)
	got := ask("truyenqqko.com", errors.New("no such host"))
	if got != "truyenqqnew.com" {
		t.Fatalf("got %q", got)
	}
	if !strings.Contains(out.String(), "truyenqqko.com") || !strings.Contains(out.String(), "no such host") {
		t.Fatalf("prompt must show evidence:\n%s", out.String())
	}
}

func TestPromptDomain_EmptyAborts(t *testing.T) {
	ask := promptDomain(strings.NewReader("\n"), &strings.Builder{})
	if got := ask("x", errors.New("e")); got != "" {
		t.Fatalf("expected abort, got %q", got)
	}
}

func TestFormatSummary_EmptyChaptersCountedNotFailed(t *testing.T) {
	s := formatSummary(pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Sample Manga", NewChapters: 1, Empty: 2, Status: "ok"},
	}})
	if !strings.Contains(s, "empty chapters: 2") || !strings.Contains(s, "failed: 0") {
		t.Fatalf("summary:\n%s", s)
	}
}

func TestFormatSummary_FinishedNotCountedAsFailure(t *testing.T) {
	s := formatSummary(pipeline.UpdateAllResult{Outcomes: []pipeline.MangaOutcome{
		{Name: "Slam Dunk", Status: "finished"},
		{Name: "One Piece", NewChapters: 1, Status: "ok"},
	}})
	if !strings.Contains(s, "finished") || !strings.Contains(s, "failed: 0") || !strings.Contains(s, "finished: 1") {
		t.Fatalf("summary:\n%s", s)
	}
}
