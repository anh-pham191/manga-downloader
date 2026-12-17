package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// recordRun is called by the sync-manga / resume paths after a
// successful pipeline run so the registry learns the URL and the kind
// of site the run resolved.
func recordRun(root, name, mangaURL string, kind siteresolve.Kind) {
	reg, err := registry.Load(root)
	if err != nil {
		fmt.Fprintln(os.Stderr, "warning: registry unreadable, not recording:", err)
		return
	}
	reg.Upsert(name, mangaURL)
	reg.SetKind(name, siteresolve.Stored(kind))
	reg.Touch(name, time.Now())
	if err := reg.Save(); err != nil {
		fmt.Fprintln(os.Stderr, "warning: could not save registry:", err)
	}
}

// recordURL is called BEFORE a sync-manga so a partial download is
// still resumable via update-all. A new entry gets the URL and the kind
// of site the run resolved. An existing entry keeps its URL, and gets
// the resolved kind only when its URL is the one the kind came from: a
// kind is never stored against a URL it was not detected from.
func recordURL(root, name, mangaURL string, kind siteresolve.Kind) {
	reg, err := registry.Load(root)
	if err != nil {
		return
	}
	e, ok := reg.Get(name)
	stored := siteresolve.Stored(kind)
	switch {
	case !ok:
		reg.Upsert(name, mangaURL)
	case e.URL != mangaURL || e.Kind == stored:
		return
	}
	reg.SetKind(name, stored)
	_ = reg.Save()
}

// openFetcher builds the fetcher a command reads the web through, from
// the cookie file. Tests replace it so they stay offline.
var openFetcher = func(cookiesPath string) (fetcher.Fetcher, error) {
	cf, err := fetcher.LoadCookieFile(cookiesPath)
	if err != nil {
		return nil, err
	}
	return fetcher.New(cf, fetcher.Options{})
}

// runRegister adds or fixes a registry entry. The kind of site is the
// one given with --kind; otherwise siteresolve.Resolve settles it: the
// stored kind when the URL is unchanged, else one GET of the page. A
// changed URL never keeps the old URL's kind.
func runRegister(args []string) int {
	fs := flag.NewFlagSet("register", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON (used to detect the kind of site)")
	kindFlag := fs.String("kind", "", "kind of site (default: detected from the page)")
	fs.Parse(args) //nolint:errcheck
	if fs.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: downloader register [--out root] [--cookies path] [--kind kind] <name> <manga-url>")
		return 2
	}
	name, u := fs.Arg(0), fs.Arg(1)
	if _, err := slugFromURL(u); err != nil {
		fmt.Fprintln(os.Stderr, "invalid url:", err)
		return 2
	}
	kind := siteresolve.Kind(*kindFlag)
	if kind != "" {
		// For only checks the kind here; no request is made.
		if _, err := siteresolve.For(kind, nil, nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
	}
	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if kind == "" {
		f, err := openFetcher(*cookiesPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				printCookieInstructions(*cookiesPath)
				return 2
			}
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		adapter, err := siteresolve.Resolve(context.Background(), f, nil, reg, name, u)
		if err != nil {
			// A 403 here already names the host and the fix
			// (siteresolve.ForbiddenBeforeKind).
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		kind = adapter.Kind
	}
	reg.Upsert(name, u)
	reg.SetKind(name, siteresolve.Stored(kind))
	if err := reg.Save(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	archivePath := filepath.Join(*out, name+".cbz")
	if _, err := os.Stat(archivePath); errors.Is(err, os.ErrNotExist) {
		fmt.Fprintf(os.Stderr, "warning: no archive %s; update-all will report no-archive until sync-manga creates it\n", archivePath)
	}
	fmt.Printf("registered %s -> %s\n", name, u)
	return 0
}

// runFinish implements `finish` (finished=true) and `unfinish`
// (finished=false): a finished series is skipped by update-all.
func runFinish(args []string, finished bool) int {
	verb := "finish"
	if !finished {
		verb = "unfinish"
	}
	fs := flag.NewFlagSet(verb, flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	fs.Parse(args) //nolint:errcheck
	if fs.NArg() != 1 {
		fmt.Fprintf(os.Stderr, "usage: downloader %s [--out root] <name>\n", verb)
		return 2
	}
	name := fs.Arg(0)
	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if !reg.SetFinished(name, finished) {
		fmt.Fprintf(os.Stderr, "%q is not registered; see `downloader list`\n", name)
		return 1
	}
	if err := reg.Save(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if finished {
		fmt.Printf("%s marked finished; update-all will skip it\n", name)
	} else {
		fmt.Printf("%s active again\n", name)
	}
	return 0
}

func runList(args []string) int {
	fs := flag.NewFlagSet("list", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	fs.Parse(args) //nolint:errcheck
	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	tw := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tFINISHED\tLAST SYNCED\tURL")
	for _, n := range reg.Names() {
		e, _ := reg.Get(n)
		last := "never"
		if !e.LastSynced.IsZero() {
			last = e.LastSynced.Local().Format("2006-01-02 15:04")
		}
		fin := ""
		if e.Finished {
			fin = "yes"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", n, fin, last, e.URL)
	}
	tw.Flush()
	return 0
}

func promptDomain(in io.Reader, out io.Writer) func(string, error) string {
	return func(oldHost string, cause error) string {
		fmt.Fprintf(out, "\nThe source host %s is unreachable:\n  %v\n", oldHost, cause)
		fmt.Fprintf(out, "This is NOT a Cloudflare/token error. If the site moved, enter the new host\n(e.g. truyenqqnew.com). Press Enter to abort: ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		return strings.TrimSpace(line)
	}
}

func formatSummary(res pipeline.UpdateAllResult) string {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tNEW\tMISSING IMG\tSTATUS")
	total, failed, missing, empty, finished := 0, 0, 0, 0, 0
	for _, o := range res.Outcomes {
		detail := o.Status
		if o.Err != nil && o.Status != "ok" {
			detail += ": " + o.Err.Error()
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%s\n", o.Name, o.NewChapters, o.MissingImages, detail)
		total += o.NewChapters
		missing += o.MissingImages
		empty += o.Empty
		switch o.Status {
		case "failed", "no-archive":
			failed++
		case "finished":
			finished++
		}
	}
	tw.Flush()
	if res.DomainMoved {
		fmt.Fprintf(&b, "\nregistry host rewritten to %s\n", res.NewHost)
	}
	fmt.Fprintf(&b, "\nmanga: %d  new chapters: %d  missing images: %d  empty chapters: %d  finished: %d  failed: %d\n", len(res.Outcomes), total, missing, empty, finished, failed)
	return b.String()
}

func runUpdateAll(args []string) int {
	fs := flag.NewFlagSet("update-all", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	concurrency := fs.Int("concurrency", 4, "chapters in flight")
	domain := fs.String("domain", "", "new source host to apply if the stored one is unreachable (skips the prompt)")
	verbose := fs.Bool("verbose", false, "per-manga progress to stderr")
	fs.Parse(args) //nolint:errcheck

	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(reg.Names()) == 0 {
		fmt.Fprintln(os.Stderr, "registry is empty; run `downloader discover` or `downloader register <name> <url>` first")
		return 0
	}

	cf, err := fetcher.LoadCookieFile(*cookiesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			printCookieInstructions(*cookiesPath)
			return 2
		}
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	f, err := fetcher.New(cf, fetcher.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	ctx := context.Background()
	// Probe the User-Agent against the first active entry on the source
	// site (the one the cookie is for); a registry with none must make no
	// network request here.
	if probe, ok := pipeline.FirstSourceEntry(reg); ok {
		first, _ := reg.Get(probe)
		if healed, changed, herr := f.HealUserAgent(ctx, first.URL); herr != nil {
			if errors.Is(herr, fetcher.ErrCloudflareExpired) {
				fmt.Fprintln(os.Stderr, herr)
				fmt.Fprintln(os.Stderr, forbiddenHint(herr, hostName(first.URL)))
				return 1
			}
			// A transport failure here is handled by UpdateAll's preflight; only
			// bail on non-transport errors.
			if fetcher.Classify(herr) != fetcher.KindHostUnreachable {
				fmt.Fprintln(os.Stderr, herr)
				return 1
			}
		} else if changed {
			fmt.Fprintln(os.Stderr, "user-agent drifted; healed to:", healed)
			_ = fetcher.SaveUserAgent(*cookiesPath, healed)
		}
	}

	var logger *log.Logger
	if *verbose {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	ask := promptDomain(os.Stdin, os.Stderr)
	if *domain != "" {
		d := *domain
		ask = func(string, error) string { return d }
	}

	// Site adapters' notes (chapter links numbered by position or
	// dropped) always reach stderr, with or without --verbose.
	siteLog := log.New(os.Stderr, "", log.LstdFlags)
	res, err := pipeline.UpdateAll(ctx, pipeline.UpdateAllOpts{
		Root:     *out,
		Registry: reg,
		Resolve: func(e registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.For(siteresolve.Kind(e.Kind), f, siteLog)
		},
		Fetcher:     f,
		Concurrency: *concurrency,
		Logger:      logger,
		AskDomain:   ask,
	})
	fmt.Print(formatSummary(res))
	switch {
	case err == nil:
		for _, o := range res.Outcomes {
			if o.Status == "failed" || o.Status == "no-archive" {
				return 1
			}
		}
		return 0
	case errors.Is(err, fetcher.ErrCloudflareExpired):
		// Only a source entry's 403 stops the run (pipeline.abortsRun).
		fmt.Fprintln(os.Stderr, err)
		if probe, ok := pipeline.FirstSourceEntry(reg); ok {
			e, _ := reg.Get(probe)
			fmt.Fprintln(os.Stderr, forbiddenHint(err, hostName(e.URL)))
		}
		return 1
	case errors.Is(err, pipeline.ErrDomainMoved):
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, "→ re-run with --domain <newhost> once you know the new address")
		return 1
	default:
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
}

// archiveNames returns the name (file name without ".cbz") of every
// archive directly under root, sorted. A missing root has no archives.
func archiveNames(root string) ([]string, error) {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, de := range entries {
		if de.IsDir() || !strings.HasSuffix(de.Name(), ".cbz") {
			continue
		}
		names = append(names, strings.TrimSuffix(de.Name(), ".cbz"))
	}
	sort.Strings(names)
	return names, nil
}

func runDiscover(args []string) int {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	base := fs.String("site", "https://truyenqqko.com/", "any URL on the source site (used to derive the host)")
	fs.Parse(args) //nolint:errcheck

	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	names, err := archiveNames(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var missing []string
	for _, name := range names {
		if _, ok := reg.Get(name); !ok {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		fmt.Println("every archive is already registered")
		return 0
	}

	cf, err := fetcher.LoadCookieFile(*cookiesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			printCookieInstructions(*cookiesPath)
			return 2
		}
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	f, err := fetcher.New(cf, fetcher.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	// Search exists only on the original source site.
	source, err := siteresolve.For(siteresolve.KindSource, f, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	s := source.Site
	ctx := context.Background()
	var none []string
	for _, name := range missing {
		hits, err := s.Search(ctx, *base, name)
		if err != nil {
			if errors.Is(err, fetcher.ErrCloudflareExpired) {
				fmt.Fprintln(os.Stderr, err)
				fmt.Fprintln(os.Stderr, forbiddenHint(err, hostName(*base)))
				return 1
			}
			fmt.Fprintf(os.Stderr, "%s: search failed: %v\n", name, err)
			none = append(none, name)
			continue
		}
		if len(hits) == 0 {
			none = append(none, name)
			continue
		}
		fmt.Printf("\n%s\n", name)
		for i, h := range hits {
			if i == 3 {
				break
			}
			fmt.Printf("  %d. %s\n     %s\n", i+1, h.Title, h.URL)
		}
	}
	if len(none) > 0 {
		fmt.Println("\nno search hits (paste a URL with `downloader register \"<name>\" <url>`):")
		for _, n := range none {
			fmt.Println("  " + n)
		}
	}
	fmt.Println("\nconfirm with: downloader register \"<name>\" <url>")
	return 0
}
