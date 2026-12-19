package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "register":
		os.Exit(runRegister(os.Args[2:]))
	case "list":
		os.Exit(runList(os.Args[2:]))
	case "update-all":
		os.Exit(runUpdateAll(os.Args[2:]))
	case "discover":
		os.Exit(runDiscover(os.Args[2:]))
	case "finish":
		os.Exit(runFinish(os.Args[2:], true))
	case "unfinish":
		os.Exit(runFinish(os.Args[2:], false))
	case "set-token":
		os.Exit(runSetToken(os.Args[2:]))
	case "translate":
		os.Exit(runTranslate(os.Args[2:]))
	case "translate-pack":
		os.Exit(runTranslatePack(os.Args[2:]))
	}
	mode, ok := parseMode(os.Args[1])
	if !ok {
		usage()
		os.Exit(2)
	}

	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	concurrency := fs.Int("concurrency", 4, "chapters in flight")
	from := fs.Int("from", 0, "first chapter number (0 = no lower bound)")
	to := fs.Int("to", 0, "last chapter number (0 = no upper bound)")
	verbose := fs.Bool("verbose", false, "per-chapter progress to stderr")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	name := fs.String("name", "", "archive name (defaults to URL slug)")
	refreshComments := fs.Bool("refresh-comments", false, "re-scrape & replace comments on already-archived chapters (sync-comments only)")
	fs.Usage = usage
	fs.Parse(os.Args[2:]) //nolint:errcheck // ExitOnError handles errors

	if fs.NArg() != 1 {
		usage()
		os.Exit(2)
	}
	mangaURL := fs.Arg(0)

	if *refreshComments && mode != pipeline.SyncComments {
		fmt.Fprintln(os.Stderr, "warning: --refresh-comments only applies to `sync-comments`; ignoring it for this mode")
	}

	slug, err := slugFromURL(mangaURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, "invalid url:", err)
		os.Exit(2)
	}
	if *name != "" {
		slug = *name
	}

	cf, err := fetcher.LoadCookieFile(*cookiesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			printCookieInstructions(*cookiesPath)
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	f, err := fetcher.New(cf, fetcher.Options{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}

	// The registry settles the kind of site when it holds this name with
	// this URL; otherwise the page is fetched once to detect it.
	reg, rerr := registry.Load(*out)
	if rerr != nil {
		fmt.Fprintln(os.Stderr, "warning: registry unreadable, detecting the kind of site from the page:", rerr)
		reg = nil
	}

	logger := log.New(os.Stderr, "", 0)
	adapter, ok := resolveAdapter(context.Background(), os.Stderr, f, f.HealUserAgent, *cookiesPath, reg, logger, slug, mangaURL)
	if !ok {
		os.Exit(1)
	}

	if mode == pipeline.SyncManga {
		recordURL(*out, slug, mangaURL, adapter.Kind)
	}

	err = pipeline.Run(context.Background(), pipeline.Opts{
		Mode:            mode,
		MangaURL:        mangaURL,
		Root:            *out,
		Name:            slug,
		From:            *from,
		To:              *to,
		Concurrency:     *concurrency,
		Site:            adapter.Site,
		Fetcher:         f,
		Verbose:         *verbose,
		RefreshComments: *refreshComments,
		Logger:          logger,
		NoComments:      adapter.NoComments,
		Preflight:       adapter.Preflight,
		Forbidden:       adapter.Forbidden,
	})
	switch {
	case err == nil:
		if mode == pipeline.SyncManga || mode == pipeline.Resume {
			recordRun(*out, slug, mangaURL, adapter.Kind)
		}
		return
	case errors.Is(err, pipeline.ErrAnotherInstance):
		fmt.Fprintln(os.Stderr, "another downloader is running for", slug)
		os.Exit(2)
	case errors.Is(err, pipeline.ErrNoArchive):
		fmt.Fprintln(os.Stderr,
			"no archive at", *out+"/"+slug+".cbz",
			"— run `downloader sync-manga` first")
		os.Exit(0)
	case forbiddenHint(err, hostName(mangaURL)) != "":
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, forbiddenHint(err, hostName(mangaURL)))
		os.Exit(1)
	default:
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// healFunc probes probeURL with User-Agent candidates and returns the
// one that works, and whether it differs from the stored one.
type healFunc func(ctx context.Context, probeURL string) (string, bool, error)

// resolveAdapter readies a sync run: it heals the User-Agent when the
// run may read through the cookie, then resolves the adapter. On
// failure it writes the error and what to do about it to w, and returns
// false.
//
// cf_clearance is bound to the UA of the browser that solved the
// challenge, and that browser drifts ahead of whatever was last pasted
// into cookies.json every time Chrome updates. Healing first repairs
// the drift silently instead of failing the run with a 403. A manga the
// registry knows to be on a kind that uses no cookie is not probed. A
// 403 before the kind is known could be any Cloudflare site's token, so
// it names the host (siteresolve.ForbiddenBeforeKind).
func resolveAdapter(ctx context.Context, w io.Writer, f fetcher.Fetcher, heal healFunc, cookiesPath string, reg *registry.Registry, logger *log.Logger, name, mangaURL string) (siteresolve.Adapter, bool) {
	kind, known := siteresolve.Known(reg, name, mangaURL)
	if !known || usesCookie(kind) {
		healed, changed, err := heal(ctx, mangaURL)
		switch {
		case err != nil && !known && errors.Is(err, fetcher.ErrCloudflareExpired):
			fmt.Fprintln(w, siteresolve.ForbiddenBeforeKind(mangaURL, err))
			return siteresolve.Adapter{}, false
		case err != nil:
			fmt.Fprintln(w, err)
			if h := forbiddenHint(err, hostName(mangaURL)); h != "" {
				fmt.Fprintln(w, h)
			}
			return siteresolve.Adapter{}, false
		case changed:
			fmt.Fprintln(w, "user-agent drifted; healed to:", healed)
			if serr := fetcher.SaveUserAgent(cookiesPath, healed); serr != nil {
				fmt.Fprintln(w, "warning: could not persist healed user-agent:", serr)
			}
		}
	}
	adapter, err := siteresolve.Resolve(ctx, f, logger, reg, name, mangaURL)
	if err != nil {
		// A 403 here is on a page whose kind is not known, and the
		// error already names the host and the fix.
		fmt.Fprintln(w, err)
		if !errors.Is(err, fetcher.ErrCloudflareExpired) {
			if h := forbiddenHint(err, hostName(mangaURL)); h != "" {
				fmt.Fprintln(w, h)
			}
		}
		return siteresolve.Adapter{}, false
	}
	return adapter, true
}

// forbiddenHint tells the user what to do about a 403 from host, or
// returns "" for any other error. Token expiry names the host whose
// token to set; a refusal (fetcher.ErrSiteRefused) is one no token
// fixes.
func forbiddenHint(err error, host string) string {
	switch {
	case errors.Is(err, fetcher.ErrCloudflareExpired):
		return fmt.Sprintf("%s: token expired or missing — run \"downloader set-token %s <value>\"", host, host)
	case errors.Is(err, fetcher.ErrSiteRefused):
		return "→ the site refused the request (HTTP 403); a new cf_clearance will not help. Check the URL in a browser, or try again later."
	default:
		return ""
	}
}

// usesCookie reports whether kind's pages need a cf_clearance cookie,
// and so a User-Agent that matches it: every kind whose 403 is not
// always a refusal. An unknown kind is probed; its run fails later.
func usesCookie(kind siteresolve.Kind) bool {
	a, err := siteresolve.For(kind, nil, nil)
	return err != nil || a.Forbidden != siteresolve.ForbiddenRefusal
}

// hostName is rawURL's host name, or rawURL itself when it has none.
func hostName(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	return rawURL
}

func parseMode(s string) (pipeline.Mode, bool) {
	switch s {
	case "sync-comments":
		return pipeline.SyncComments, true
	case "resume":
		return pipeline.Resume, true
	case "sync-manga":
		return pipeline.SyncManga, true
	}
	return 0, false
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  downloader sync-manga    [flags] <manga-url>   download new chapters + comments + backfill missing comments
  downloader resume        [flags] <manga-url>   download new chapters + comments (no backfill)
  downloader sync-comments [flags] <manga-url>   backfill comments on existing archive (no new chapters; add --refresh-comments to re-scrape ALL chapters)
  downloader update-all    [--kind k[,k]] [--domain host] [flags]
                                                 pull new chapters for every registered manga (uses resume)
  downloader discover      [flags]               propose source URLs for archives missing from the registry
  downloader register      [--kind kind] <name> <manga-url>   add/fix a registry entry (kind: detected from the page unless given)
  downloader list                                show registered manga
  downloader finish        <name>                mark a series finished (update-all skips it)
  downloader unfinish      <name>                clear the finished mark
  downloader set-token     [--out root] [--cookies path] (<host> | --kind kind) <value>
                                                 set a site's cf_clearance (--kind: the one host registered with that kind)
  downloader translate      --name <title> --pages <dir> [--work dir] [--from N] [--to N] [--concurrency 2] [--model M]
                                                 translate English chapter pages and letter them (macOS; needs claude)
  downloader translate-pack --name <title> [--out root] [--work dir] [--from N] [--to N]
                                                 add reviewed, ready chapters to <out>/<title>.cbz

flags:
  --out string           root directory (default: ~/Documents/Manga)
  --name string          archive name (default: URL slug)
  --concurrency int      chapters in flight (default 4)
  --from int             first chapter
  --to int               last chapter
  --cookies string       path to cookie JSON
  --verbose              per-chapter progress
  --refresh-comments     re-scrape & replace comments on all archived chapters (sync-comments only)
  --kind string          (update-all) only these kinds of site, comma-separated: source, madara, comicservice
  --domain string        (update-all) new host for the one --kind's unreachable host; needs exactly one --kind
  --site string          (discover) any URL on the source site, e.g. https://example.com/ (default: a registered source entry's)`)
}

func defaultOutDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Documents", "Manga")
	}
	return "./downloads"
}

func defaultCookiesPath() string {
	cfg, err := os.UserConfigDir()
	if err != nil {
		return "./cookies.json"
	}
	return filepath.Join(cfg, "downloader", "cookies.json")
}

// slugFromURL takes the last non-empty path segment as the manga slug.
func slugFromURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", err
	}
	if u.Host == "" {
		return "", fmt.Errorf("missing host in %q", raw)
	}
	clean := strings.Trim(u.Path, "/")
	if clean == "" {
		return "", fmt.Errorf("missing path in %q", raw)
	}
	return path.Base(clean), nil
}

func printCookieInstructions(p string) {
	fmt.Fprintf(os.Stderr, `No cookie file at %s.

To create one:

  1. Open the manga URL in your normal browser.
  2. Solve the "Verify you are human" checkbox if it appears.
  3. Open DevTools (Cmd+Opt+I).
     • Application → Storage → Cookies → the source site
       Copy the value of "cf_clearance".
     • Network tab → click any request → Headers → "User-Agent".
  4. Save them as JSON at the path above:

  {
    "user_agent": "Mozilla/5.0 …(paste exactly)…",
    "cookies": [
      { "name": "cf_clearance", "value": "…(paste)…", "domain": ".example.com" }
    ]
  }

The cookie usually lasts a few hours. When it expires you'll see a
403 — copy "cf_clearance" the same way and run
"downloader set-token <host> <value>", then re-run with resume or sync-manga.
Each Cloudflare site has its own cf_clearance; set-token adds one per host.
`, p)
}
