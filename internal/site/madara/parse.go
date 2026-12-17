package madara

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"

	"github.com/anhpham/downloader/internal/gdrive"
	"github.com/anhpham/downloader/internal/site"
)

// slugNumberRE takes the number at the end of a chapter slug:
// `tap-12`, `tap-12-5`, `tap-12_5` and `tap-12.5`.
var slugNumberRE = regexp.MustCompile(`(?:^|[^0-9])([0-9]+)(?:[._-]([0-9]+))?$`)

// listedChapter is one chapter link as the list gives it.
type listedChapter struct {
	url, title, number string
	hasNumber          bool
}

// ParseChapters reads the chapter list returned by the AJAX chapters
// endpoint. It returns the chapters in ascending order, plus one
// human-readable note for each link it numbered by position or dropped.
//
// No chapter is dropped for lacking a number. The list is newest first,
// so positions are counted from the oldest: in a title with no slug
// numbers at all the chapters are "1".."N"; in a numbered title each
// numberless chapter is "0.K", so it sorts before chapter 1 and never
// takes a number a later chapter will need. Positions stay stable only
// because the site appends new chapters.
func ParseChapters(html []byte, mangaURL string) ([]site.Chapter, []string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(html)))
	if err != nil {
		return nil, nil, fmt.Errorf("parse chapter list html: %w", err)
	}
	base, err := url.Parse(mangaURL)
	if err != nil {
		return nil, nil, fmt.Errorf("parse manga url: %w", err)
	}

	var (
		listed  []listedChapter // list order: newest first
		notes   []string
		seenURL = map[string]bool{}
	)
	doc.Find("li.wp-manga-chapter > a[href]").Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		abs, err := absURL(base, href)
		if err != nil {
			notes = append(notes, fmt.Sprintf("skipped chapter link %q: %v", href, err))
			return
		}
		if seenURL[abs] {
			return
		}
		seenURL[abs] = true
		number, ok := numberFromURL(abs)
		listed = append(listed, listedChapter{
			url:       abs,
			title:     strings.Join(strings.Fields(s.Text()), " "),
			number:    number,
			hasNumber: ok,
		})
	})

	notes = append(notes, numberByPosition(listed)...)

	var chapters []site.Chapter
	byNumber := map[string]string{} // number -> URL that took it
	for _, c := range listed {
		// Two links with one number would share a folder, and two tasks
		// writing one folder at once corrupt it. The site lists newest
		// first, so the first link is the current upload.
		if prev, taken := byNumber[c.number]; taken {
			notes = append(notes, fmt.Sprintf("skipped chapter %s: number %s is already taken by %s", c.url, c.number, prev))
			continue
		}
		byNumber[c.number] = c.url
		chapters = append(chapters, site.Chapter{Number: c.number, Title: c.title, URL: c.url})
	}

	sort.SliceStable(chapters, func(i, j int) bool {
		return chapterLess(chapters[i].Number, chapters[j].Number)
	})
	if len(chapters) == 0 {
		return nil, notes, fmt.Errorf("no chapters found for %s — selectors may need updating", mangaURL)
	}
	return chapters, notes, nil
}

// numberByPosition gives every numberless chapter in listed (newest
// first) its position number, counted from the oldest, and returns a
// note for each: "K" when no chapter has a slug number, "0.K" when
// some do. A "0.K" a slug already holds (chapter 0.5, say) is passed
// over, so the two never clash and neither chapter is dropped.
func numberByPosition(listed []listedChapter) []string {
	taken := map[string]bool{}
	for _, c := range listed {
		if c.hasNumber {
			taken[c.number] = true
		}
	}
	anyNumbered := len(taken) > 0
	var notes []string
	k := 0
	for i := len(listed) - 1; i >= 0; i-- {
		if listed[i].hasNumber {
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
		listed[i].number = number
		notes = append(notes, fmt.Sprintf("numbered by position: %s -> %s", listed[i].url, number))
	}
	return notes
}

// ParseChapterImages reads a chapter page's `div.reading-content`. A
// Google Drive iframe gives one KindPDF ref per iframe. Otherwise the
// theme's `img.wp-manga-chapter-img` tags are the pages; a page with
// none of those (some sites wrap plain images in `div.page-box`) takes
// every `<img>` in the reading content instead, in document order.
// Drive iframes alongside theme page images, or a page with no
// `div.reading-content` at all, are an error rather than a guess
// (PLAN.md hazard H8: never succeed with zero images). Reading content
// with no `<img>` and no `<iframe>` at all is a chapter the site has not
// filled in yet: site.ErrEmptyChapter. Tags that give no usable page
// (an unread lazy-load attribute, a non-Drive embed) are an error, so
// a chapter the selectors miss is never skipped as empty.
func ParseChapterImages(html []byte, chapterURL string) ([]site.ImageRef, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(html)))
	if err != nil {
		return nil, fmt.Errorf("parse chapter html: %w", err)
	}
	base, err := url.Parse(chapterURL)
	if err != nil {
		return nil, fmt.Errorf("parse chapter url: %w", err)
	}
	content := doc.Find("div.reading-content")
	if content.Length() == 0 {
		return nil, fmt.Errorf("no reading content found at %s — selectors may need updating", chapterURL)
	}

	iframes := content.Find("iframe")
	var pdfs []site.ImageRef
	iframes.Each(func(_ int, s *goquery.Selection) {
		if abs := driveURL(s, base); abs != "" {
			pdfs = append(pdfs, site.ImageRef{URL: abs, Referer: chapterURL, Kind: site.KindPDF})
		}
	})

	imgs := content.Find("img")
	images := pageImages(content.Find("img.wp-manga-chapter-img"), base, chapterURL)
	if len(pdfs) == 0 && len(images) == 0 {
		images = pageImages(imgs, base, chapterURL)
	}

	switch {
	case len(pdfs) > 0 && len(images) > 0:
		return nil, fmt.Errorf("chapter %s holds both a Drive file and page images — selectors may need updating", chapterURL)
	case len(pdfs) > 0:
		return pdfs, nil
	case len(images) > 0:
		return images, nil
	case imgs.Length() == 0 && iframes.Length() == 0:
		return nil, fmt.Errorf("no Drive file or page images at %s: %w", chapterURL, site.ErrEmptyChapter)
	default:
		return nil, fmt.Errorf("chapter %s has %d image and %d iframe tags but no Drive file or page image URL — selectors may need updating", chapterURL, imgs.Length(), iframes.Length())
	}
}

// pageImages gives one image ref per selected <img> with a usable URL,
// resolved against base, skipping repeats of a URL already taken.
func pageImages(imgs *goquery.Selection, base *url.URL, chapterURL string) []site.ImageRef {
	var refs []site.ImageRef
	seen := map[string]bool{}
	imgs.Each(func(_ int, s *goquery.Selection) {
		raw := imageURL(s)
		if raw == "" {
			return
		}
		abs, err := absURL(base, raw)
		if err != nil || seen[abs] {
			return
		}
		seen[abs] = true
		refs = append(refs, site.ImageRef{URL: abs, Referer: chapterURL})
	})
	return refs
}

// numberFromURL reads the chapter number from the last path segment
// of a chapter URL, ignoring the query, fragment and trailing slash
// (chapter links often carry `?style=list`). It returns the dotted
// form layout expects: `tap-12-5` and `tap-12_5` give "12.5", `tap-007`
// gives "7".
func numberFromURL(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	slug := path.Base(strings.TrimRight(u.Path, "/"))
	m := slugNumberRE.FindStringSubmatch(slug)
	if m == nil {
		return "", false
	}
	whole, err := strconv.Atoi(m[1])
	if err != nil {
		return "", false
	}
	number := strconv.Itoa(whole)
	if m[2] != "" {
		number += "." + m[2]
	}
	return number, true
}

// imageURL prefers the lazy-load attributes: `src` often holds a
// placeholder until the page's script swaps it. A srcset gives its first
// candidate.
func imageURL(s *goquery.Selection) string {
	return lazyURL(s, "data-src", "data-lazy-src", "data-original", "data-srcset", "src", "srcset")
}

// driveURL returns the absolute URL of the first of an iframe's
// data-lazy-src, data-src and src that is on a Drive host, or "". Each
// is checked, so a non-Drive URL in one (a player, an ad) never hides a
// Drive file in another.
func driveURL(s *goquery.Selection, base *url.URL) string {
	for _, attr := range []string{"data-lazy-src", "data-src", "src"} {
		raw := lazyURL(s, attr)
		if raw == "" {
			continue
		}
		abs, err := absURL(base, raw)
		if err != nil {
			continue
		}
		if u, err := url.Parse(abs); err == nil && gdrive.IsHost(u.Hostname()) {
			return abs
		}
	}
	return ""
}

// lazyURL returns the first usable URL among attrs, in order: trimmed,
// not a `data:` URI and not `about:blank`. A srcset attribute gives the
// URL of its first candidate.
func lazyURL(s *goquery.Selection, attrs ...string) string {
	for _, attr := range attrs {
		v, ok := s.Attr(attr)
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if strings.HasSuffix(attr, "srcset") {
			first, _, _ := strings.Cut(v, ",")
			if f := strings.Fields(first); len(f) > 0 {
				v = f[0]
			} else {
				v = ""
			}
		}
		if v == "" || strings.HasPrefix(v, "data:") || strings.EqualFold(v, "about:blank") {
			continue
		}
		return v
	}
	return ""
}

// absURL resolves ref against base and drops the fragment, which only
// scrolls the page and would make one chapter look like two.
func absURL(base *url.URL, ref string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(ref))
	if err != nil {
		return "", err
	}
	abs := base.ResolveReference(u)
	abs.Fragment = ""
	abs.RawFragment = ""
	return abs.String(), nil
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
