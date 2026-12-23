package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/suhlig/wtg/internal/trace"
	"go.yaml.in/yaml/v3"
)

// KeptBranchesSchemaVersion is the schema version of the kept-branch ledger.
const KeptBranchesSchemaVersion = 1

// KeptBranch is one branch left behind by a workspace removal whose work is
// neither in its effective base nor on any remote (ADR 0046 D3). The ledger is
// a user-local reminder, never the source of truth: the branch itself stays
// in git.
type KeptBranch struct {
	RepoPath   string    `yaml:"repo_path"`
	RepoName   string    `yaml:"repo_name,omitempty"`
	Remote     string    `yaml:"remote,omitempty"` // origin URL when present
	Branch     string    `yaml:"branch"`
	Tip        string    `yaml:"tip"`
	Base       string    `yaml:"base,omitempty"` // effective base ref, e.g. origin/main
	Workspace  string    `yaml:"workspace"`
	RecordedAt time.Time `yaml:"recorded_at"`
	LastState  string    `yaml:"last_state"`
}

type keptBranchesFile struct {
	SchemaVersion int          `yaml:"schema_version"`
	Branches      []KeptBranch `yaml:"branches"`
}

var keptMu sync.Mutex

// KeptBranchesPath returns the ledger path:
// $XDG_STATE_HOME/wtg/kept-branches.yaml.
func KeptBranchesPath() string {
	return filepath.Join(StateRoot(), "kept-branches.yaml")
}

func readKeptUnlocked() ([]KeptBranch, error) {
	data, err := os.ReadFile(KeptBranchesPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read kept-branches ledger: %w", err)
	}
	var file keptBranchesFile
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse kept-branches ledger %s: %w", KeptBranchesPath(), err)
	}
	return file.Branches, nil
}

func writeKeptUnlocked(branches []KeptBranch, f trace.FS) error {
	file := keptBranchesFile{SchemaVersion: KeptBranchesSchemaVersion, Branches: branches}
	data, err := yaml.Marshal(&file)
	if err != nil {
		return fmt.Errorf("marshal kept-branches ledger: %w", err)
	}
	if err := f.MkdirAll(StateRoot(), 0o750); err != nil {
		return fmt.Errorf("create state dir: %w", err)
	}
	if err := f.WriteFile(KeptBranchesPath(), data, 0o600); err != nil {
		return fmt.Errorf("write kept-branches ledger: %w", err)
	}
	return nil
}

// ReadKeptBranches returns the entries in the ledger, or nil when the ledger
// does not exist.
func ReadKeptBranches() ([]KeptBranch, error) {
	keptMu.Lock()
	defer keptMu.Unlock()
	return readKeptUnlocked()
}

// ReplaceKeptBranches replaces the whole ledger. It is used by reconciliation
// to drop resolved entries.
func ReplaceKeptBranches(branches []KeptBranch, fsys ...trace.FS) error {
	keptMu.Lock()
	defer keptMu.Unlock()
	return writeKeptUnlocked(branches, fsOf(fsys...))
}

// RecordKeptBranches adds or updates entries. An entry for the same repository
// and branch updates its tip, timestamp, and state instead of duplicating
// (ADR 0046 D3). It returns the number of entries written.
func RecordKeptBranches(add []KeptBranch, fsys ...trace.FS) (int, error) {
	if len(add) == 0 {
		return 0, nil
	}
	keptMu.Lock()
	defer keptMu.Unlock()
	existing, err := readKeptUnlocked()
	if err != nil {
		return 0, err
	}
	for _, e := range add {
		key := canonicalPath(e.RepoPath)
		replaced := false
		for i := range existing {
			if canonicalPath(existing[i].RepoPath) == key && existing[i].Branch == e.Branch {
				existing[i] = e
				replaced = true
				break
			}
		}
		if !replaced {
			existing = append(existing, e)
		}
	}
	if err := writeKeptUnlocked(existing, fsOf(fsys...)); err != nil {
		return 0, err
	}
	return len(add), nil
}

// ForgetKeptBranch removes entries matching repo and branch without touching
// the branch itself. It reports whether an entry was removed.
func ForgetKeptBranch(repo, branch string, fsys ...trace.FS) (bool, error) {
	keptMu.Lock()
	defer keptMu.Unlock()
	existing, err := readKeptUnlocked()
	if err != nil {
		return false, err
	}
	kept := make([]KeptBranch, 0, len(existing))
	removed := false
	for _, e := range existing {
		if e.Branch == branch && keptRepoMatches(e, repo) {
			removed = true
			continue
		}
		kept = append(kept, e)
	}
	if !removed {
		return false, nil
	}
	if err := writeKeptUnlocked(kept, fsOf(fsys...)); err != nil {
		return false, err
	}
	return true, nil
}

// keptRepoMatches reports whether repo names e's repository: the full path,
// the short name, or the path's base name.
func keptRepoMatches(e KeptBranch, repo string) bool {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return false
	}
	if e.RepoName != "" && e.RepoName == repo {
		return true
	}
	if canonicalPath(e.RepoPath) == canonicalPath(repo) {
		return true
	}
	return filepath.Base(e.RepoPath) == repo
}
