package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/anhpham/downloader/internal/fetcher"
	"github.com/anhpham/downloader/internal/registry"
	"github.com/anhpham/downloader/internal/siteresolve"
)

const setTokenUsage = "usage: downloader set-token [--out root] [--cookies path] (<host> | --kind kind) <value>"

// runSetToken stores a site's cf_clearance in the cookie file. The host
// is given, or with --kind taken from the registry: the one host that
// kind's entries (finished ones included) are on. The token value is
// never printed.
func runSetToken(args []string) int {
	fs := flag.NewFlagSet("set-token", flag.ExitOnError)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives (for --kind)")
	cookiesPath := fs.String("cookies", defaultCookiesPath(), "path to cookie JSON")
	kindFlag := fs.String("kind", "", "take the host from the registry entries of this kind (empty: the source)")
	fs.Parse(args) //nolint:errcheck
	byKind := false
	fs.Visit(func(f *flag.Flag) { byKind = byKind || f.Name == "kind" })

	var host, value string
	switch {
	case byKind && fs.NArg() == 1:
		value = fs.Arg(0)
		h, err := kindHost(*out, siteresolve.Kind(*kindFlag))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		host = h
	case !byKind && fs.NArg() == 2:
		host, value = hostName(fs.Arg(0)), fs.Arg(1)
	default:
		fmt.Fprintln(os.Stderr, setTokenUsage)
		return 2
	}
	if strings.TrimSpace(value) == "" || host == "" {
		fmt.Fprintln(os.Stderr, setTokenUsage)
		return 2
	}
	if err := fetcher.SetClearance(*cookiesPath, host, value); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			printCookieInstructions(*cookiesPath)
			return 2
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("cf_clearance set for %s in %s\n", fetcher.RegistrableDomain(host), *cookiesPath)
	return 0
}

// kindHost is the host that the registry entries of kind are on. It is
// an error when kind has no entries, or entries on more than one site
// (hosts sharing a registrable domain share a token, so count once).
func kindHost(root string, kind siteresolve.Kind) (string, error) {
	if _, err := siteresolve.For(kind, nil, nil); err != nil {
		return "", err
	}
	reg, err := registry.Load(root)
	if err != nil {
		return "", err
	}
	byDomain := map[string]string{}
	for _, name := range reg.Names() {
		e, _ := reg.Get(name)
		k := siteresolve.Kind(e.Kind)
		if k != kind && !(siteresolve.IsSource(k) && siteresolve.IsSource(kind)) {
			continue
		}
		h := hostName(e.URL)
		d := fetcher.RegistrableDomain(h)
		if _, ok := byDomain[d]; !ok {
			byDomain[d] = h
		}
	}
	label := string(kind)
	if siteresolve.IsSource(kind) {
		label = "source"
	}
	switch len(byDomain) {
	case 0:
		return "", fmt.Errorf("no registry entries of kind %s in %s; pass the host instead", label, root)
	case 1:
		for _, h := range byDomain {
			return h, nil
		}
	}
	hosts := make([]string, 0, len(byDomain))
	for _, h := range byDomain {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	return "", fmt.Errorf("kind %s has entries on more than one host (%s); pass the host instead", label, strings.Join(hosts, ", "))
}
