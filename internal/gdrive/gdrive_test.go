package gdrive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/anhpham/downloader/internal/fetcher"
)

// fakeFetcher answers each GET from a list of canned replies, in order,
// and records the URLs it was asked for.
type fakeFetcher struct {
	replies []reply
	got     []string
}

type reply struct {
	body []byte
	err  error
}

func (f *fakeFetcher) Get(_ context.Context, req fetcher.Request) (*fetcher.Response, error) {
	f.got = append(f.got, req.URL)
	if len(f.replies) == 0 {
		return nil, fmt.Errorf("unexpected GET %s", req.URL)
	}
	r := f.replies[0]
	f.replies = f.replies[1:]
	if r.err != nil {
		return nil, r.err
	}
	return &fetcher.Response{Body: r.body, ContentType: "application/octet-stream"}, nil
}

func (f *fakeFetcher) Post(_ context.Context, req fetcher.Request, _ url.Values) (*fetcher.Response, error) {
	return nil, fmt.Errorf("unexpected POST %s", req.URL)
}

var samplePDF = []byte("%PDF-1.4\n1 0 obj << >> endobj\ntrailer << >>\n%%EOF\n")

func mustQuery(t *testing.T, raw string) (*url.URL, url.Values) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u, u.Query()
}

func TestFileID(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want File
		ok   bool
	}{
		{"preview iframe", "https://drive.google.com/file/d/AbC_12-x/preview", File{ID: "AbC_12-x"}, true},
		{"preview with resource key", "https://drive.google.com/file/d/AbC_12-x/preview?resourcekey=0-rk_9", File{ID: "AbC_12-x", ResourceKey: "0-rk_9"}, true},
		{"view link", "https://drive.google.com/file/d/AbC/view?usp=sharing", File{ID: "AbC"}, true},
		{"no trailing segment", "https://drive.google.com/file/d/AbC", File{ID: "AbC"}, true},
		{"uc id query", "https://drive.google.com/uc?export=download&id=XyZ", File{ID: "XyZ"}, true},
		{"open id query with key", "https://drive.google.com/open?id=XyZ&resourcekey=k1", File{ID: "XyZ", ResourceKey: "k1"}, true},
		{"protocol relative", "//drive.google.com/file/d/AbC/preview", File{ID: "AbC"}, true},
		{"not drive", "https://example.com/file/d/AbC/preview", File{}, false},
		{"drive without id", "https://drive.google.com/drive/folders", File{}, false},
		{"empty id", "https://drive.google.com/file/d//preview", File{}, false},
		{"garbage", "::not a url", File{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := FileID(c.in)
			if ok != c.ok || got != c.want {
				t.Fatalf("FileID(%q) = %+v, %v; want %+v, %v", c.in, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestDownload_DirectPDF(t *testing.T) {
	f := &fakeFetcher{replies: []reply{{body: samplePDF}}}
	got, err := Download(context.Background(), f, File{ID: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, samplePDF) {
		t.Fatalf("body = %q, want the PDF bytes", got)
	}
	if len(f.got) != 1 {
		t.Fatalf("GETs = %v, want one", f.got)
	}
	u, q := mustQuery(t, f.got[0])
	if u.Host != "drive.google.com" || u.Path != "/uc" || q.Get("export") != "download" || q.Get("id") != "abc" {
		t.Fatalf("first GET = %s, want drive.google.com/uc?export=download&id=abc", f.got[0])
	}
	if q.Has("resourcekey") {
		t.Fatalf("first GET = %s sent a resourcekey it was not given", f.got[0])
	}
}

func TestDownload_PDFMarkerAfterLeadingBytes(t *testing.T) {
	body := append([]byte("\xef\xbb\xbf\r\n  "), samplePDF...)
	f := &fakeFetcher{replies: []reply{{body: body}}}
	got, err := Download(context.Background(), f, File{ID: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, body) {
		t.Fatal("body changed; want it returned as fetched")
	}
}

func TestDownload_PDFMarkerTooLateIsRefused(t *testing.T) {
	body := append(bytes.Repeat([]byte("x"), 2048), samplePDF...)
	f := &fakeFetcher{replies: []reply{{body: body}}}
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
}

const warningPage = `<!DOCTYPE html><html><head><title>Google Drive - Virus scan warning</title></head>
<body><p>Google Drive can't scan this file for viruses.</p>
<form id="download-form" action="https://drive.usercontent.google.com/download" method="get">
<input type="submit" id="uc-download-link" value="Download anyway">
<input type="hidden" name="id" value="abc">
<input type="hidden" name="export" value="download">
<input type="hidden" name="confirm" value="t">
<input type="hidden" name="uuid" value="1234-uuid">
</form></body></html>`

func TestDownload_VirusScanWarningForwardsForm(t *testing.T) {
	f := &fakeFetcher{replies: []reply{{body: []byte(warningPage)}, {body: samplePDF}}}
	got, err := Download(context.Background(), f, File{ID: "abc"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, samplePDF) {
		t.Fatalf("body = %q, want the PDF bytes", got)
	}
	if len(f.got) != 2 {
		t.Fatalf("GETs = %v, want two", f.got)
	}
	u, q := mustQuery(t, f.got[1])
	if u.Scheme != "https" || u.Host != "drive.usercontent.google.com" || u.Path != "/download" {
		t.Fatalf("form GET = %s, want the form action", f.got[1])
	}
	want := map[string]string{"id": "abc", "export": "download", "confirm": "t", "uuid": "1234-uuid"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Fatalf("form GET %s: %s = %q, want %q", f.got[1], k, q.Get(k), v)
		}
	}
}

func TestDownload_ResourceKeyForwardedOnBothRequests(t *testing.T) {
	f := &fakeFetcher{replies: []reply{{body: []byte(warningPage)}, {body: samplePDF}}}
	if _, err := Download(context.Background(), f, File{ID: "abc", ResourceKey: "0-rk"}); err != nil {
		t.Fatal(err)
	}
	for i, raw := range f.got {
		_, q := mustQuery(t, raw)
		if q.Get("resourcekey") != "0-rk" {
			t.Fatalf("GET %d = %s, want resourcekey=0-rk", i, raw)
		}
	}
}

func TestDownload_WarningFormLeadingToHTMLIsRefused(t *testing.T) {
	f := &fakeFetcher{replies: []reply{{body: []byte(warningPage)}, {body: []byte("<html><head><title>Sorry</title></head></html>")}}}
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
}

func TestDownload_FormToForeignHostIsRefused(t *testing.T) {
	page := strings.Replace(warningPage, "https://drive.usercontent.google.com/download", "https://example.com/download", 1)
	f := &fakeFetcher{replies: []reply{{body: []byte(page)}}}
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
	if len(f.got) != 1 {
		t.Fatalf("GETs = %v; a form pointing off Google must not be followed", f.got)
	}
}

func TestDownload_QuotaPageIsRefusedWithTitle(t *testing.T) {
	page := `<html><head><title>Google Drive - Quota exceeded</title></head>
<body><p>Too many users have viewed or downloaded this file recently.</p></body></html>`
	f := &fakeFetcher{replies: []reply{{body: []byte(page)}}}
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
	if !strings.Contains(err.Error(), "Quota exceeded") {
		t.Fatalf("err = %q, want the page title as the reason", err)
	}
}

func TestDownload_403IsRefusedNotCloudflare(t *testing.T) {
	for _, step := range []string{"first request", "form request"} {
		t.Run(step, func(t *testing.T) {
			cf := fmt.Errorf("get: %w", fetcher.ErrCloudflareExpired)
			replies := []reply{{err: cf}}
			if step == "form request" {
				replies = []reply{{body: []byte(warningPage)}, {err: cf}}
			}
			f := &fakeFetcher{replies: replies}
			_, err := Download(context.Background(), f, File{ID: "abc"})
			if !errors.Is(err, ErrDriveRefused) {
				t.Fatalf("err = %v, want ErrDriveRefused", err)
			}
			if errors.Is(err, fetcher.ErrCloudflareExpired) {
				t.Fatalf("err = %v still carries ErrCloudflareExpired; a Drive 403 must not read as token expiry", err)
			}
			if fetcher.Classify(err) == fetcher.KindCloudflare {
				t.Fatalf("Classify(%v) = cloudflare", err)
			}
		})
	}
}

func TestDownload_OtherFetchErrorsKeepTheirChain(t *testing.T) {
	f := &fakeFetcher{replies: []reply{{err: context.Canceled}}}
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled kept", err)
	}
	if errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v; a cancelled run is not a Drive refusal", err)
	}
}

func TestDownload_EmptyIDIsAnError(t *testing.T) {
	f := &fakeFetcher{}
	if _, err := Download(context.Background(), f, File{}); err == nil {
		t.Fatal("want an error for an empty file id")
	}
	if len(f.got) != 0 {
		t.Fatalf("GETs = %v, want none", f.got)
	}
}

// On a site whose 403 is a refusal the run's fetcher already reports
// fetcher.ErrSiteRefused; Drive still calls it ErrDriveRefused.
func TestDownload_SiteRefusedIsDriveRefused(t *testing.T) {
	f := fetcher.ForbiddenAsRefusal(&fakeFetcher{replies: []reply{{err: fetcher.ErrCloudflareExpired}}})
	_, err := Download(context.Background(), f, File{ID: "abc"})
	if !errors.Is(err, ErrDriveRefused) {
		t.Fatalf("err = %v, want ErrDriveRefused", err)
	}
}

func TestIsHost(t *testing.T) {
	for host, want := range map[string]bool{
		"drive.google.com":             true,
		"DRIVE.google.com":             true,
		"drive.usercontent.google.com": true,
		"docs.google.com":              true,
		"google.com":                   false,
		"example.com":                  false,
	} {
		if got := IsHost(host); got != want {
			t.Errorf("IsHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestFileID_DocsHostPreview(t *testing.T) {
	got, ok := FileID("https://docs.google.com/file/d/AbC_12-x/preview")
	if !ok || got != (File{ID: "AbC_12-x"}) {
		t.Fatalf("FileID = %+v, %v; want AbC_12-x", got, ok)
	}
}
