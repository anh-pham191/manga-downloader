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
	"strings"
	"text/tabwriter"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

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
