// Package gdrive downloads a publicly shared Google Drive file through
// a fetcher.Fetcher, including Drive's virus-scan confirmation step for
// large files.
package gdrive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/anhpham/downloader/internal/fetcher"
)

// ErrDriveRefused means Drive answered but did not hand over the file:
// a quota, permission or not-found page, or a 403. It is a failure of
// the one file, never a reason to stop a whole run.
var ErrDriveRefused = errors.New("google drive refused the download")

// File names one Drive file. ResourceKey is set only for older shared
// files whose links carry one; Drive refuses them without it.
type File struct {
	ID          string
	ResourceKey string
}

const (
	downloadURL = "https://drive.google.com/uc"
	// pdfSniffLen is how far into the body the %PDF marker may sit;
	// readers accept a few leading bytes before the header.
	pdfSniffLen = 1024
	maxReason   = 80
)

// driveHosts are the hosts FileID accepts links from and Download
// follows a confirmation form to. Site adapters ask IsHost, so a
// chapter embedding a file on any of them is read as a Drive PDF.
var driveHosts = map[string]bool{
	"drive.google.com":             true,
	"drive.usercontent.google.com": true,
	"docs.google.com":              true,
}

// IsHost reports whether host (no port, any case) serves Drive files.
func IsHost(host string) bool {
	return driveHosts[strings.ToLower(host)]
}

// FileID reads the file id (and resource key, if any) from a Drive
// link: /file/d/<ID>/… or ?id=<ID>. It reports false for links that are
// not on a Drive host or carry no id.
func FileID(raw string) (File, bool) {
	u, err := url.Parse(raw)
	if err != nil || !IsHost(u.Hostname()) {
		return File{}, false
	}
	q := u.Query()
	f := File{ResourceKey: q.Get("resourcekey")}
	if rest, ok := strings.CutPrefix(u.Path, "/file/d/"); ok {
		f.ID, _, _ = strings.Cut(rest, "/")
	} else {
		f.ID = q.Get("id")
	}
	if f.ID == "" {
		return File{}, false
	}
	return f, true
}

// Download fetches the file's bytes. It expects a PDF: any other answer
// from Drive is ErrDriveRefused, with the page title as the reason.
func Download(ctx context.Context, f fetcher.Fetcher, file File) ([]byte, error) {
	if file.ID == "" {
		return nil, errors.New("gdrive: empty file id")
	}
	q := url.Values{"export": {"download"}, "id": {file.ID}}
	if file.ResourceKey != "" {
		q.Set("resourcekey", file.ResourceKey)
	}
	first := downloadURL + "?" + q.Encode()
	body, err := get(ctx, f, file.ID, first)
	if err != nil {
		return nil, err
	}
	if isPDF(body) {
		return body, nil
	}

	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, refused(file.ID, "unreadable answer")
	}
	confirm, ok, err := confirmURL(doc, first, file.ResourceKey)
	if err != nil {
		return nil, refused(file.ID, err.Error())
	}
	if !ok {
		return nil, refused(file.ID, reason(doc))
	}
	body, err = get(ctx, f, file.ID, confirm)
	if err != nil {
		return nil, err
	}
	if isPDF(body) {
		return body, nil
	}
	doc, err = goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		return nil, refused(file.ID, "unreadable answer after confirmation")
	}
	return nil, refused(file.ID, reason(doc))
}

// get performs one GET. The fetcher reports every 403 as a Cloudflare
// expiry, or as fetcher.ErrSiteRefused when the run's policy reads it
// as a refusal (fetcher.ForbiddenAsRefusal, fetcher.ForbiddenOffHost);
// from Drive either is a refusal, so the
// error is replaced, not wrapped, and callers never read it as token
// expiry.
func get(ctx context.Context, f fetcher.Fetcher, id, u string) ([]byte, error) {
	resp, err := f.Get(ctx, fetcher.Request{URL: u})
	if errors.Is(err, fetcher.ErrCloudflareExpired) || errors.Is(err, fetcher.ErrSiteRefused) {
		return nil, refused(id, "HTTP 403")
	}
	if err != nil {
		return nil, fmt.Errorf("gdrive %s: %w", id, err)
	}
	return resp.Body, nil
}

// confirmURL builds the request the virus-scan warning's form would
// submit. It reports false when the page holds no such form, and an
// error when the form points off Drive.
func confirmURL(doc *goquery.Document, base, resourceKey string) (string, bool, error) {
	form := doc.Find("form#download-form").First()
	if form.Length() == 0 {
		form = doc.Find(`form:has(input[name="confirm"])`).First()
	}
	if form.Length() == 0 {
		return "", false, nil
	}
	baseURL, err := url.Parse(base)
	if err != nil {
		return "", false, err
	}
	action, err := url.Parse(form.AttrOr("action", ""))
	if err != nil {
		return "", false, errors.New("confirmation form has a bad action")
	}
	target := baseURL.ResolveReference(action)
	if target.Scheme != "https" || !IsHost(target.Hostname()) {
		return "", false, fmt.Errorf("confirmation form points off Drive (%s)", target.Hostname())
	}
	q := target.Query()
	form.Find(`input[type="hidden"][name]`).Each(func(_ int, in *goquery.Selection) {
		q.Set(in.AttrOr("name", ""), in.AttrOr("value", ""))
	})
	if resourceKey != "" && q.Get("resourcekey") == "" {
		q.Set("resourcekey", resourceKey)
	}
	target.RawQuery = q.Encode()
	target.Fragment = ""
	return target.String(), true, nil
}

func isPDF(body []byte) bool {
	return bytes.Contains(body[:min(len(body), pdfSniffLen)], []byte("%PDF-"))
}

// reason is the page title, trimmed to a short single line.
func reason(doc *goquery.Document) string {
	t := strings.Join(strings.Fields(doc.Find("title").First().Text()), " ")
	if t == "" {
		return "not a PDF"
	}
	if r := []rune(t); len(r) > maxReason {
		t = string(r[:maxReason]) + "…"
	}
	return t
}

func refused(id, why string) error {
	return fmt.Errorf("%w: file %s: %s", ErrDriveRefused, id, why)
}
