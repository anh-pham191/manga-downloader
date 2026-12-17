package mcp

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
)

// plainPageFetcher answers every request with a page that is not any
// recognised platform, so site-kind detection picks the original source
// and tests never reach the network.
type plainPageFetcher struct{ body string }

func (f plainPageFetcher) Get(context.Context, fetcher.Request) (*fetcher.Response, error) {
	return &fetcher.Response{Body: []byte(f.body), ContentType: "text/html"}, nil
}
func (f plainPageFetcher) Post(context.Context, fetcher.Request, url.Values) (*fetcher.Response, error) {
	return &fetcher.Response{Body: []byte(f.body), ContentType: "text/html"}, nil
}

func TestMain(m *testing.M) {
	newSyncFetcher = func(*fetcher.CookieFile) (fetcher.Fetcher, error) {
		return plainPageFetcher{body: "<html><body><h1>Sample Manga</h1></body></html>"}, nil
	}
	os.Exit(m.Run())
}

// useSyncFetcher makes the sync tools read through f for this test.
func useSyncFetcher(t *testing.T, f fetcher.Fetcher) {
	t.Helper()
	prev := newSyncFetcher
	newSyncFetcher = func(*fetcher.CookieFile) (fetcher.Fetcher, error) { return f, nil }
	t.Cleanup(func() { newSyncFetcher = prev })
}
