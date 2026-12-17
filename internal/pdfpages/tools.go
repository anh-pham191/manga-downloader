// Package pdfpages turns a PDF into numbered page images with poppler's
// command-line tools, keeping each page's original JPEG or PNG bytes
// where that is faithful and rendering the page otherwise.
package pdfpages

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
)

// ErrToolsMissing means a poppler tool could not be found.
var ErrToolsMissing = errors.New("poppler tools not found; install them with `brew install poppler`")

// toolNames are every poppler tool Extract runs.
var toolNames = []string{"pdfinfo", "pdfimages", "pdftoppm", "pdftotext"}

// fallbackDirs covers processes started with launchd's minimal PATH
// (/usr/bin:/bin:/usr/sbin:/sbin), such as the MCP server under Claude
// Desktop, where LookPath cannot see a Homebrew install.
var fallbackDirs = []string{"/opt/homebrew/bin", "/usr/local/bin"}

var (
	toolsMu    sync.Mutex
	toolsCache map[string]string // name -> absolute path; a miss is retried next call
)

// CheckTools reports whether every poppler tool can be found, so a
// caller can fail once before starting work rather than once per chapter.
func CheckTools() error {
	_, err := tools()
	return err
}

func tools() (map[string]string, error) {
	toolsMu.Lock()
	defer toolsMu.Unlock()
	if toolsCache != nil {
		return toolsCache, nil
	}
	found := make(map[string]string, len(toolNames))
	for _, name := range toolNames {
		p, err := resolveTool(name, fallbackDirs)
		if err != nil {
			return nil, err
		}
		found[name] = p
	}
	toolsCache = found
	return found, nil
}

// resolveTool returns an absolute path for name: PATH first, then the
// usual Homebrew locations.
func resolveTool(name string, dirs []string) (string, error) {
	if p, err := exec.LookPath(name); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs, nil
		}
		return p, nil
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%w (missing %s)", ErrToolsMissing, name)
}

// runTool runs one tool and returns its stdout. Tests wrap it to count
// processes. Cancelling ctx kills the process.
var runTool = func(ctx context.Context, bin string, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, lastLine(stderr.Bytes()))
	}
	return stdout.Bytes(), nil
}

// lastLine keeps a tool's final message, which names the failure.
func lastLine(out []byte) string {
	out = bytes.TrimSpace(out)
	if i := bytes.LastIndexByte(out, '\n'); i >= 0 {
		out = out[i+1:]
	}
	if len(out) > 200 {
		out = out[:200]
	}
	return string(out)
}
