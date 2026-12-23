package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/trace"
)

func isolateKeptState(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
}

func sampleKept(repo, branch, tip string) KeptBranch {
	return KeptBranch{
		RepoPath:   repo,
		RepoName:   filepath.Base(repo),
		Remote:     "git@github.com:example/api.git",
		Branch:     branch,
		Tip:        tip,
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC),
		LastState:  "unmerged, unpushed",
	}
}

func TestKeptBranches_MissingLedgerIsEmpty(t *testing.T) {
	isolateKeptState(t)
	entries, err := ReadKeptBranches()
	if err != nil {
		t.Fatalf("ReadKeptBranches: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %+v, want none", entries)
	}
}

func TestKeptBranches_RecordAndUpdate(t *testing.T) {
	isolateKeptState(t)
	repo := "/repos/api"
	n, err := RecordKeptBranches([]KeptBranch{sampleKept(repo, "feat", "aaa111")})
	if err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	if n != 1 {
		t.Fatalf("recorded = %d, want 1", n)
	}
	info, err := os.Stat(KeptBranchesPath())
	if err != nil {
		t.Fatalf("stat ledger: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o600 {
		t.Errorf("ledger mode = %o, want 600", got)
	}

	updated := sampleKept(repo, "feat", "bbb222")
	updated.LastState = "unmerged, unpushed (new)"
	if _, err := RecordKeptBranches([]KeptBranch{updated}); err != nil {
		t.Fatalf("RecordKeptBranches update: %v", err)
	}
	entries, err := ReadKeptBranches()
	if err != nil {
		t.Fatalf("ReadKeptBranches: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want 1 (updated, not duplicated)", len(entries))
	}
	if entries[0].Tip != "bbb222" || entries[0].LastState != "unmerged, unpushed (new)" {
		t.Errorf("entry not updated: %+v", entries[0])
	}
}

func TestKeptBranches_RecordMultipleBranches(t *testing.T) {
	isolateKeptState(t)
	repo := "/repos/api"
	if _, err := RecordKeptBranches([]KeptBranch{
		sampleKept(repo, "feat-a", "a1"),
		sampleKept(repo, "feat-b", "b1"),
	}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	entries, err := ReadKeptBranches()
	if err != nil {
		t.Fatalf("ReadKeptBranches: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("entries = %d, want 2", len(entries))
	}
}

func TestKeptBranches_Forget(t *testing.T) {
	isolateKeptState(t)
	repo := "/repos/api"
	if _, err := RecordKeptBranches([]KeptBranch{
		sampleKept(repo, "feat-a", "a1"),
		sampleKept(repo, "feat-b", "b1"),
	}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	removed, err := ForgetKeptBranch("api", "feat-a")
	if err != nil {
		t.Fatalf("ForgetKeptBranch: %v", err)
	}
	if !removed {
		t.Fatal("expected an entry to be removed")
	}
	entries, _ := ReadKeptBranches()
	if len(entries) != 1 || entries[0].Branch != "feat-b" {
		t.Errorf("entries = %+v, want only feat-b", entries)
	}
	removed, err = ForgetKeptBranch(repo, "missing")
	if err != nil || removed {
		t.Errorf("forget missing = %v, %v; want false, nil", removed, err)
	}
}

func TestKeptBranches_DryRunSkipsWrite(t *testing.T) {
	isolateKeptState(t)
	rec := trace.NewRecorder(true)
	f := trace.NewOsFS(rec)
	if _, err := RecordKeptBranches([]KeptBranch{sampleKept("/repos/api", "feat", "aaa")}, f); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	if _, err := os.Stat(KeptBranchesPath()); !os.IsNotExist(err) {
		t.Errorf("dry-run wrote the ledger: %v", err)
	}
}
