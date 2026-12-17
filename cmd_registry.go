package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/anhpham/downloader/internal/fetcher"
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

// sourceSiteURL is the URL of the first registered entry on the
// original source site, finished or not, or "" when there is none.
func sourceSiteURL(reg *registry.Registry) string {
	for _, n := range reg.Names() {
		if e, _ := reg.Get(n); siteresolve.IsSource(siteresolve.Kind(e.Kind)) {
			return e.URL
		}
	}
	return ""
}

func runDiscover(args []string) int {
	fs := flag.NewFlagSet("discover", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	base := fs.String("site", "", "any URL on the source site, e.g. https://example.com/ (default: a registered source entry's)")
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
	if *base == "" {
		*base = sourceSiteURL(reg)
		if *base == "" {
			fmt.Fprintln(os.Stderr, "no source entry is registered to search on; pass --site <any URL on the source site>")
			return 2
		}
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
