package cmd

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
)

// leftoverEntry is a top-level entry in a workspace root that wtg did not
// create (ADR 0047 D1). Only metadata is captured; contents are never read.
type leftoverEntry struct {
	Name  string
	Path  string
	Kind  string // "file", "directory", or "symlink"
	Size  int64
	Empty bool
}

func (l leftoverEntry) describe() string {
	size := fmt.Sprintf("%d B", l.Size)
	if l.Empty {
		size = "(empty)"
	}
	return fmt.Sprintf("%s (%s, %s)", l.Name, l.Kind, size)
}

// leftoverNames returns the names joined for messages and errors.
func leftoverNames(entries []leftoverEntry) string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	return strings.Join(names, ", ")
}

// ownedRootEntries returns the top-level names in a workspace root that wtg
// owns: worktrees (and the parent directories of nested worktree paths),
// always.repos symlinks, .wtg, go.work, go.work.sum, and always.files copies.
func ownedRootEntries(cfg *config.Config, sp *state.Space) map[string]bool {
	owned := map[string]bool{
		state.LocalDirName: true,
		"go.work":          true,
		"go.work.sum":      true,
	}
	markTop := func(path string) {
		rel, err := filepath.Rel(sp.Path, path)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return
		}
		first := strings.Split(rel, string(filepath.Separator))[0]
		if first != "" && first != "." {
			owned[first] = true
		}
	}
	for _, r := range sp.Repos {
		markTop(r.WorktreePath)
	}
	if cfg != nil {
		for _, f := range cfg.Always.Files {
			owned[filepath.Base(f)] = true
		}
		for _, name := range cfg.Always.Repos {
			first := strings.Split(filepath.ToSlash(name), "/")[0]
			if first != "" {
				owned[first] = true
			}
		}
	}
	return owned
}

// findLeftovers lists the top-level entries in sp.Path that wtg did not
// create. A missing root has no leftovers.
func findLeftovers(cfg *config.Config, sp *state.Space) []leftoverEntry {
	entries, err := os.ReadDir(sp.Path)
	if err != nil {
		return nil
	}
	owned := ownedRootEntries(cfg, sp)
	var leftovers []leftoverEntry
	for _, entry := range entries {
		name := entry.Name()
		if owned[name] {
			continue
		}
		full := filepath.Join(sp.Path, name)
		info, err := os.Lstat(full)
		if err != nil {
			continue
		}
		l := leftoverEntry{Name: name, Path: full}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			l.Kind = "symlink"
			l.Size = info.Size()
		case info.IsDir():
			l.Kind = "directory"
			children, err := os.ReadDir(full)
			l.Empty = err == nil && len(children) == 0
			if !l.Empty {
				l.Size = dirSize(full)
			}
		default:
			l.Kind = "file"
			l.Size = info.Size()
			l.Empty = l.Size == 0
		}
		leftovers = append(leftovers, l)
	}
	return leftovers
}

// dirSize sums regular-file sizes below dir without following symlinks.
func dirSize(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		full := filepath.Join(dir, entry.Name())
		info, err := os.Lstat(full)
		if err != nil {
			continue
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			// Never follow a symlink, and do not count its target's contents.
		case info.IsDir():
			total += dirSize(full)
		default:
			total += info.Size()
		}
	}
	return total
}

// printLeftovers writes the leftover list (ADR 0047 D2).
func printLeftovers(w io.Writer, root string, entries []leftoverEntry) {
	if len(entries) == 0 {
		return
	}
	_, _ = fmt.Fprintf(w, "Leftover entries in %s:\n", root)
	for _, e := range entries {
		_, _ = fmt.Fprintf(w, "  %s\n", e.describe())
	}
}

// leftoverPrompt returns the interactive question (ADR 0047 D4), singular for
// one entry.
func leftoverPrompt(root string, n int) string {
	if n == 1 {
		return fmt.Sprintf("Delete this entry and remove %s?", root)
	}
	return fmt.Sprintf("Delete these %d entries and remove %s?", n, root)
}

// leftoverRefusalError names the entries and the flag (ADR 0047 D5/D7).
func leftoverRefusalError(root string, entries []leftoverEntry) error {
	return fmt.Errorf("not deleting: workspace root %s has leftover entries (%s); delete them manually or pass --delete-leftovers",
		root, leftoverNames(entries))
}

// removeLeftoverEntries removes exactly the listed entries. Directories are
// removed recursively; symlinks are unlinked and their targets left untouched.
func removeLeftoverEntries(entries []leftoverEntry, f trace.FS) error {
	var failed []string
	for _, e := range entries {
		var err error
		if e.Kind == "directory" {
			err = f.RemoveAll(e.Path)
		} else {
			err = f.Remove(e.Path)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = append(failed, fmt.Sprintf("%s: %v", e.Name, err))
		}
	}
	if len(failed) > 0 {
		return fmt.Errorf("could not remove leftover entries: %s", strings.Join(failed, "; "))
	}
	return nil
}
