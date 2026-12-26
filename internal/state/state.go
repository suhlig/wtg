// Package state stores each workspace's record with the workspace itself
// (<workspace>/.wtg/state.yaml), keeps a regenerable index in XDG state, and
// falls back to the legacy XDG data store during migration (ADR 0045).
package state

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/suhlig/wtg/internal/trace"
	"go.yaml.in/yaml/v3"
)

// SchemaVersion is the current workspace state schema version.
const SchemaVersion = 1

const (
	// LocalDirName is the private directory at a workspace root holding state.
	LocalDirName = ".wtg"
	// LocalFileName is the state file inside LocalDirName.
	LocalFileName = "state.yaml"
)

// Space holds the persisted metadata for a workspace.
type Space struct {
	SchemaVersion int         `yaml:"schema_version,omitempty"`
	Name          string      `yaml:"name"`
	Path          string      `yaml:"path"`   // absolute path to the workspace root
	Branch        string      `yaml:"branch"` // branch shared across all repos
	CreatedAt     time.Time   `yaml:"created_at"`
	Repos         []RepoEntry `yaml:"repos"`
	GoWorkspace   bool        `yaml:"go_workspace"` // whether a go.work was written

	// source records where this value was loaded from: "local" or "legacy".
	source string
}

// Source reports where the Space was loaded from: "local", "legacy", or "".
func (s *Space) Source() string {
	if s == nil {
		return ""
	}
	return s.source
}

// IsLegacy reports whether the Space was loaded from the legacy XDG store.
func (s *Space) IsLegacy() bool { return s != nil && s.source == "legacy" }

// RepoEntry describes one repo's participation in a space.
type RepoEntry struct {
	Name         string `yaml:"name"`              // short name relative to discovery.root_dir
	RepoPath     string `yaml:"repo_path"`         // absolute path to the main clone
	WorktreePath string `yaml:"worktree_path"`     // absolute path to the linked worktree or symlink
	Symlink      bool   `yaml:"symlink,omitempty"` // true if this entry is a symlink to the main clone

	// Base records the branch this repo's workspace branch was cut from, when
	// that is not the repo's default branch: "develop" means origin/develop.
	// Empty means "the default branch". Written by new/add (ADR 0018 D1) and
	// honoured by rebase and land (ADR 0019 D4).
	Base string `yaml:"base,omitempty"`

	// ReadOnly marks a member that is consumed, not changed: a detached
	// worktree at Ref with no workspace branch (ADR 0024).
	ReadOnly bool `yaml:"read_only,omitempty"`
	// Ref records the ref the user pinned or follows for a read-only member,
	// as given (a tag, commit, local branch, or origin/<branch>). Empty for
	// every other kind of entry.
	Ref string `yaml:"ref,omitempty"`
}

// DataRoot returns the wtg data directory, following the XDG Base Directory
// spec: $XDG_DATA_HOME/wtg (default ~/.local/share/wtg).
func DataRoot() string {
	dir := os.Getenv("XDG_DATA_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "share")
	}
	return filepath.Join(dir, "wtg")
}

// DataDir returns the legacy state directory: $XDG_DATA_HOME/wtg/spaces
// (default ~/.local/share/wtg/spaces). New state lives with each workspace.
func DataDir() string {
	return filepath.Join(DataRoot(), "spaces")
}

// StateRoot returns the wtg state directory for the regenerable index:
// $XDG_STATE_HOME/wtg (default ~/.local/state/wtg).
func StateRoot() string {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		dir = filepath.Join(os.Getenv("HOME"), ".local", "state")
	}
	return filepath.Join(dir, "wtg")
}

// IndexPath returns the cache index path: $XDG_STATE_HOME/wtg/index.yaml.
func IndexPath() string {
	return filepath.Join(StateRoot(), "index.yaml")
}

// LocalStatePath returns <workspace>/.wtg/state.yaml.
func LocalStatePath(spacePath string) string {
	return filepath.Join(spacePath, LocalDirName, LocalFileName)
}

// LocalStateDir returns <workspace>/.wtg.
func LocalStateDir(spacePath string) string {
	return filepath.Join(spacePath, LocalDirName)
}

// legacyPath returns the legacy XDG state file path for name.
func legacyPath(name string) string {
	return filepath.Join(DataDir(), name+".yaml")
}

var (
	rootMu     sync.RWMutex
	spacesRoot string
)

// SetSpacesRoot sets the spaces.root_dir scanned for workspace state files.
func SetSpacesRoot(root string) {
	rootMu.Lock()
	spacesRoot = root
	rootMu.Unlock()
}

// SpacesRoot returns the configured spaces.root_dir (possibly empty).
func SpacesRoot() string {
	rootMu.RLock()
	defer rootMu.RUnlock()
	return spacesRoot
}

type indexEntry struct {
	Path      string    `yaml:"path"`
	CreatedAt time.Time `yaml:"created_at"`
}

type indexFile struct {
	SchemaVersion int                   `yaml:"schema_version"`
	Workspaces    map[string]indexEntry `yaml:"workspaces"`
}

var indexMu sync.Mutex

func readIndex() (*indexFile, error) {
	idx := &indexFile{SchemaVersion: SchemaVersion, Workspaces: map[string]indexEntry{}}
	data, err := os.ReadFile(IndexPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return idx, nil
		}
		return nil, fmt.Errorf("read state index: %w", err)
	}
	if err := yaml.Unmarshal(data, idx); err != nil {
		return nil, fmt.Errorf("parse state index %s: %w", IndexPath(), err)
	}
	if idx.Workspaces == nil {
		idx.Workspaces = map[string]indexEntry{}
	}
	if idx.SchemaVersion == 0 {
		idx.SchemaVersion = SchemaVersion
	}
	return idx, nil
}

func writeIndex(idx *indexFile, f trace.FS) error {
	idx.SchemaVersion = SchemaVersion
	data, err := yaml.Marshal(idx)
	if err != nil {
		return fmt.Errorf("marshal state index: %w", err)
	}
	if err := f.MkdirAll(StateRoot(), 0o750); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	if err := f.WriteFile(IndexPath(), data, 0o600); err != nil {
		return fmt.Errorf("write state index: %w", err)
	}
	return nil
}

// updateIndex records a workspace in the cache index.
func updateIndex(name, path string, created time.Time, f trace.FS) error {
	if name == "" || path == "" {
		return nil
	}
	indexMu.Lock()
	defer indexMu.Unlock()
	idx, err := readIndex()
	if err != nil {
		return err
	}
	if cur, ok := idx.Workspaces[name]; ok && cur.Path == path && cur.CreatedAt.Equal(created) {
		return nil
	}
	idx.Workspaces[name] = indexEntry{Path: path, CreatedAt: created}
	return writeIndex(idx, f)
}

// removeIndex deletes name from the index. It reports whether an entry existed.
func removeIndex(name string, f trace.FS) (bool, error) {
	indexMu.Lock()
	defer indexMu.Unlock()
	idx, err := readIndex()
	if err != nil {
		return false, err
	}
	if _, ok := idx.Workspaces[name]; !ok {
		return false, nil
	}
	delete(idx.Workspaces, name)
	if err := writeIndex(idx, f); err != nil {
		return false, err
	}
	return true, nil
}

func fsOf(fsys ...trace.FS) trace.FS {
	if len(fsys) > 0 && fsys[0] != nil {
		return fsys[0]
	}
	return trace.NewOsFS(nil)
}

func defaultFS() trace.FS { return trace.NewOsFS(nil) }

// parseSpace parses YAML into a Space, accepting legacy files without
// schema_version as version 1.
func parseSpace(name string, data []byte) (*Space, error) {
	var sp Space
	if err := yaml.Unmarshal(data, &sp); err != nil {
		return nil, fmt.Errorf("parse space %q: %w", name, err)
	}
	if sp.SchemaVersion == 0 {
		sp.SchemaVersion = SchemaVersion
	}
	if sp.Name == "" {
		sp.Name = name
	}
	return &sp, nil
}

func readLocalSpace(spacePath, name string) (*Space, error) {
	data, err := os.ReadFile(LocalStatePath(spacePath))
	if err != nil {
		return nil, err
	}
	sp, err := parseSpace(name, data)
	if err != nil {
		return nil, err
	}
	sp.source = "local"
	return sp, nil
}

func readLegacySpace(name string) (*Space, error) {
	data, err := os.ReadFile(legacyPath(name))
	if err != nil {
		return nil, err
	}
	sp, err := parseSpace(name, data)
	if err != nil {
		return nil, err
	}
	sp.source = "legacy"
	return sp, nil
}

func marshalSpace(space *Space) ([]byte, error) {
	copy := *space
	copy.SchemaVersion = SchemaVersion
	return yaml.Marshal(&copy)
}

// Save writes the space state to <space>/.wtg/state.yaml and updates the XDG
// index. Both writes go through f (so --dry-run skips them).
func Save(space *Space, fsys ...trace.FS) error {
	f := fsOf(fsys...)
	if space.Path == "" {
		return fmt.Errorf("save space %q: empty workspace path", space.Name)
	}
	localDir := LocalStateDir(space.Path)
	if err := f.MkdirAll(localDir, 0o750); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	data, err := marshalSpace(space)
	if err != nil {
		return fmt.Errorf("marshal space %q: %w", space.Name, err)
	}
	if err := f.WriteFile(LocalStatePath(space.Path), data, 0o600); err != nil {
		return fmt.Errorf("write space %q: %w", space.Name, err)
	}
	space.SchemaVersion = SchemaVersion
	space.source = "local"
	// The index is a cache; a failure to update it must not fail a state write.
	_ = updateIndex(space.Name, space.Path, space.CreatedAt, f)
	return nil
}

// canonicalPath returns a cleaned absolute path, resolving symlinks when the
// path exists.
func canonicalPath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		abs = filepath.Clean(p)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved
	}
	return filepath.Clean(abs)
}

// scanRootForLocal scans spaces.root_dir at depth 1 for local state files and
// directories that have a .wtg directory without a state file.
func scanRootForLocal() ([]Entry, error) {
	root := SpacesRoot()
	if root == "" {
		return nil, nil
	}
	children, err := os.ReadDir(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("scan spaces root %s: %w", root, err)
	}
	var out []Entry
	for _, child := range children {
		if !child.IsDir() {
			continue
		}
		dir := filepath.Join(root, child.Name())
		sp, err := readLocalSpace(dir, child.Name())
		if err == nil {
			out = append(out, Entry{Name: sp.Name, Path: dir, Space: sp, Source: "local"})
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		// A .wtg directory without state.yaml marks a workspace whose detail
		// file went missing; report it rather than reconstructing it.
		if info, statErr := os.Stat(LocalStateDir(dir)); statErr == nil && info.IsDir() {
			out = append(out, Entry{Name: child.Name(), Path: dir, Missing: MissingState, Source: "local"})
		}
	}
	return out, nil
}

// findCWD returns the local workspace state at the current directory or one of
// its ancestors, if any.
func findCWD() (dir string, sp *Space, ok bool, err error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", nil, false, nil
	}
	for dir = cwd; ; dir = filepath.Dir(dir) {
		sp, readErr := readLocalSpace(dir, filepath.Base(dir))
		if readErr == nil {
			return dir, sp, true, nil
		}
		if !errors.Is(readErr, fs.ErrNotExist) {
			return "", nil, false, readErr
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil, false, nil
		}
	}
}

// loadLocal resolves a workspace's local state file via the index, spaces root
// scan, or the current directory.
func loadLocal(name string) (*Space, error) {
	indexMu.Lock()
	idx, idxErr := readIndex()
	indexMu.Unlock()
	if idxErr != nil {
		return nil, idxErr
	}

	if entry, ok := idx.Workspaces[name]; ok {
		sp, err := readLocalSpace(entry.Path, name)
		if err == nil {
			return sp, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		if info, statErr := os.Stat(entry.Path); statErr == nil && info.IsDir() {
			return nil, fmt.Errorf("state missing for workspace %q at %s: %w; run `wtg state forget %s` or `wtg state migrate`",
				name, entry.Path, ErrStateMissing, name)
		}
		return nil, fmt.Errorf("directory missing for workspace %q at %s: %w; run `wtg state forget %s`",
			name, entry.Path, ErrDirectoryMissing, name)
	}

	entries, err := scanRootForLocal()
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Space != nil && e.Name == name {
			_ = updateIndex(e.Name, e.Path, e.Space.CreatedAt, defaultFS())
			return e.Space, nil
		}
	}

	if dir, sp, ok, err := findCWD(); err != nil {
		return nil, err
	} else if ok && sp.Name == name {
		_ = updateIndex(sp.Name, dir, sp.CreatedAt, defaultFS())
		return sp, nil
	}
	return nil, errNotFound(name)
}

func errNotFound(name string) error {
	return fmt.Errorf("space %q not found: %w", name, fs.ErrNotExist)
}

// Sentinel errors reported when the index or workspace directory outlives the
// detail file.
var (
	// ErrStateMissing means the indexed workspace directory has no .wtg/state.yaml.
	ErrStateMissing = errors.New("workspace state missing")
	// ErrDirectoryMissing means the indexed workspace directory no longer exists.
	ErrDirectoryMissing = errors.New("workspace directory missing")
)

// Load reads the state for the named space. Resolution order (ADR 0045 D3):
// local state via the index, then root/CWD discovery, then the legacy XDG
// file. Returns a wrapped fs.ErrNotExist when no state exists.
func Load(name string) (*Space, error) {
	sp, err := loadLocal(name)
	if err == nil {
		return sp, nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	legacy, lerr := readLegacySpace(name)
	if lerr == nil {
		return legacy, nil
	}
	if !errors.Is(lerr, fs.ErrNotExist) {
		return nil, lerr
	}
	return nil, errNotFound(name)
}

// LoadDetailed loads name and also reports a legacy file that differs from the
// authoritative local state, so callers can show the difference instead of
// silently merging it.
type LoadDetailedInfo struct {
	Space    *Space
	Legacy   *Space
	Conflict bool
}

func LoadDetailed(name string) (LoadDetailedInfo, error) {
	sp, err := Load(name)
	if err != nil {
		return LoadDetailedInfo{}, err
	}
	info := LoadDetailedInfo{Space: sp}
	if sp.IsLegacy() {
		info.Legacy = sp
		return info, nil
	}
	legacy, lerr := readLegacySpace(name)
	if lerr == nil {
		info.Legacy = legacy
		if !spacesEqual(sp, legacy) {
			info.Conflict = true
		}
	}
	return info, nil
}

func spacesEqual(a, b *Space) bool {
	ba, errA := marshalSpace(a)
	bb, errB := marshalSpace(b)
	return errA == nil && errB == nil && bytes.Equal(ba, bb)
}

// MissingReason describes why a known workspace could not be loaded.
type MissingReason string

const (
	// MissingNone means the workspace loaded successfully.
	MissingNone MissingReason = ""
	// MissingDirectory means the directory recorded in the index does not exist.
	MissingDirectory MissingReason = "directory missing"
	// MissingState means the workspace directory exists without .wtg/state.yaml.
	MissingState MissingReason = "state missing"
)

// Entry is one workspace discovered by ListEntries.
type Entry struct {
	Name    string
	Path    string
	Space   *Space
	Missing MissingReason
	Source  string // "local", "legacy", or "index"
}

// ListEntries discovers workspaces from spaces.root_dir, the index, the current
// directory, and the legacy store. Local state wins over index/legacy entries;
// an indexed workspace whose directory or state file is gone is reported with
// Missing set. Duplicate names at different paths are an error (ADR 0045 D6).
func ListEntries() ([]Entry, error) {
	rootEntries, err := scanRootForLocal()
	if err != nil {
		return nil, err
	}

	byPath := make(map[string]int)
	byName := make(map[string]int)
	var entries []Entry

	// add inserts entry or merges it with an entry at the same canonical path.
	// It treats the same name at a different path as a collision.
	add := func(e Entry, allowReplaceStale bool) error {
		key := canonicalPath(e.Path)
		if idx, ok := byPath[key]; ok {
			if e.Source == "index" && entries[idx].Name != e.Name {
				// The index knows the workspace name even when a root scan could
				// only guess it from the directory name.
				delete(byName, entries[idx].Name)
				entries[idx] = e
				byName[e.Name] = idx
				return nil
			}
			if e.Space != nil && entries[idx].Space == nil {
				e.Path = entries[idx].Path
				entries[idx] = e
			}
			return nil
		}
		if idx, ok := byName[e.Name]; ok {
			existingKey := canonicalPath(entries[idx].Path)
			if existingKey == key {
				return nil
			}
			if allowReplaceStale && entries[idx].Missing != MissingNone && entries[idx].Source == "index" {
				delete(byPath, existingKey)
				entries[idx] = e
				byPath[key] = idx
				return nil
			}
			return fmt.Errorf("duplicate workspace name %q at %s and %s", e.Name, entries[idx].Path, e.Path)
		}
		byName[e.Name] = len(entries)
		byPath[key] = len(entries)
		entries = append(entries, e)
		return nil
	}

	for _, e := range rootEntries {
		if err := add(e, false); err != nil {
			return nil, err
		}
	}

	indexMu.Lock()
	idx, idxErr := readIndex()
	indexMu.Unlock()
	if idxErr != nil {
		return nil, idxErr
	}
	names := make([]string, 0, len(idx.Workspaces))
	for name := range idx.Workspaces {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		entry := idx.Workspaces[name]
		if info, statErr := os.Stat(entry.Path); statErr != nil || !info.IsDir() {
			if err := add(Entry{Name: name, Path: entry.Path, Missing: MissingDirectory, Source: "index"}, false); err != nil {
				return nil, err
			}
			continue
		}
		sp, readErr := readLocalSpace(entry.Path, name)
		if readErr != nil {
			if !errors.Is(readErr, fs.ErrNotExist) {
				return nil, readErr
			}
			if err := add(Entry{Name: name, Path: entry.Path, Missing: MissingState, Source: "index"}, false); err != nil {
				return nil, err
			}
			continue
		}
		if err := add(Entry{Name: sp.Name, Path: entry.Path, Space: sp, Source: "local"}, false); err != nil {
			return nil, err
		}
	}

	// A workspace found through the current directory is authoritative and
	// re-indexed (ADR 0045 D2, D3). It may replace a stale index entry for a
	// moved workspace.
	if dir, sp, ok, cwdErr := findCWD(); cwdErr != nil {
		return nil, cwdErr
	} else if ok {
		_ = updateIndex(sp.Name, dir, sp.CreatedAt, defaultFS())
		if err := add(Entry{Name: sp.Name, Path: dir, Space: sp, Source: "local"}, true); err != nil {
			return nil, err
		}
	}

	// Legacy files appear until migrated; a local workspace with the same name
	// wins.
	legacyFiles, err := os.ReadDir(DataDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read legacy state dir: %w", err)
	}
	for _, file := range legacyFiles {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}
		name := strings.TrimSuffix(file.Name(), ".yaml")
		if _, seen := byName[name]; seen {
			continue
		}
		sp, readErr := readLegacySpace(name)
		if readErr != nil {
			return nil, readErr
		}
		// A legacy file for a workspace whose directory was removed outside wtg
		// must not come back as a discoverable workspace (ADR 0045 D4).
		if info, statErr := os.Stat(sp.Path); statErr != nil || !info.IsDir() {
			if err := add(Entry{Name: name, Path: sp.Path, Missing: MissingDirectory, Source: "legacy"}, false); err != nil {
				return nil, err
			}
			continue
		}
		if err := add(Entry{Name: name, Path: sp.Path, Space: sp, Source: "legacy"}, false); err != nil {
			return nil, err
		}
	}

	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

// List returns all spaces with readable state, sorted by name.
func List() ([]*Space, error) {
	entries, err := ListEntries()
	if err != nil {
		return nil, err
	}
	var spaces []*Space
	for _, e := range entries {
		if e.Space != nil {
			spaces = append(spaces, e.Space)
		}
	}
	return spaces, nil
}

// Delete removes the workspace's state file (local preferred, legacy fallback),
// tries to remove the now-empty .wtg directory, and drops the index entry.
// Returns a wrapped fs.ErrNotExist if no known workspace has that name.
func Delete(name string, fsys ...trace.FS) error {
	f := fsOf(fsys...)

	localDir := ""
	indexed := false
	indexMu.Lock()
	idx, idxErr := readIndex()
	indexMu.Unlock()
	if idxErr == nil {
		if entry, ok := idx.Workspaces[name]; ok {
			indexed = true
			localDir = entry.Path
		}
	}

	if localDir == "" {
		rootEntries, err := scanRootForLocal()
		if err != nil {
			return err
		}
		for _, e := range rootEntries {
			if e.Name == name {
				localDir = e.Path
				break
			}
		}
	}
	if localDir == "" {
		if dir, sp, ok, err := findCWD(); err != nil {
			return err
		} else if ok && sp.Name == name {
			localDir = dir
		}
	}

	removedLocal := false
	if localDir != "" {
		err := f.Remove(LocalStatePath(localDir))
		switch {
		case err == nil:
			removedLocal = true
			// Remove .wtg when empty; a leftover user file keeps it and surfaces
			// later when the workspace root is removed.
			_ = f.Remove(LocalStateDir(localDir))
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("delete space %q: %w", name, err)
		}
	}

	removedLegacy := false
	if lerr := f.Remove(legacyPath(name)); lerr == nil {
		removedLegacy = true
	} else if !errors.Is(lerr, fs.ErrNotExist) {
		return fmt.Errorf("delete legacy state %q: %w", name, lerr)
	}

	removedIndex, err := removeIndex(name, f)
	if err != nil {
		// The index is only a cache; a failed index update must not undo a
		// successful state deletion.
		removedIndex = false
	}
	if !removedLocal && !removedLegacy && !indexed && !removedIndex {
		return errNotFound(name)
	}
	return nil
}

// Reindex rebuilds the XDG index from spaces.root_dir's local state files and
// returns how many workspaces were indexed. Duplicate names are an error.
func Reindex(fsys ...trace.FS) (int, error) {
	f := fsOf(fsys...)
	root := SpacesRoot()
	idx := &indexFile{SchemaVersion: SchemaVersion, Workspaces: map[string]indexEntry{}}
	if root != "" {
		children, err := os.ReadDir(root)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, fmt.Errorf("scan spaces root %s: %w", root, err)
		}
		for _, child := range children {
			if !child.IsDir() {
				continue
			}
			dir := filepath.Join(root, child.Name())
			sp, err := readLocalSpace(dir, child.Name())
			if err != nil {
				continue
			}
			if prev, ok := idx.Workspaces[sp.Name]; ok {
				return 0, fmt.Errorf("duplicate workspace name %q at %s and %s", sp.Name, prev.Path, dir)
			}
			idx.Workspaces[sp.Name] = indexEntry{Path: dir, CreatedAt: sp.CreatedAt}
		}
	}
	indexMu.Lock()
	defer indexMu.Unlock()
	if err := writeIndex(idx, f); err != nil {
		return 0, err
	}
	return len(idx.Workspaces), nil
}

// ForgetResult reports what Forget removed.
type ForgetResult struct {
	// Index reports whether the XDG index entry was removed.
	Index bool
	// Legacy reports whether a legacy state file was removed because the
	// workspace directory it points at no longer exists.
	Legacy bool
	// LegacyKept names a legacy state file that was kept because the workspace
	// directory it points at still exists; it is empty when there is no legacy
	// file or it cannot be read.
	LegacyKept string
}

// Forget removes a workspace from the index without touching its files. A
// legacy state file (ADR 0045 D4) is removed as well when the workspace
// directory it points at no longer exists, so a hand-deleted workspace stops
// being discovered; a legacy file for a workspace that still exists is kept
// for `wtg state migrate`. Returns what was removed.
func Forget(name string, fsys ...trace.FS) (ForgetResult, error) {
	f := fsOf(fsys...)
	res := ForgetResult{}

	index, err := removeIndex(name, f)
	if err != nil {
		return res, err
	}
	res.Index = index

	sp, readErr := readLegacySpace(name)
	switch {
	case readErr == nil:
		info, statErr := os.Stat(sp.Path)
		switch {
		case statErr == nil && info.IsDir():
			res.LegacyKept = legacyPath(name)
		case errors.Is(statErr, fs.ErrNotExist):
			if rmErr := f.Remove(legacyPath(name)); rmErr == nil {
				res.Legacy = true
			} else if !errors.Is(rmErr, fs.ErrNotExist) {
				return res, fmt.Errorf("forget legacy state %q: %w", name, rmErr)
			}
		}
	case errors.Is(readErr, fs.ErrNotExist):
		// no legacy file: nothing to clean up
	default:
		// an unreadable legacy file is left alone
	}
	return res, nil
}

// MigrateEntry reports the outcome of migrating one legacy workspace file.
type MigrateEntry struct {
	Name       string
	LegacyPath string
	LocalPath  string
	Outcome    string // migrated, would migrate, missing directory, kept local, conflict, failed
	Message    string
}

// Migrate copies every legacy XDG state file into its workspace's .wtg state
// and updates the index, leaving legacy files in place for one release
// (ADR 0045 D4). Workspaces with a missing directory keep their legacy file.
func Migrate(fsys ...trace.FS) ([]MigrateEntry, error) {
	f := fsOf(fsys...)
	dry := trace.IsDryRun(f)
	files, err := os.ReadDir(DataDir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read legacy state dir: %w", err)
	}
	names := make([]string, 0, len(files))
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".yaml") {
			continue
		}
		names = append(names, strings.TrimSuffix(file.Name(), ".yaml"))
	}
	sort.Strings(names)

	var report []MigrateEntry
	for _, name := range names {
		entry := MigrateEntry{Name: name, LegacyPath: legacyPath(name)}
		sp, readErr := readLegacySpace(name)
		if readErr != nil {
			entry.Outcome = "failed"
			entry.Message = readErr.Error()
			report = append(report, entry)
			continue
		}
		entry.LocalPath = LocalStatePath(sp.Path)
		info, statErr := os.Stat(sp.Path)
		if statErr != nil || !info.IsDir() {
			entry.Outcome = "missing directory"
			entry.Message = "kept legacy file; restore the workspace or run `wtg state forget " + name + "`"
			report = append(report, entry)
			continue
		}
		if local, lerr := readLocalSpace(sp.Path, name); lerr == nil {
			if spacesEqual(local, sp) {
				entry.Outcome = "kept local"
				entry.Message = "local state already matches"
			} else {
				entry.Outcome = "conflict"
				entry.Message = "local state wins; legacy file kept for one release"
			}
			_ = updateIndex(local.Name, sp.Path, local.CreatedAt, f)
			report = append(report, entry)
			continue
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			entry.Outcome = "failed"
			entry.Message = lerr.Error()
			report = append(report, entry)
			continue
		}
		if err := Save(sp, f); err != nil {
			entry.Outcome = "failed"
			entry.Message = err.Error()
			report = append(report, entry)
			continue
		}
		if dry {
			entry.Outcome = "would migrate"
		} else {
			entry.Outcome = "migrated"
		}
		entry.Message = "legacy file left in place for one release"
		report = append(report, entry)
	}
	return report, nil
}
