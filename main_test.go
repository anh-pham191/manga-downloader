package main

import (
	"context"
	"errors"
	"net/url"
	"os"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
)

// TestMain keeps every test in this package offline: commands that
// open a fetcher get a fake that serves a plain source-site page.
func TestMain(m *testing.M) {
	openFetcher = func(string) (fetcher.Fetcher, error) {
		return &pageFetcher{body: plainSourcePage}, nil
	}
	os.Exit(m.Run())
}

const plainSourcePage = `<!DOCTYPE html><html><body><div class="works-chapter-list"></div></body></html>`

const madaraMangaPage = `<!DOCTYPE html><html><body class="wp-manga-template-default single-wp-manga">
<h1>Sample Manga</h1></body></html>`

// pageFetcher answers every GET with body (or err) and records the URLs.
type pageFetcher struct {
	body string
	err  error
	gets []string
}

func (f *pageFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.gets = append(f.gets, req.URL)
	if f.err != nil {
		return nil, f.err
	}
	return &fetcher.Response{Body: []byte(f.body)}, nil
}

func (f *pageFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return nil, errors.New("unexpected POST")
}

// useFetcher makes openFetcher return f for the rest of the test.
func useFetcher(t *testing.T, f fetcher.Fetcher) {
	t.Helper()
	orig := openFetcher
	openFetcher = func(string) (fetcher.Fetcher, error) { return f, nil }
	t.Cleanup(func() { openFetcher = orig })
}
