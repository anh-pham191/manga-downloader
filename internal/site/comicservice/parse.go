package comicservice

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/text/unicode/norm"

	"github.com/anhpham/downloader/internal/site"
)

// pageAltMarker is in the alt text of every page image ("image no.")
// and of nothing else in the reading area, such as the site's banner.
const pageAltMarker = "ảnh số"

// listEntry is one chapter in the service's reply. Fields whose type
// the site has not kept steady are raw, so one odd value cannot fail
// the whole list.
type listEntry struct {
	ChapterID   json.RawMessage `json:"chapter_id"`
	ChapterName string          `json:"chapter_name"`
	ChapterNum  json.RawMessage `json:"chapter_num"`
	ImageNum    json.RawMessage `json:"image_num"`
}

// ParseChapterList reads the chapter-list service's JSON reply. It
// returns the chapters in ascending order and each chapter URL's listed
// image count. Logger, when not nil, gets a line for each chapter
// numbered by position or skipped.
//
// chapter_num is canonicalised when it is a number or a numeric string
// (`12.50` is chapter "12.5"), while the chapter URL keeps the value as
// the site wrote it. A text number is numbered by position, like a
// numberless Madara slug. An entry with no number at all has no URL and
// is skipped. When two chapters share a number the first, which is the
// newest because the list is newest first, wins.
func ParseChapterList(body []byte, mangaURL string, logger *log.Logger) ([]site.Chapter, map[string]int, error) {
	logf := func(format string, args ...any) {
		if logger != nil {
			logger.Printf(format, args...)
		}
	}
	var reply struct {
		Data []listEntry `json:"data"`
	}
	if err := json.Unmarshal(body, &reply); err != nil {
		return nil, nil, fmt.Errorf("parse chapter list for %s: %w", mangaURL, err)
	}
	slug, err := Slug(mangaURL)
	if err != nil {
		return nil, nil, err
	}
	u, _ := url.Parse(mangaURL) // Slug has parsed it already
	prefix := u.Scheme + "://" + u.Host + "/truyen-tranh/" + slug + "/chuong-"

	var (
		listed  []site.Numbered // list order: newest first
		titles  = map[string]string{}
		counts  = map[string]int{}
		seenURL = map[string]bool{}
	)
	for _, e := range reply.Data {
		raw, number, ok := chapterNumber(e.ChapterNum)
		if raw == "" {
			logf("skipped chapter %q (id %s): the chapter list gives no chapter number to build its URL from", e.ChapterName, bytes.TrimSpace(e.ChapterID))
			continue
		}
		chURL := prefix + url.PathEscape(raw)
		if seenURL[chURL] {
			logf("skipped chapter %s: listed twice", chURL)
			continue
		}
		seenURL[chURL] = true
		listed = append(listed, site.Numbered{URL: chURL, Number: number, HasNumber: ok})
		titles[chURL] = strings.Join(strings.Fields(e.ChapterName), " ")
		if n, ok := imageCount(e.ImageNum); ok {
			counts[chURL] = n
		}
	}

	for _, n := range site.NumberByPosition(listed) {
		logf("%s", n)
	}

	var chapters []site.Chapter
	pages := map[string]int{}
	byNumber := map[string]string{} // number -> URL that took it
	for _, c := range listed {
		// Two chapters with one number would share a folder, and two
		// tasks writing one folder at once corrupt it.
		if prev, taken := byNumber[c.Number]; taken {
			logf("skipped chapter %s: number %s is already taken by %s", c.URL, c.Number, prev)
			continue
		}
		byNumber[c.Number] = c.URL
		chapters = append(chapters, site.Chapter{Number: c.Number, Title: titles[c.URL], URL: c.URL})
		if n, ok := counts[c.URL]; ok {
			pages[c.URL] = n
		}
	}

	sort.SliceStable(chapters, func(i, j int) bool {
		return chapterLess(chapters[i].Number, chapters[j].Number)
	})
	if len(chapters) == 0 {
		return nil, nil, fmt.Errorf("the chapter list for %s holds no chapters", mangaURL)
	}
	return chapters, pages, nil
}

// chapterNumber reads a chapter_num value. raw is the value as the site
// wrote it, for the chapter URL, and is "" when there is none (null, an
// empty string, or a value of another JSON type). number is the
// canonical decimal form, and ok is false when raw is text, not a
// number.
func chapterNumber(v json.RawMessage) (raw, number string, ok bool) {
	v = bytes.TrimSpace(v)
	if len(v) == 0 {
		return "", "", false
	}
	switch v[0] {
	case '"':
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			return "", "", false
		}
		raw = strings.TrimSpace(s)
	case '-', '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		raw = string(v)
	default: // null, true, false, an object or an array
		return "", "", false
	}
	if raw == "" {
		return "", "", false
	}
	f, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsInf(f, 0) || math.IsNaN(f) {
		return raw, "", false
	}
	return raw, strconv.FormatFloat(f, 'f', -1, 64), true
}

// imageCount reads an image_num value written as a number or a numeric
// string.
func imageCount(v json.RawMessage) (int, bool) {
	s := strings.Trim(string(bytes.TrimSpace(v)), `"`)
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0
}

// ParseChapterImages reads a chapter page's `div.reading-detail`. The
// pages are the images whose alt text holds "ảnh số", compared in NFC
// because pages differ in how they encode Vietnamese marks; this leaves
// out the site's banner. A page's URL is the first usable of
// `data-src`, `data-sv1` and `src`: `src` holds a placeholder until the
// lazy loader swaps it. Every image is fetched with the page host as
// Referer, because the image CDN refuses requests without it.
//
// A reading area with no page images is a chapter the site has not
// filled in yet: site.ErrEmptyChapter. A page with no reading area, page
// images with no usable URL, or images carrying the CDN mirror attributes
// (`data-sv1`/`data-sv2`) without the page alt text is an error naming
// the chapter, so a change to the site's markup never reads as empty
// chapters (PLAN.md hazard H8: never succeed with zero images).
func ParseChapterImages(html []byte, chapterURL string) ([]site.ImageRef, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(html))
	if err != nil {
		return nil, fmt.Errorf("parse chapter html: %w", err)
	}
	base, err := url.Parse(chapterURL)
	if err != nil {
		return nil, fmt.Errorf("parse chapter url: %w", err)
	}
	referer := base.Scheme + "://" + base.Host + "/"

	content := doc.Find("div.reading-detail")
	if content.Length() == 0 {
		return nil, fmt.Errorf("no reading area found at %s — selectors may need updating", chapterURL)
	}

	var (
		refs     []site.ImageRef
		seen     = map[string]bool{}
		pages    int
		unmarked int
	)
	content.Find("img").Each(func(_ int, s *goquery.Selection) {
		alt, _ := s.Attr("alt")
		if !strings.Contains(norm.NFC.String(alt), pageAltMarker) {
			if _, sv1 := s.Attr("data-sv1"); sv1 {
				unmarked++
			} else if _, sv2 := s.Attr("data-sv2"); sv2 {
				unmarked++
			}
			return
		}
		pages++
		raw := imageURL(s)
		if raw == "" {
			return
		}
		ref, err := url.Parse(raw)
		if err != nil {
			return
		}
		abs := base.ResolveReference(ref).String()
		if seen[abs] {
			return
		}
		seen[abs] = true
		refs = append(refs, site.ImageRef{URL: abs, Referer: referer})
	})

	switch {
	case len(refs) > 0:
		return refs, nil
	case pages == 0 && unmarked > 0:
		return nil, fmt.Errorf("chapter %s has %d page images without the page alt text — selectors may need updating", chapterURL, unmarked)
	case pages == 0:
		return nil, fmt.Errorf("no page images at %s: %w", chapterURL, site.ErrEmptyChapter)
	default:
		return nil, fmt.Errorf("chapter %s has %d page image tags but no usable image URL — selectors may need updating", chapterURL, pages)
	}
}

// imageURL returns the first of an image's data-src, data-sv1 and src
// that is set, trimmed, and not a `data:` URI.
func imageURL(s *goquery.Selection) string {
	for _, attr := range []string{"data-src", "data-sv1", "src"} {
		v, _ := s.Attr(attr)
		v = strings.TrimSpace(v)
		if v != "" && !strings.HasPrefix(v, "data:") {
			return v
		}
	}
	return ""
}

// chapterLess orders chapter numbers numerically ("2" < "10" < "10.5").
func chapterLess(a, b string) bool {
	af, aerr := strconv.ParseFloat(a, 64)
	bf, berr := strconv.ParseFloat(b, 64)
	if aerr == nil && berr == nil {
		return af < bf
	}
	return a < b
}
