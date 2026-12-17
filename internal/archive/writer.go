package archive

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// zip64SafeThreshold is the existing-archive size above which we
// shell out to the OS `zip` command instead of using Go's
// archive/zip. Go's writer mishandles zip64 metadata for raw-copied
// entries when the central directory crosses the 4 GB offset
// boundary, producing an invalid archive. 3.5 GB leaves headroom
// for additions before the output crosses Go's working ceiling.
//
// Exported as a var so tests can override it without building
// multi-GB fixtures.
var zip64SafeThreshold int64 = 3_500_000_000

// StageAndRename merges every .ok-marked chapter subdirectory of
// scratchRoot into cbzPath. If cbzPath does not exist, a fresh
// archive is written. Existing entries are preserved byte-for-
// byte via the raw-copy mechanism. The tmp file is created in the
// same directory as cbzPath so os.Rename is atomic. New entries
// are written with Method=Store to match the archive's existing
// convention (and to avoid wasted CPU re-deflating PNG/JPEG).
//
// Per-chapter subdirs of scratchRoot are included only if they
// contain a `.ok` marker file. The marker itself is never written
// into the archive.
//
// For archives at or above zip64SafeThreshold, the implementation
// shells out to the OS `zip` command — Go's archive/zip raw-copy
// path can corrupt zip64 central-directory offsets at that size.
func StageAndRename(cbzPath, scratchRoot string) error {
	if useOSZip(cbzPath) {
		return stageViaOSZip(cbzPath, scratchRoot)
	}
	return stageViaGoZip(cbzPath, scratchRoot)
}

// useOSZip returns true when the existing archive is large enough
// that Go's archive/zip raw-copy is unsafe. A missing file means
// we're creating a fresh archive — always small enough for Go.
func useOSZip(cbzPath string) bool {
	info, err := os.Stat(cbzPath)
	if err != nil {
		return false
	}
	return info.Size() >= zip64SafeThreshold
}

// stageViaGoZip is the fast path: copy existing entries raw, append
// new entries via archive/zip. Safe for archives below the zip64
// threshold.
func stageViaGoZip(cbzPath, scratchRoot string) error {
	tmpPath := cbzPath + ".tmp"
	tmp, err := os.Create(tmpPath)
	if err != nil {
		return fmt.Errorf("create tmp: %w", err)
	}
	cleanup := func() { tmp.Close(); os.Remove(tmpPath) }

	zw := zip.NewWriter(tmp)

	// Read the .ok-marked scratch entries first, so existing archive
	// entries they replace are dropped rather than duplicated.
	scratch, err := readScratchEntries(scratchRoot)
	if err != nil {
		cleanup()
		return err
	}

	// 1. Copy existing entries from cbzPath (if it exists) via raw,
	//    skipping any entry a scratch page replaces.
	if zr, err := zip.OpenReader(cbzPath); err == nil {
		defer zr.Close()
		for _, f := range zr.File {
			if scratch.replaces(f.Name) {
				continue
			}
			rc, err := f.OpenRaw()
			if err != nil {
				cleanup()
				return fmt.Errorf("openraw %s: %w", f.Name, err)
			}
			hdr := f.FileHeader
			w, err := zw.CreateRaw(&hdr)
			if err != nil {
				cleanup()
				return fmt.Errorf("createraw %s: %w", f.Name, err)
			}
			if _, err := io.Copy(w, rc); err != nil {
				cleanup()
				return fmt.Errorf("copy %s: %w", f.Name, err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		cleanup()
		return fmt.Errorf("open existing: %w", err)
	}

	// 2. Append scratch entries.
	for _, name := range scratch.names {
		raw, err := os.ReadFile(filepath.Join(scratchRoot, filepath.FromSlash(name)))
		if err != nil {
			cleanup()
			return err
		}
		w, err := zw.CreateHeader(&zip.FileHeader{
			Name:   name,
			Method: zip.Store,
		})
		if err != nil {
			cleanup()
			return err
		}
		if _, err := w.Write(raw); err != nil {
			cleanup()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close writer: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("close tmp: %w", err)
	}

	// 3. Verify the tmp archive in pure Go.
	if err := verifyArchive(tmpPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("verify: %w", err)
	}

	// 4. Atomic rename.
	if err := os.Rename(tmpPath, cbzPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// stageViaOSZip copies the existing .cbz to a tmp file, deletes the
// entries the scratch pages replace under a different name, appends
// the scratch chapters via the OS `zip` command (which writes correct
// zip64 metadata), verifies, and atomically renames. Every edit is
// made to the tmp copy, so a failure leaves cbzPath untouched. The OS
// zip binary ships with macOS and is standard on every supported
// Linux distro; if it's missing the user gets a clear error message.
func stageViaOSZip(cbzPath, scratchRoot string) error {
	tmpPath := cbzPath + ".tmp"

	if err := copyFile(cbzPath, tmpPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("copy existing: %w", err)
	}

	scratch, err := readScratchEntries(scratchRoot)
	if err != nil {
		os.Remove(tmpPath)
		return err
	}

	// Same-named entries are freshened by the add step below; only
	// same-stem entries under another name (001.jpg for a new
	// 001.avif) need deleting first. Reading the listing with Go is
	// safe at zip64 sizes; only Go's raw-copy writer is not.
	stale, err := staleEntries(tmpPath, scratch)
	if err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("list existing: %w", err)
	}
	// zip -d exits 12 when nothing matches, so it runs only when
	// there is something to delete. -nw stops zip reading the names
	// as wildcard patterns.
	if len(stale) > 0 {
		args := append([]string{"-nw", "-d", tmpPath, "--"}, stale...)
		if out, err := exec.Command("zip", args...).CombinedOutput(); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("os zip delete: %w: %s", err, out)
		}
	}

	if len(scratch.names) > 0 {
		files := make([]string, len(scratch.names))
		for i, name := range scratch.names {
			files[i] = filepath.FromSlash(name)
		}
		args := append([]string{"-X", "-0", tmpPath}, files...)
		cmd := exec.Command("zip", args...)
		cmd.Dir = scratchRoot
		if out, err := cmd.CombinedOutput(); err != nil {
			os.Remove(tmpPath)
			return fmt.Errorf("os zip add: %w: %s", err, out)
		}
	}

	if err := verifyArchive(tmpPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("verify: %w", err)
	}

	if err := os.Rename(tmpPath, cbzPath); err != nil {
		os.Remove(tmpPath)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

// scratchEntries is what the .ok-marked scratch chapters will write
// into the archive.
type scratchEntries struct {
	// names holds the zip entry names (chap-XXXX/<file>), sorted by
	// chapter and then file name.
	names []string
	set   map[string]bool
	stems map[string]bool
}

// replaces reports whether an existing archive entry is superseded
// by a scratch page: either the same name, or the same chapter and
// stem under another extension. Replacing by stem is what lets a
// converted 001.avif or zzz-comments.avif take the place of an older
// 001.jpg or zzz-comments.png instead of sitting beside it as a
// second page.
func (s scratchEntries) replaces(name string) bool {
	return s.set[name] || s.stems[entryStem(name)]
}

// entryStem strips the extension from a zip entry name's last
// element, keeping its directory: chap-0001/001.jpg becomes
// chap-0001/001. A dotfile keeps its whole name.
func entryStem(name string) string {
	dir, base := path.Split(name)
	stem := strings.TrimSuffix(base, path.Ext(base))
	if stem == "" {
		stem = base
	}
	return dir + stem
}

func readScratchEntries(scratchRoot string) (scratchEntries, error) {
	out := scratchEntries{set: map[string]bool{}, stems: map[string]bool{}}
	chapters, err := readMarkedChapters(scratchRoot)
	if err != nil {
		return out, err
	}
	sort.Strings(chapters)
	for _, ch := range chapters {
		ents, err := os.ReadDir(filepath.Join(scratchRoot, ch))
		if err != nil {
			return out, err
		}
		// os.ReadDir sorts by file name, giving a stable order
		// inside each chapter.
		for _, e := range ents {
			if e.Name() == ".ok" || e.IsDir() {
				continue
			}
			name := ch + "/" + e.Name()
			out.names = append(out.names, name)
			out.set[name] = true
			out.stems[entryStem(name)] = true
		}
	}
	return out, nil
}

// staleEntries lists the entries of the archive at p that a scratch
// page replaces under a different name.
func staleEntries(p string, scratch scratchEntries) ([]string, error) {
	zr, err := zip.OpenReader(p)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	var stale []string
	for _, f := range zr.File {
		if scratch.replaces(f.Name) && !scratch.set[f.Name] {
			stale = append(stale, f.Name)
		}
	}
	return stale, nil
}

func copyFile(src, dst string) error {
	s, err := os.Open(src)
	if err != nil {
		return err
	}
	defer s.Close()
	d, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer d.Close()
	if _, err := io.Copy(d, s); err != nil {
		return err
	}
	return d.Sync()
}

func readMarkedChapters(scratchRoot string) ([]string, error) {
	var chs []string
	err := filepath.WalkDir(scratchRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() || p == scratchRoot {
			return nil
		}
		rel, _ := filepath.Rel(scratchRoot, p)
		if filepath.Dir(rel) != "." {
			return nil
		} // only first level
		if _, err := os.Stat(filepath.Join(p, ".ok")); err == nil {
			chs = append(chs, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return chs, nil
}

func verifyArchive(path string) error {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return err
	}
	defer zr.Close()
	for _, f := range zr.File {
		rc, err := f.OpenRaw()
		if err != nil {
			return err
		}
		if _, err := io.Copy(io.Discard, rc); err != nil {
			return err
		}
	}
	return nil
}
