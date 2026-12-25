package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/anhpham/downloader/internal/packpages"
)

const packPagesUsage = "usage: downloader pack-pages --name <name> --pages <dir> [--out root] [--from N] [--to M]"

// runPackPages packs hand-collected chapter folders into <out>/<name>.cbz
// and reports what was packed, skipped and failed. It exits 1 when any
// chapter failed.
func runPackPages(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pack-pages", flag.ContinueOnError)
	fs.SetOutput(stderr)
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	name := fs.String("name", "", "archive name, e.g. \"Sample Manga\"")
	pages := fs.String("pages", "", "folder holding one chap-NNNN[-N] folder per chapter")
	from := fs.Int("from", 0, "first chapter number (0 = no lower bound)")
	to := fs.Int("to", 0, "last chapter number (0 = no upper bound)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *name == "" || *pages == "" || strings.ContainsAny(*name, `/\`) {
		fmt.Fprintln(stderr, packPagesUsage)
		return 2
	}

	res, err := packpages.Run(context.Background(), packpages.Opts{
		Name: *name, PagesDir: *pages, Root: *out, From: *from, To: *to, Warn: stderr,
	})
	fmt.Fprintf(stdout, "packed %d: %v\n", len(res.Packed), res.Packed)
	if len(res.Skipped) > 0 {
		fmt.Fprintf(stdout, "already in the archive, skipped %d: %v\n", len(res.Skipped), res.Skipped)
	}
	if len(res.Failed) > 0 {
		folders := make([]string, len(res.Failed))
		for i, f := range res.Failed {
			folders[i] = f.Folder
			fmt.Fprintf(stderr, "%s: %v\n", f.Folder, f.Err)
		}
		fmt.Fprintf(stdout, "failed %d: %v\n", len(folders), folders)
	}
	switch {
	case errors.Is(err, packpages.ErrAnotherInstance):
		fmt.Fprintln(stderr, "another downloader is running for", *name)
		return 2
	case err != nil:
		fmt.Fprintln(stderr, err)
		return 1
	case len(res.Failed) > 0:
		return 1
	}
	return 0
}
