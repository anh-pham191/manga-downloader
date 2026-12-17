package mcp

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
)

func TestMapError_SiteRefused(t *testing.T) {
	te := MapError(fmt.Errorf("list chapters: %w", fetcher.ErrSiteRefused))
	if te.Code != CodeSiteRefused {
		t.Fatalf("code = %q, want %q", te.Code, CodeSiteRefused)
	}
	if strings.Contains(te.Message, "Ask the user for a fresh") {
		t.Fatalf("message %q must not ask for a new cookie", te.Message)
	}
	if !strings.Contains(te.Message, "update_cookie will not help") {
		t.Fatalf("message %q must say a new cookie will not help", te.Message)
	}
}

// A Madara run is told a 403 is the site's refusal, and a refusal from
// its pipeline reaches the agent as SITE_REFUSED, never CF_TOKEN_EXPIRED.
func TestRunSync_MadaraRefusalIsSiteRefused(t *testing.T) {
	useSyncFetcher(t, plainPageFetcher{body: madaraMangaPage})
	var got pipeline.Opts
	exec := &SyncExecutor{
		Root: t.TempDir(), CookiesPath: t.TempDir() + "/cookies.json", RunState: &RunState{},
		runFn: func(_ context.Context, o pipeline.Opts) error {
			got = o
			return fmt.Errorf("list chapters: %w", fetcher.ErrSiteRefused)
		},
	}
	seedCookieFile(t, exec.CookiesPath)
	_, err := exec.Run(context.Background(), pipeline.SyncManga, SyncInput{URL: "https://example.com/manga/sample-manga/"})
	var te *ToolError
	if !errors.As(err, &te) || te.Code != CodeSiteRefused {
		t.Fatalf("err = %v, want SITE_REFUSED", err)
	}
	if !got.ForbiddenIsRefusal {
		t.Fatalf("Madara run must have ForbiddenIsRefusal set: %+v", got)
	}
}

func TestRunSync_SourceKeepsForbiddenAsExpiry(t *testing.T) {
	var got pipeline.Opts
	exec := &SyncExecutor{
		Root: t.TempDir(), CookiesPath: t.TempDir() + "/cookies.json", RunState: &RunState{},
		runFn: func(_ context.Context, o pipeline.Opts) error { got = o; return nil },
	}
	seedCookieFile(t, exec.CookiesPath)
	if _, err := exec.Run(context.Background(), pipeline.SyncManga, SyncInput{URL: "https://example.com/manga/sample"}); err != nil {
		t.Fatal(err)
	}
	if got.ForbiddenIsRefusal {
		t.Fatal("source run must keep a 403 as cookie expiry")
	}
}
