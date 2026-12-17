package pipeline

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/gofrs/flock"

	"github.com/anhpham/downloader/internal/archive"
	"github.com/anhpham/downloader/internal/comments"
	"github.com/anhpham/downloader/internal/downloader"
	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/layout"
	"github.com/anhpham/downloader/internal/pageformat"
	"github.com/anhpham/downloader/internal/site"
	"github.com/anhpham/downloader/internal/siteresolve"
)

type Opts struct {
	Mode            Mode
	MangaURL        string
	Root            string
	Name            string
	From, To        int
	Concurrency     int
	Site            site.Site
	Fetcher         fetcher.Fetcher
	Verbose         bool
	RefreshComments bool
	Logger          *log.Logger
	// NoComments is set for a site with no comments page: no chapter
	// gets a comments page and sync-comments does nothing. The zero
	// value keeps comments on.
	NoComments bool
	// Preflight checks for any tools the site needs beyond the AVIF
	// encoder. It runs once, only when there is work. nil means none.
	Preflight func() error
	// Forbidden says which 403s, from the site adapter and from Fetcher,
	// are the site refusing (fetcher.ErrSiteRefused: one refused image
	// becomes a placeholder like any other miss) rather than its token
	// expiring. The zero value keeps every 403 as
	// fetcher.ErrCloudflareExpired. See forbiddenReaders.
	Forbidden siteresolve.ForbiddenPolicy
}

var (
	ErrAnotherInstance = errors.New("another downloader is running")
	ErrNoArchive       = errors.New("no archive to operate on")
)

// Result summarises one run for callers that aggregate (update-all).
type Result struct {
	NewChapters   int // Kind==Both tasks that succeeded
	Failed        int
	MissingImages int // images replaced by placeholder pages across all new chapters
	Empty         int // chapters the site lists with no pages yet; skipped, not failed
}

// Run executes one mode end-to-end.
func Run(ctx context.Context, opts Opts) error {
	_, err := RunResult(ctx, opts)
	return err
}

// RunResult is Run plus a count of what changed.
func RunResult(ctx context.Context, opts Opts) (Result, error) {
	var res Result
	opts.Site, opts.Fetcher = forbiddenReaders(opts)
	if opts.Mode == SyncComments && opts.NoComments {
		if opts.Logger != nil {
			opts.Logger.Println("this site has no comments; nothing to do")
		}
		return res, nil
	}
	cbzPath := filepath.Join(opts.Root, opts.Name+".cbz")
	lockPath := filepath.Join(opts.Root, opts.Name+".cbz.lock")
	if err := os.MkdirAll(opts.Root, 0o755); err != nil {
		return res, err
	}
	lock := flock.New(lockPath)
	got, err := lock.TryLock()
	if err != nil {
		return res, err
	}
	if !got {
		return res, ErrAnotherInstance
	}
	defer func() {
		lock.Unlock()
		os.Remove(lockPath)
	}()

	insp, err := archive.Inspect(cbzPath)
	if err != nil {
		return res, fmt.Errorf("inspect: %w", err)
	}
	if len(insp.Have) == 0 && opts.Mode != SyncManga {
		return res, ErrNoArchive
	}

	chapters, err := opts.Site.ListChapters(ctx, opts.MangaURL)
	if err != nil {
		return res, fmt.Errorf("list chapters: %w", err)
	}

	sourceWidth := layout.Width(chapters)
	archiveWidth := insp.InferredWidth()
	effectiveWidth := sourceWidth
	if archiveWidth > effectiveWidth {
		effectiveWidth = archiveWidth
	}

	// Honour --from / --to AFTER width is captured (filterRange aliases input).
	chapters = filterRange(chapters, opts.From, opts.To)

	var tasks []Task
	if archiveWidth > 0 && archiveWidth < sourceWidth {
		existing := Plan(opts.Mode, chapters, insp, archiveWidth, opts.RefreshComments)
		for _, t := range existing {
			if insp.Have[t.Folder] {
				tasks = append(tasks, t)
			}
		}
		empty := archive.Inspection{Have: map[string]bool{}, HaveComments: map[string]bool{}}
		novel := Plan(opts.Mode, chapters, empty, sourceWidth, opts.RefreshComments)
		for _, t := range novel {
			if insp.Have[layout.Folder("", t.Number, archiveWidth)] {
				continue
			}
			tasks = append(tasks, t)
		}
	} else {
		tasks = Plan(opts.Mode, chapters, insp, effectiveWidth, opts.RefreshComments)
	}
	if opts.NoComments {
		tasks = withoutRender(tasks)
	}

	if len(tasks) == 0 {
		if opts.Logger != nil {
			opts.Logger.Println("nothing to do")
		}
		return res, nil
	}

	// Fail once, before downloading any pages, rather than once per chapter.
	if err := pageformat.CheckEncoder(); err != nil {
		return res, fmt.Errorf("check encoder: %w", err)
	}
	if opts.Preflight != nil {
		if err := opts.Preflight(); err != nil {
			return res, fmt.Errorf("check tools: %w", err)
		}
	}

	scratchRoot := filepath.Join(opts.Root, "."+opts.Name+".scratch")
	if err := os.MkdirAll(scratchRoot, 0o755); err != nil {
		return res, err
	}

	// StageAndRename takes every .ok chapter in scratch, including any an
	// older binary finished but never staged, so those are converted
	// first. One that cannot be converted loses its .ok here, so
	// runTasks downloads it again if this run plans it.
	leftover, err := convertMarked(ctx, scratchRoot, opts)
	if err != nil {
		return Result{}, fmt.Errorf("convert: %w", err)
	}

	ran := runTasks(ctx, tasks, scratchRoot, opts)
	failed := ran.failures
	res.MissingImages = ran.missing + leftover
	res.Empty = len(ran.empty)
	if len(failed) > 0 && opts.Logger != nil {
		opts.Logger.Printf("warning: %d chapter task(s) failed; staging the remainder", len(failed))
		for _, f := range failed {
			opts.Logger.Printf("  %s: %v", f.Folder, f.Err)
		}
	}
	res.Failed = len(failed)
	notNew := map[string]bool{}
	for _, f := range failed {
		notNew[f.Folder] = true
	}
	for _, folder := range ran.empty {
		notNew[folder] = true
	}
	for _, t := range tasks {
		if t.Kind == Both && !notNew[t.Folder] {
			res.NewChapters++
		}
	}

	if err := archive.StageAndRename(cbzPath, scratchRoot); err != nil {
		return Result{}, fmt.Errorf("stage: %w", err)
	}

	// Always remove scratch after a successful stage — the .cbz is
	// now the source of truth. A subsequent run re-plans against
	// the archive's contents and re-fetches anything still missing
	// from a clean slate (the partial chapter dirs left behind by
	// failed attempts weren't reusable anyway: executeTask nukes
	// each chapter dir before retrying).
	if err := os.RemoveAll(scratchRoot); err != nil {
		return res, err
	}
	if len(failed) > 0 {
		return res, fmt.Errorf("%d chapter(s) failed; re-run to retry", len(failed))
	}
	return res, nil
}

// TaskFailure records a single chapter task that didn't complete.
type TaskFailure struct {
	Folder string
	Err    error
}

// taskReport is what runTasks did across every task.
type taskReport struct {
	failures []TaskFailure
	// empty holds the folders of chapters the site has no pages for
	// yet. They are skipped, not failed: no .ok, nothing staged.
	empty   []string
	missing int
}

// runTasks dispatches every task to a bounded worker pool and reports
// the failures (none on full success) and skipped empty chapters.
// Individual task errors are NEVER fatal — partial progress is
// preserved via `.ok` markers and the caller decides whether to stage
// what's done.
//
// opts.Concurrency bounds fetching only. A chapter gives up its fetch
// slot before its pages are encoded, so the next chapter downloads
// while this one encodes (pageformat bounds encoding process-wide).
// That keeps update-all inside one Cloudflare token's lifetime.
func runTasks(ctx context.Context, tasks []Task, scratchRoot string, opts Opts) taskReport {
	concurrency := opts.Concurrency
	if concurrency < 1 {
		concurrency = 1
	}
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var rep taskReport

	for _, t := range tasks {
		t := t
		if _, err := os.Stat(filepath.Join(scratchRoot, t.Folder, ".ok")); err == nil {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			var once sync.Once
			release := func() { once.Do(func() { <-sem }) }
			defer release()
			n, err := executeTask(ctx, t, scratchRoot, opts, release)
			mu.Lock()
			defer mu.Unlock()
			rep.missing += n
			switch {
			case errors.Is(err, site.ErrEmptyChapter):
				rep.empty = append(rep.empty, t.Folder)
				if opts.Logger != nil {
					opts.Logger.Printf("warning: %s has no content on the site yet; skipped", t.Folder)
				}
			case err != nil:
				rep.failures = append(rep.failures, TaskFailure{Folder: t.Folder, Err: err})
			}
		}()
	}
	wg.Wait()
	return rep
}

// executeTask downloads one chapter into the scratch dir and converts
// its pages to AVIF. fetchDone is called once nothing more will be
// fetched, before encoding starts. It returns the number of pages
// replaced by notice pages, whether the fetch failed or the bytes could
// not be encoded (the chapter still counts as complete), alongside any
// fatal error. When every image page is a notice the chapter page itself
// is broken (a CDN answering every image with HTML, say), so the task
// fails without .ok and the next run retries it. A chapter the site has
// no pages for yet returns an error wrapping site.ErrEmptyChapter and
// leaves no folder behind, so nothing is staged for it.
func executeTask(ctx context.Context, t Task, scratchRoot string, opts Opts, fetchDone func()) (int, error) {
	chDir := filepath.Join(scratchRoot, t.Folder)
	if err := os.RemoveAll(chDir); err != nil {
		return 0, err
	}
	if err := os.MkdirAll(chDir, 0o755); err != nil {
		return 0, err
	}

	var (
		missing    int
		imagePages int
	)
	if t.Kind == Both {
		ch := site.Chapter{Number: t.Number, URL: t.URL}
		miss, err := downloader.FetchChapterImages(ctx, opts.Site, ch, chDir, opts.Fetcher)
		if errors.Is(err, site.ErrEmptyChapter) {
			if rerr := os.RemoveAll(chDir); rerr != nil {
				return 0, rerr
			}
		}
		if err != nil {
			return 0, fmt.Errorf("fetch images %s: %w", t.Folder, err)
		}
		missing = len(miss)
		imagePages, err = countImagePages(chDir)
		if err != nil {
			return 0, err
		}
		if opts.Logger != nil {
			for _, m := range miss {
				opts.Logger.Printf("warning: %s image %d missing, placeholder written: %s: %v", t.Folder, m.Index, m.URL, m.Err)
			}
		}
	}

	if !opts.NoComments {
		if err := writeComments(ctx, t, chDir, opts); err != nil {
			return 0, err
		}
	}

	fetchDone()

	notices, err := convertChapter(ctx, t.Folder, chDir, opts)
	if err != nil {
		return 0, err
	}
	brokenImages := missing
	for _, name := range notices {
		if !layout.IsCommentsEntry(name) {
			brokenImages++
		}
	}
	if imagePages > 0 && brokenImages >= imagePages {
		return 0, fmt.Errorf("%s: none of its %d images is readable", t.Folder, imagePages)
	}
	missing += len(notices)

	// .ok marker LAST.
	return missing, os.WriteFile(filepath.Join(chDir, ".ok"), nil, 0o644)
}

// writeComments scrapes the chapter's comments and renders them as PNG
// under the legacy name; ConvertDir turns it into
// layout.CommentsFilename (zzz-comments.avif) with the pages. A chapter
// with no comments gets no comments page.
func writeComments(ctx context.Context, t Task, chDir string, opts Opts) error {
	cs, err := comments.Scrape(ctx, t.URL, opts.Fetcher)
	if err != nil {
		return fmt.Errorf("scrape %s: %w", t.Folder, err)
	}
	if len(cs) == 0 {
		return nil
	}
	f, err := os.Create(filepath.Join(chDir, layout.LegacyCommentsFilename))
	if err != nil {
		return err
	}
	if err := comments.Render(cs, f); err != nil {
		f.Close()
		return fmt.Errorf("render %s: %w", t.Folder, err)
	}
	return f.Close()
}

// countImagePages counts the image pages FetchChapterImages left in
// chDir, placeholders included; the comments page is written later.
func countImagePages(chDir string) (int, error) {
	entries, err := os.ReadDir(chDir)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && !strings.HasPrefix(name, ".") && !strings.HasSuffix(name, ".part") {
			n++
		}
	}
	return n, nil
}

// convertChapter turns every page in chDir into AVIF and logs the pages
// that did not convert. It returns the names of the pages that became
// notices; a page the encoder rejected keeps its original bytes and is
// only logged.
func convertChapter(ctx context.Context, folder, chDir string, opts Opts) ([]string, error) {
	skipped, err := pageformat.ConvertDir(ctx, chDir)
	if err != nil {
		return nil, fmt.Errorf("convert pages %s: %w", folder, err)
	}
	var notices []string
	for _, s := range skipped {
		if !s.Kept {
			notices = append(notices, s.Name)
		}
		if opts.Logger == nil {
			continue
		}
		if s.Kept {
			opts.Logger.Printf("warning: %s page %s kept in its original format: %v", folder, s.Name, s.Err)
		} else {
			opts.Logger.Printf("warning: %s page %s could not be converted, notice written: %v", folder, s.Name, s.Err)
		}
	}
	return notices, nil
}

// convertMarked runs convertChapter over every .ok-marked chapter in
// scratchRoot and returns how many pages became notices. A chapter whose
// contents cannot be converted (pageformat.ErrStemClash) is logged and
// its scratch folder removed, so it is downloaded again rather than
// keeping other chapters from being staged. Any other error, such as a
// filesystem failure, is returned and nothing is removed.
func convertMarked(ctx context.Context, scratchRoot string, opts Opts) (int, error) {
	entries, err := os.ReadDir(scratchRoot)
	if err != nil {
		return 0, err
	}
	total := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		chDir := filepath.Join(scratchRoot, e.Name())
		if _, err := os.Stat(filepath.Join(chDir, ".ok")); err != nil {
			continue
		}
		notices, err := convertChapter(ctx, e.Name(), chDir, opts)
		if err != nil {
			if !errors.Is(err, pageformat.ErrStemClash) {
				return 0, err
			}
			if opts.Logger != nil {
				opts.Logger.Printf("warning: leftover chapter %s could not be converted; removed so it is downloaded again: %v", e.Name(), err)
			}
			if rerr := os.RemoveAll(chDir); rerr != nil {
				return 0, fmt.Errorf("remove unconvertible chapter %s: %w", e.Name(), rerr)
			}
			continue
		}
		total += len(notices)
	}
	return total, nil
}

// forbiddenReaders wraps the run's site adapter and fetcher so a 403
// reads as opts.Forbidden says. Under ForbiddenPageHost the page domain
// is the registrable domain of the title's URL. Only the run's own reads
// are wrapped: the preflight and the User-Agent heal read through the
// raw fetcher, so a host with no token still reads as Cloudflare.
func forbiddenReaders(opts Opts) (site.Site, fetcher.Fetcher) {
	switch opts.Forbidden {
	case siteresolve.ForbiddenRefusal:
		always := func(string) bool { return true }
		return refusalSite{opts.Site, always}, fetcher.ForbiddenAsRefusal(opts.Fetcher)
	case siteresolve.ForbiddenPageHost:
		page := fetcher.DomainOf(opts.MangaURL)
		offHost := func(u string) bool { return fetcher.DomainOf(u) != page }
		return refusalSite{opts.Site, offHost}, fetcher.ForbiddenOffHost(opts.Fetcher, page)
	default:
		return opts.Site, opts.Fetcher
	}
}

// refusalSite reads a 403 from the site adapter as the site refusing
// when refuses holds for the URL the call was for.
type refusalSite struct {
	site.Site
	refuses func(url string) bool
}

func (r refusalSite) ListChapters(ctx context.Context, mangaURL string) ([]site.Chapter, error) {
	chs, err := r.Site.ListChapters(ctx, mangaURL)
	if r.refuses(mangaURL) {
		err = fetcher.AsRefusal(err, mangaURL)
	}
	return chs, err
}

func (r refusalSite) ChapterImages(ctx context.Context, c site.Chapter) ([]site.ImageRef, error) {
	refs, err := r.Site.ChapterImages(ctx, c)
	if r.refuses(c.URL) {
		err = fetcher.AsRefusal(err, c.URL)
	}
	return refs, err
}

func filterRange(in []site.Chapter, from, to int) []site.Chapter {
	if from == 0 && to == 0 {
		return in
	}
	out := make([]site.Chapter, 0, len(in))
	for _, c := range in {
		n := parseChapterNumber(c.Number)
		if from != 0 && n < float64(from) {
			continue
		}
		if to != 0 && n > float64(to) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// parseChapterNumber turns "12" → 12.0, "12.5" → 12.5, "12-5" → 12.5.
// Returns 0 (and the chapter is excluded by --from/--to filtering)
// for unparseable strings.
func parseChapterNumber(s string) float64 {
	s = strings.ReplaceAll(s, "-", ".")
	n, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return n
}
