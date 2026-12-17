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
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/pipeline"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

// The real fetcher repairs its own User-Agent; update-all relies on it.
var _ pipeline.UserAgentHealer = (*fetcher.HTTPFetcher)(nil)

// promptDomain asks on out for the new host of a group whose host is
// unreachable, reading the answer from in. One reader serves every
// question, so a second group's answer is not lost to buffering.
func promptDomain(in io.Reader, out io.Writer) func(siteresolve.Kind, string, error) string {
	r := bufio.NewReader(in)
	return func(kind siteresolve.Kind, oldHost string, cause error) string {
		fmt.Fprintf(out, "\nThe %s host %s is unreachable:\n  %v\n", kind, oldHost, cause)
		fmt.Fprintf(out, "This is NOT a Cloudflare/token error. If the site moved, enter the new host\n(e.g. new.example.com). Press Enter to skip it: ")
		line, _ := r.ReadString('\n')
		return strings.TrimSpace(line)
	}
}

// domainOnce answers the first unreachable group's question with d and
// every later one with "": another unreachable group of the kind may be
// a different site, so it stops with the domain-move hint instead.
func domainOnce(d string) func(siteresolve.Kind, string, error) string {
	used := false
	return func(siteresolve.Kind, string, error) string {
		if used {
			return ""
		}
		used = true
		return d
	}
}

// tokenStopsLast orders stops so those caused by an expired or missing
// token come last, keeping their "site returned 403" in the last lines
// of a log (status.sh reads the last 3). Other stops keep their order.
func tokenStopsLast(stops []pipeline.StoppedGroup) []pipeline.StoppedGroup {
	out := slices.Clone(stops)
	slices.SortStableFunc(out, func(a, b pipeline.StoppedGroup) int {
		return cmpBool(errors.Is(a.Cause, fetcher.ErrCloudflareExpired), errors.Is(b.Cause, fetcher.ErrCloudflareExpired))
	})
	return out
}

// cmpBool orders false before true.
func cmpBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

// stoppedHints says what stopped a group and what to do about it.
func stoppedHints(s pipeline.StoppedGroup) []string {
	where := string(s.Kind)
	if s.Host != "" {
		where += " on " + s.Host
	}
	lines := []string{fmt.Sprintf("%s stopped: %v", where, s.Cause)}
	switch {
	case s.NewHost != "":
		lines = append(lines,
			forbiddenHint(s.Cause, s.NewHost),
			fmt.Sprintf("→ then re-run with --kind %s --domain %s", s.Kind, s.NewHost))
	case errors.Is(s.Cause, pipeline.ErrDomainMoved):
		lines = append(lines, fmt.Sprintf("→ re-run with --kind %s --domain <newhost> once you know the new address", s.Kind))
	case forbiddenHint(s.Cause, s.Host) != "":
		lines = append(lines, forbiddenHint(s.Cause, s.Host))
	}
	return lines
}

// formatSummary is the table of outcomes, the domain moves, the totals,
// and last the stopped groups in the order given, so a token stop's
// "site returned 403" is in the last lines of a log once the stops are
// ordered by tokenStopsLast (status.sh reads the last 3).
func formatSummary(res pipeline.UpdateAllResult) string {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tNEW\tMISSING IMG\tSTATUS")
	total, failed, missing, empty, finished, stopped := 0, 0, 0, 0, 0, 0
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
		case "stopped":
			stopped++
		}
	}
	tw.Flush()
	if len(res.Moved) > 0 {
		b.WriteString("\n")
	}
	for _, m := range res.Moved {
		fmt.Fprintf(&b, "%s entries on %s rewritten to %s\n", m.Kind, m.From, m.To)
	}
	fmt.Fprintf(&b, "\nmanga: %d  new chapters: %d  missing images: %d  empty chapters: %d  finished: %d  failed: %d  stopped: %d\n", len(res.Outcomes), total, missing, empty, finished, failed, stopped)
	for _, s := range res.Stopped {
		where := string(s.Kind)
		if s.Host != "" {
			where += " on " + s.Host
		}
		fmt.Fprintf(&b, "stopped %s: %v\n", where, s.Cause)
	}
	return b.String()
}

// parseKinds reads --kind's comma-separated kinds; "" means every kind.
func parseKinds(s string) ([]siteresolve.Kind, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []siteresolve.Kind
	for _, p := range strings.Split(s, ",") {
		k := siteresolve.Kind(strings.TrimSpace(p))
		// For only checks the kind here; no request is made.
		if _, err := siteresolve.For(k, nil, nil); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

func runUpdateAll(args []string) int {
	fs := flag.NewFlagSet("update-all", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	concurrency := fs.Int("concurrency", 4, "chapters in flight")
	kindFlag := fs.String("kind", "", "only these kinds of site, comma-separated (default: every kind)")
	domain := fs.String("domain", "", "new host for the first unreachable host of the one --kind (skips the prompt)")
	verbose := fs.Bool("verbose", false, "per-manga progress to stderr")
	fs.Parse(args) //nolint:errcheck

	kinds, err := parseKinds(*kindFlag)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if *domain != "" && len(kinds) != 1 {
		fmt.Fprintln(os.Stderr, "--domain needs exactly one --kind (e.g. --kind source --domain example.com)")
		return 2
	}

	reg, err := registry.Load(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(reg.Names()) == 0 {
		fmt.Fprintln(os.Stderr, "registry is empty; run `downloader discover` or `downloader register <name> <url>` first")
		return 0
	}

	f, err := openFetcher(*cookiesPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			printCookieInstructions(*cookiesPath)
			return 2
		}
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	healer, ok := f.(pipeline.UserAgentHealer)
	if !ok {
		fmt.Fprintln(os.Stderr, "warning: this fetcher cannot repair its User-Agent; the User-Agent heal is off")
	}

	var logger *log.Logger
	if *verbose {
		logger = log.New(os.Stderr, "", log.LstdFlags)
	}
	ask := promptDomain(os.Stdin, os.Stderr)
	if *domain != "" {
		ask = domainOnce(*domain)
	}

	// Site adapters' notes (chapter links numbered by position or
	// dropped) always reach stderr, with or without --verbose.
	siteLog := log.New(os.Stderr, "", log.LstdFlags)
	res, err := pipeline.UpdateAll(context.Background(), pipeline.UpdateAllOpts{
		Root:     *out,
		Registry: reg,
		Kinds:    kinds,
		Resolve: func(e registry.Entry) (siteresolve.Adapter, error) {
			return siteresolve.For(siteresolve.Kind(e.Kind), f, siteLog)
		},
		Fetcher:     f,
		Concurrency: *concurrency,
		Logger:      logger,
		Healer:      healer,
		OnUserAgentHealed: func(ua string) {
			fmt.Fprintln(os.Stderr, "user-agent drifted; healed to:", ua)
			if serr := fetcher.SaveUserAgent(*cookiesPath, ua); serr != nil {
				fmt.Fprintln(os.Stderr, "warning: could not persist healed user-agent:", serr)
			}
		},
		AskDomain: ask,
	})
	res.Stopped = tokenStopsLast(res.Stopped)
	for _, s := range res.Stopped {
		for _, line := range stoppedHints(s) {
			fmt.Fprintln(os.Stderr, line)
		}
	}
	fmt.Print(formatSummary(res))
	if err != nil {
		// Only a missing encoder or an unsaved registry ends the run.
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if len(res.Stopped) > 0 {
		return 1
	}
	for _, o := range res.Outcomes {
		if o.Status == "failed" || o.Status == "no-archive" {
			return 1
		}
	}
	return 0
}
