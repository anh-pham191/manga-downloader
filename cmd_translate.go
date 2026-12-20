package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/anhpham/downloader/internal/translate"
)

// defaultWorkDir is where a title's translation work folder lives when
// --work is not given: beside the downloader's other scratch output,
// which is never committed.
func defaultWorkDir(name string) string {
	return filepath.Join("downloads", "translate", name)
}

// translateTools builds the macOS helpers; a var so tests can replace it.
var translateTools = func(ctx context.Context) (translate.Helpers, error) {
	return translate.EnsureTools(ctx)
}

// newTranslator is the engine behind translate; a var so tests can
// replace it.
var newTranslator = func(model string) translate.Translator {
	return translate.Claude{Model: model}
}

func runTranslate(args []string) int {
	return runTranslateTo(args, os.Stdout, os.Stderr)
}

func runTranslateTo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("translate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "title (names the work folder)")
	pages := fs.String("pages", "", "folder of chap-NNNN/ page folders to translate")
	work := fs.String("work", "", "work folder (default downloads/translate/<name>)")
	from := fs.Float64("from", 0, "first chapter (0 = no lower bound)")
	to := fs.Float64("to", 0, "last chapter (0 = no upper bound)")
	concurrency := fs.Int("concurrency", 2, "chapters in flight")
	model := fs.String("model", "", "model for claude -p (default: claude's own)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *name == "" || *pages == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, `usage: downloader translate --name "<Title>" --pages <dir> [--work dir] [--from N] [--to N] [--concurrency 2] [--model M]`)
		return 2
	}
	if *work == "" {
		*work = defaultWorkDir(*name)
	}
	style := filepath.Join(*work, "style.md")
	if _, err := os.Stat(style); err != nil {
		fmt.Fprintf(stderr, "translate needs the series style file %s (voice, forms of address, glossary)\n", style)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	helpers, err := translateTools(ctx)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	res, err := translate.Run(ctx, translate.Opts{
		Pages: *pages, Work: *work, From: *from, To: *to,
		Concurrency: *concurrency, Helpers: helpers,
		Translator: newTranslator(*model), Log: stdout,
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	var ready, held, failed int
	for _, s := range res {
		switch s.State {
		case translate.StateReady:
			ready++
		case translate.StateHeld:
			held++
		case translate.StateFailed:
			failed++
		}
	}
	fmt.Fprintf(stdout, "ready %d, held %d, failed %d\n", ready, held, failed)
	for _, s := range res {
		if s.State == translate.StateHeld || s.State == translate.StateFailed {
			fmt.Fprintf(stdout, "  %s %s\n", s.State, filepath.Join(*work, s.Folder))
		}
	}
	if failed > 0 {
		return 1
	}
	return 0
}

func runTranslatePack(args []string) int {
	return runTranslatePackTo(args, os.Stdout, os.Stderr)
}

func runTranslatePackTo(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("translate-pack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	name := fs.String("name", "", "title (archive <out>/<name>.cbz)")
	out := fs.String("out", defaultOutDir(), "root directory for .cbz archives")
	work := fs.String("work", "", "work folder (default downloads/translate/<name>)")
	from := fs.Float64("from", 0, "first chapter (0 = no lower bound)")
	to := fs.Float64("to", 0, "last chapter (0 = no upper bound)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *name == "" || fs.NArg() != 0 {
		fmt.Fprintln(stderr, `usage: downloader translate-pack --name "<Title>" [--out root] [--work dir] [--from N] [--to N]`)
		return 2
	}
	if *work == "" {
		*work = defaultWorkDir(*name)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := translate.Pack(ctx, *work, filepath.Join(*out, *name+".cbz"), *from, *to)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "packed %d: %v\n", len(res.Packed), res.Packed)
	fmt.Fprintf(stdout, "already in the archive, skipped %d: %v\n", len(res.Skipped), res.Skipped)
	fmt.Fprintf(stdout, "not ready %d: %v\n", len(res.NotReady), res.NotReady)
	if len(res.Failed) > 0 {
		fmt.Fprintf(stdout, "not packed (unreadable pages) %d: %v\n", len(res.Failed), res.Failed)
		return 1
	}
	return 0
}
