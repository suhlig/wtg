package cmd

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
)

// deleteRunner builds a testRunner for delete scenarios. statusFn is called for
// each worktree path to check dirty/unpushed state.
func deleteRunner(statusFn func(string) (git.RepoStatus, error)) *testRunner {
	return &testRunner{
		statusFn:         statusFn,
		worktreeRemoveFn: func(_, _ string, _ bool) error { return nil },
	}
}

func cleanStatus(_ string) (git.RepoStatus, error) {
	return git.RepoStatus{}, nil
}

// --- space not found ---

func TestRunSpaceDelete_SpaceNotFound(t *testing.T) {
	isolateState(t)
	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "nonexistent"}, &bytes.Buffer{}, &out)
	if err == nil {
		t.Fatal("expected error when space does not exist")
	}
}

// --- clean delete, no branch removal ---

func TestRunSpaceDelete_RemovesWorktrees(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api", "frontend"}, root)

	var removed []string
	r := deleteRunner(cleanStatus)
	r.worktreeRemoveFn = func(_, worktreePath string, _ bool) error {
		removed = append(removed, worktreePath)
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if len(removed) != 2 {
		t.Errorf("expected 2 worktree removes, got %d", len(removed))
	}
	// State should be gone.
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted after successful delete")
	}
}

func TestRunSpaceDelete_NotForced_WhenClean(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	var usedForce bool
	r := deleteRunner(cleanStatus)
	r.worktreeRemoveFn = func(_, _ string, force bool) error {
		usedForce = force
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if usedForce {
		t.Error("WorktreeRemove should not use force when worktrees are clean")
	}
}

// --- dirty / unpushed prompts ---

func TestRunSpaceDelete_DirtyWorktree_UserDeclines(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	dirtyStatus := func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}}, nil
	}
	r := deleteRunner(dirtyStatus)

	var out bytes.Buffer
	// "n\n" → user declines
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("n\n"), &out)
	if err == nil || !strings.Contains(err.Error(), "aborted: nothing deleted") {
		t.Fatalf("declined prompt must exit non-zero with 'aborted: nothing deleted', got %v", err)
	}
	// State should still exist (nothing deleted).
	if _, err := state.Load("feat"); err != nil {
		t.Error("state should not be deleted when user declines")
	}
	if !strings.Contains(out.String(), "uncommitted changes") {
		t.Errorf("output should mention uncommitted changes: %q", out.String())
	}
}

func TestRunSpaceDelete_DirtyWorktree_UserConfirms(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	dirtyStatus := func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}}, nil
	}
	var usedForce bool
	r := deleteRunner(dirtyStatus)
	r.worktreeRemoveFn = func(_, _ string, force bool) error {
		usedForce = force
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("y\n"), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !usedForce {
		t.Error("WorktreeRemove should use force when user confirms despite dirty state")
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted after confirmed delete")
	}
}

func TestRunSpaceDelete_UnpushedCommits_Warned(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	r := deleteRunner(func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Branch: "feat"}, nil
	})
	r.commitsOnNoRemoteFn = func(_, ref string) (int, error) {
		if ref != "refs/heads/feat" {
			t.Errorf("unexpected ref %q", ref)
		}
		return 2, nil
	}

	var out bytes.Buffer
	_ = RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("n\n"), &out)
	if !strings.Contains(out.String(), "unpushed") {
		t.Errorf("output should mention unpushed commits: %q", out.String())
	}
}

// --- branch deletion ---

func TestRunSpaceDelete_DeleteBranch(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "mybranch", spacePath, []string{"api"}, root)

	var deletedBranch string
	var deletedForce bool
	r := deleteRunner(cleanStatus)
	r.branchDeleteFn = func(_, branch string, force bool) error {
		deletedBranch = branch
		deletedForce = force
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if deletedBranch != "mybranch" {
		t.Errorf("expected branch mybranch to be deleted, got %q", deletedBranch)
	}
	if !deletedForce {
		t.Error("-d uses git branch -D internally once the commits-on-no-remote check passed (ADR 0019 D11 Q1)")
	}
}

// failingRootFS makes Remove fail for one path (the workspace root) while
// delegating everything else to the wrapped filesystem.
type failingRootFS struct {
	trace.FS
	root string
	err  error
}

func (f *failingRootFS) Remove(path string) error {
	if path == f.root {
		return f.err
	}
	return f.FS.Remove(path)
}

func TestRunSpaceDelete_RootRemovalFailureRestoresState(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, t.TempDir())

	fs := &failingRootFS{FS: trace.NewOsFS(nil), root: spacePath, err: errors.New("directory not empty")}
	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out, fs)
	if err == nil || !strings.Contains(err.Error(), "could not remove workspace root") {
		t.Fatalf("expected root removal failure, got %v", err)
	}
	if _, loadErr := state.Load("feat"); loadErr != nil {
		t.Fatalf("state must be restored so the delete stays resumable: %v", loadErr)
	}

	// A rerun finishes the deletion.
	out.Reset()
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("rerun must finish the deletion: %v\n%s", err, out.String())
	}
	if _, statErr := os.Stat(spacePath); !os.IsNotExist(statErr) {
		t.Errorf("workspace root should be gone after the rerun: %v", statErr)
	}
}

func TestRunSpaceDelete_RootFailureAfterLeftoversIsResumable(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, t.TempDir())
	if err := os.WriteFile(filepath.Join(spacePath, "notes.txt"), []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}

	fs := &failingRootFS{FS: trace.NewOsFS(nil), root: spacePath, err: errors.New("boom")}
	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{
		Name: "feat", Yes: true, DeleteLeftovers: true,
	}, &bytes.Buffer{}, &out, fs)
	if err == nil {
		t.Fatal("expected root removal failure")
	}
	if _, statErr := os.Stat(filepath.Join(spacePath, "notes.txt")); !os.IsNotExist(statErr) {
		t.Errorf("consented leftover should already be removed: %v", statErr)
	}
	if _, loadErr := state.Load("feat"); loadErr != nil {
		t.Fatalf("state must survive a root removal failure: %v", loadErr)
	}

	// The leftover is gone, so the rerun needs no second consent.
	out.Reset()
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("rerun must finish without --delete-leftovers: %v\n%s", err, out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_RefusedWhenCommitsOnNoRemote(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "mybranch", t.TempDir(), []string{"api"}, t.TempDir())

	r := deleteRunner(cleanStatus)
	r.commitsOnNoRemoteFn = func(_, _ string) (int, error) { return 1, nil }
	// branchDeleteFn intentionally not set: BranchDelete must not be called.

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out)
	if err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist on no remote") {
		t.Errorf("expected refusal message, got %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_LocalIntegrationAllowsDelete(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())

	r := deleteRunner(cleanStatus)
	r.commitsOnNoRemoteFn = func(_, _ string) (int, error) { return 1, nil }
	r.checkLocalIntegrateFn = func(_, base, branchRef string) (string, string, bool, error) {
		if base != "" || branchRef != "refs/heads/feat" {
			t.Errorf("CheckLocalIntegration(base=%q, branch=%q), want empty base and refs/heads/feat", base, branchRef)
		}
		return "main", "branch is an ancestor of base", true, nil
	}
	var deleted bool
	r.branchDeleteFn = func(_, branch string, force bool) error {
		deleted = true
		if branch != "feat" || !force {
			t.Errorf("BranchDelete(%q, force=%v), want (feat, true)", branch, force)
		}
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !deleted {
		t.Error("a branch integrated into its local base is safe to delete")
	}
	if !strings.Contains(out.String(), "integrated into main") {
		t.Errorf("row should name the local integration, got %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_LocalOnlyMessage(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())

	r := deleteRunner(cleanStatus)
	r.commitsOnNoRemoteFn = func(_, _ string) (int, error) { return 2, nil }
	r.remotesListFn = func(string) ([]string, error) { return nil, nil }
	// branchDeleteFn intentionally unset: the branch must be kept.

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist only locally (no remote configured)") {
		t.Errorf("local-only repo should be named, got %q", out.String())
	}
}

func TestRunSpaceDelete_WarnsAboutOtherCheckedOutBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())

	r := deleteRunner(func(_ string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "scratch"}, nil })
	r.commitsOnNoRemoteFn = func(_, ref string) (int, error) {
		if ref == "refs/heads/scratch" {
			return 3, nil
		}
		return 0, nil
	}
	var out bytes.Buffer
	_ = RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("n\n"), &out)
	if !strings.Contains(out.String(), "3 unpushed commit(s) on scratch") {
		t.Errorf("expected warning for the checked-out branch, got %q", out.String())
	}
}

func TestRunSpaceDelete_NoTerminal_RefusesWithoutYes(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := deleteRunner(func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}}, nil
	})
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", NoTerminal: true}, strings.NewReader("y\n"), &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected a refusal that mentions --yes, got %v", err)
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("nothing may be deleted")
	}
}

func TestRunSpaceDelete_Yes_SkipsPrompt(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := deleteRunner(func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}}, nil
	})
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true, NoTerminal: true}, strings.NewReader(""), &bytes.Buffer{}); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted with --yes")
	}
}

// --- always.secrets safety (ADR 0019 D11, change 5) ---

func TestRunSpaceDelete_ChangedSecret_KeepsRepoAndFails(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api", "web"}, root)
	for _, repo := range []string{"api", "web"} {
		if err := os.MkdirAll(filepath.Join(root, repo), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(spacePath, repo), 0o750); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(root, repo, ".env.local"), []byte("A=1\n"), 0o600)
		_ = os.WriteFile(filepath.Join(spacePath, repo, ".env.local"), []byte("A=1\n"), 0o600)
	}
	// api's copy was edited after it was seeded.
	_ = os.WriteFile(filepath.Join(spacePath, "api", ".env.local"), []byte("A=2\n"), 0o600)

	var removed []string
	r := deleteRunner(cleanStatus)
	r.worktreeRemoveFn = func(_, wt string, _ bool) error {
		removed = append(removed, filepath.Base(wt))
		return os.RemoveAll(wt)
	}
	cfg := &config.Config{Always: config.AlwaysConfig{Secrets: []string{".env.local"}}}

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), cfg, r, nil, SpaceDeleteArgs{Name: "feat", ForceBranch: false, Yes: true}, &bytes.Buffer{}, &out)
	if err == nil {
		t.Fatal("expected a non-zero exit when a repo is kept")
	}
	if len(removed) != 1 || removed[0] != "web" {
		t.Errorf("only the unchanged repo may be removed, got %v", removed)
	}
	if !strings.Contains(out.String(), ".env.local differs from the main clone") {
		t.Errorf("expected a kept line, got %q", out.String())
	}
	sp, loadErr := state.Load("feat")
	if loadErr != nil {
		t.Fatalf("state must remain: %v", loadErr)
	}
	if len(sp.Repos) != 1 || sp.Repos[0].Name != "api" {
		t.Errorf("state must list only the kept repo, got %+v", sp.Repos)
	}

	// Once the copy is reconciled, a second run finishes the job.
	_ = os.WriteFile(filepath.Join(root, "api", ".env.local"), []byte("A=2\n"), 0o600)
	if err := RunSpaceDelete(t.Context(), cfg, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be gone after the second run")
	}
}

func TestRunSpaceDelete_SecretSourceMissing_Keeps(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)
	_ = os.MkdirAll(filepath.Join(spacePath, "api"), 0o750)
	_ = os.WriteFile(filepath.Join(spacePath, "api", ".env.local"), []byte("A=1\n"), 0o600)
	cfg := &config.Config{Always: config.AlwaysConfig{Secrets: []string{".env.local"}}}
	if err := RunSpaceDelete(t.Context(), cfg, deleteRunner(cleanStatus), nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &bytes.Buffer{}); err == nil {
		t.Fatal("the worktree holds the only copy: delete must keep the repo and fail")
	}
}

func TestRunSpaceDelete_SecretCopyMissingInWorktree_Deletes(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, root)
	_ = os.MkdirAll(filepath.Join(root, "api"), 0o750)
	_ = os.WriteFile(filepath.Join(root, "api", ".env.local"), []byte("A=1\n"), 0o600)
	cfg := &config.Config{Always: config.AlwaysConfig{Secrets: []string{".env.local"}}}
	if err := RunSpaceDelete(t.Context(), cfg, deleteRunner(cleanStatus), nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &bytes.Buffer{}); err != nil {
		t.Fatalf("a missing copy loses nothing: %v", err)
	}
}

func TestRunSpaceDelete_ForceBranch(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "mybranch", spacePath, []string{"api"}, root)

	var deletedForce bool
	r := deleteRunner(cleanStatus)
	r.branchDeleteFn = func(_, _ string, force bool) error {
		deletedForce = force
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", ForceBranch: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !deletedForce {
		t.Error("-D should force-delete branch")
	}
}

func TestRunSpaceDelete_BranchDeleteFailure_StateStillDeleted(t *testing.T) {
	// BranchDelete fails (e.g. unmerged with -d) → SymWarn, but state is deleted
	// because the worktree was already removed successfully.
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	r := deleteRunner(cleanStatus)
	r.branchDeleteFn = func(_, _ string, _ bool) error {
		return fmt.Errorf("branch not fully merged")
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete should succeed when only branch deletion fails: %v", err)
	}
	// State should still be deleted — the worktree is gone.
	if _, stateErr := state.Load("feat"); stateErr == nil {
		t.Error("state should be deleted even when branch deletion fails")
	}
	// Output should indicate the branch issue.
	if !strings.Contains(out.String(), "branch not deleted") {
		t.Errorf("output should mention branch not deleted: %q", out.String())
	}
}

func TestRunSpaceDelete_NoBranchDelete_WhenNoFlag(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	r := deleteRunner(cleanStatus)
	// branchDeleteFn intentionally not set — panics if called unexpectedly.

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
}

// --- multi-repo behaviour ---

func TestRunSpaceDelete_PartialFailure_StatePreserved(t *testing.T) {
	// First repo removed OK, second fails → hadError=true, state preserved.
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api", "frontend"}, root)

	callCount := 0
	r := deleteRunner(cleanStatus)
	// The worktrees exist; the second removal fails although the directory is
	// there, so the missing-worktree fallback must not kick in.
	for _, name := range []string{"api", "frontend"} {
		if err := os.MkdirAll(filepath.Join(spacePath, name), 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
	}
	r.worktreeRemoveFn = func(_, _ string, _ bool) error {
		callCount++
		if callCount == 2 {
			return fmt.Errorf("locked")
		}
		return nil
	}

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out)
	if err == nil {
		t.Fatal("expected error when one worktree removal fails")
	}
	// State must survive because one worktree could not be removed.
	if _, stateErr := state.Load("feat"); stateErr != nil {
		t.Error("state should be preserved on partial failure")
	}
	// Both repos should appear in output.
	got := out.String()
	if !strings.Contains(got, "api") || !strings.Contains(got, "frontend") {
		t.Errorf("output should show both repos: %q", got)
	}
}

func TestRunSpaceDelete_MixedDirtyClean_PromptFires(t *testing.T) {
	// One repo dirty, one clean → prompt shown, both removed with force on confirm.
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api", "frontend"}, root)

	statusCalls := map[string]git.RepoStatus{
		"api":      {Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}},
		"frontend": {},
	}
	statusFn := func(path string) (git.RepoStatus, error) {
		for name, st := range statusCalls {
			if strings.Contains(path, name) {
				return st, nil
			}
		}
		return git.RepoStatus{}, nil
	}

	var forcedPaths []string
	r := &testRunner{
		statusFn: statusFn,
		worktreeRemoveFn: func(_, worktreePath string, force bool) error {
			if force {
				forcedPaths = append(forcedPaths, worktreePath)
			}
			return nil
		},
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("y\n"), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	// Both repos should be removed with force=true since any warning triggers force.
	if len(forcedPaths) != 2 {
		t.Errorf("expected both repos removed with force, got %d: %v", len(forcedPaths), forcedPaths)
	}
}

func TestRunSpaceDelete_StatusError_SkippedSilently(t *testing.T) {
	// A status error that is not a missing worktree (e.g. a git hiccup) is
	// skipped silently: no warning, no prompt, delete proceeds. A missing
	// worktree directory is reported instead — see the MissingWorktree tests.
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)
	if err := os.MkdirAll(filepath.Join(spacePath, "api"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	r := &testRunner{
		statusFn: func(_ string) (git.RepoStatus, error) { return git.RepoStatus{}, fmt.Errorf("no such path") },
		// A successful removal also removes the directory, as git does.
		worktreeRemoveFn: func(_, worktreePath string, _ bool) error { return os.RemoveAll(worktreePath) },
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	// No prompt should have been written (no warnings).
	if strings.Contains(out.String(), "[y/N]") {
		t.Errorf("should not prompt when status errors are skipped: %q", out.String())
	}
}

func TestRunSpaceDelete_EmptySpace_DeletesState(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted for empty space")
	}
}

func TestRunSpaceDelete_DryRun(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	dirtyStatus := func(_ string) (git.RepoStatus, error) {
		return git.RepoStatus{Files: []git.FileStatus{{Path: "a.go", Index: 'M'}}}, nil
	}
	r := &testRunner{
		statusFn: dirtyStatus,
		worktreeRemoveFn: func(_, _ string, _ bool) error {
			return nil
		},
	}

	rec := trace.NewRecorder(true)
	fs := trace.NewOsFS(rec)

	var out bytes.Buffer
	// Empty reader — if it prompts, it would fail or decline
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out, fs); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}

	got := out.String()
	if !strings.Contains(got, "would ask: Delete workspace anyway?") {
		t.Errorf("expected 'would ask' in output, got: %q", got)
	}
	if !strings.Contains(got, "would remove worktree") {
		t.Errorf("expected 'would remove worktree' in output, got: %q", got)
	}
	// State should still exist because FS was in dry-run mode
	if _, err := state.Load("feat"); err != nil {
		t.Errorf("state should still exist after dry-run delete: %v", err)
	}
}

// --- go.work / go.work.sum cleanup ---

func TestRunSpaceDelete_RemovesGoWorkAndSum(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	sp := makeSpace(t, "feat", "feat", spacePath, nil, "")
	sp.GoWorkspace = true
	if err := state.Save(sp); err != nil {
		t.Fatalf("state.Save: %v", err)
	}

	// Write both files so os.Remove has something to delete.
	goWork := filepath.Join(spacePath, "go.work")
	goWorkSum := filepath.Join(spacePath, "go.work.sum")
	if err := os.WriteFile(goWork, []byte("go 1.24\n"), 0o644); err != nil {
		t.Fatalf("write go.work: %v", err)
	}
	if err := os.WriteFile(goWorkSum, []byte(""), 0o644); err != nil {
		t.Fatalf("write go.work.sum: %v", err)
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if _, err := os.Stat(goWork); err == nil {
		t.Error("go.work should be removed on space delete")
	}
	if _, err := os.Stat(goWorkSum); err == nil {
		t.Error("go.work.sum should be removed on space delete")
	}
}

// --- error handling ---

func TestRunSpaceDelete_WorktreeRemoveError_StatePreserved(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, root)

	// The worktree exists; removal fails although the directory is there, so
	// the missing-worktree fallback must not kick in.
	if err := os.MkdirAll(filepath.Join(spacePath, "api"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	r := deleteRunner(cleanStatus)
	r.worktreeRemoveFn = func(_, _ string, _ bool) error {
		return fmt.Errorf("locked worktree")
	}

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out)
	if err == nil {
		t.Fatal("expected error when worktree removal fails")
	}
	// State must not be deleted.
	if _, stateErr := state.Load("feat"); stateErr != nil {
		t.Error("state should be preserved when worktree removal fails")
	}
	if !strings.Contains(out.String(), "locked worktree") {
		t.Errorf("output should mention the error: %q", out.String())
	}
}

// --- always.files cleanup ---

func TestRunSpaceDelete_AlwaysFiles_RemovedBeforeDirectoryDelete(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")

	// Seed a file that simulates what wtg new would have copied.
	seeded := filepath.Join(spacePath, "CLAUDE.md")
	if err := os.WriteFile(seeded, []byte("context\n"), 0o644); err != nil {
		t.Fatalf("write seeded file: %v", err)
	}

	// Use a config that lists the source path (basename must match the seeded file).
	srcPath := filepath.Join(t.TempDir(), "CLAUDE.md")
	cfg := &config.Config{
		Always: config.AlwaysConfig{Files: []string{srcPath}},
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), cfg, &testRunner{}, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}

	// The seeded file should be gone.
	if _, err := os.Stat(seeded); err == nil {
		t.Error("always.files copy should be removed on space delete")
	}
	// No warning about non-empty directory should appear.
	if strings.Contains(out.String(), "directory not empty") {
		t.Errorf("space directory should be removable after always.files cleanup: %q", out.String())
	}
}

func TestRunSpaceDelete_PrunesNestedWorktreeDirs(t *testing.T) {
	// A repo whose short name contains slashes leaves org/group directories
	// behind once its worktree is removed. Delete must prune those so the space
	// root can be removed without a "directory not empty" warning.
	isolateState(t)
	root := t.TempDir()
	spacePath := t.TempDir()
	nested := filepath.Join(spacePath, "github.com", "suhlig", "dspictl")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("mkdir nested: %v", err)
	}
	makeSpace(t, "feat", "feat", spacePath, []string{"github.com/suhlig/dspictl"}, root)

	r := deleteRunner(cleanStatus)
	// Simulate git worktree remove: only the leaf worktree dir disappears.
	r.worktreeRemoveFn = func(_, worktreePath string, _ bool) error {
		return os.Remove(worktreePath)
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if strings.Contains(out.String(), "directory not empty") {
		t.Errorf("space directory should be removable after pruning nested dirs: %q", out.String())
	}
	// Intermediate org/group dirs and the space root should all be gone.
	if _, err := os.Stat(filepath.Join(spacePath, "github.com", "suhlig")); !os.IsNotExist(err) {
		t.Errorf("expected nested dir to be pruned: %v", err)
	}
	if _, err := os.Stat(spacePath); !os.IsNotExist(err) {
		t.Errorf("space root should be removed: %v", err)
	}
}

// --- a merged PR excuses commits on no remote (ADR 0019 D12) ---

// mergedPRTip is both the head commit of the merged PR and the tip of the
// local branch in these tests; newerLocalTip is a commit made after the merge.
const (
	mergedPRTip   = "abc1234"
	newerLocalTip = "def5678"
)

// mergedPRRunner is a delete runner whose workspace branch has one commit that
// exists on no remote, and whose origin is a GitHub remote.
func mergedPRRunner() *testRunner {
	r := deleteRunner(cleanStatus)
	r.commitsOnNoRemoteFn = func(_, _ string) (int, error) { return 1, nil }
	r.remoteURLFn = func(_, _ string) (string, error) { return "git@github.com:owner/api.git", nil }
	r.resolveRefFn = func(_, _ string) (string, error) { return mergedPRTip, nil }
	return r
}

func TestRunSpaceDelete_DeleteBranch_MergedPR(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	r := mergedPRRunner()
	var deleted bool
	r.branchDeleteFn = func(_, branch string, force bool) error {
		deleted = true
		if branch != "feat" || !force {
			t.Errorf("BranchDelete(%q, force=%v), want (feat, true)", branch, force)
		}
		return nil
	}
	gh := &fakeGH{
		prStates:   map[string]string{"owner/api/feat": "MERGED"},
		prHeadOIDs: map[string]string{"owner/api/feat": mergedPRTip},
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, gh, SpaceDeleteArgs{Name: "feat", DeleteBranch: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("a merged PR makes the branch safe to delete: %v", err)
	}
	if !deleted {
		t.Error("the branch should be deleted")
	}
	if strings.Contains(out.String(), "unpushed commit") {
		t.Errorf("a merged PR must not be reported as unpushed work: %q", out.String())
	}
	if !strings.Contains(out.String(), "PR #7 merged") {
		t.Errorf("the row should name the merged PR, got %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_CommitsAfterTheMergeKeepBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	// The merged PR's head is abc1234; the branch has a commit on top of it,
	// which the merge does not contain. Deleting the branch would lose it.
	r := mergedPRRunner()
	r.resolveRefFn = func(_, _ string) (string, error) { return newerLocalTip, nil }
	gh := &fakeGH{
		prStates:   map[string]string{"owner/api/feat": "MERGED"},
		prHeadOIDs: map[string]string{"owner/api/feat": mergedPRTip},
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, gh, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist on no remote") {
		t.Errorf("a commit made after the merge must keep the branch: %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_ClosedPRKeepsBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	r := mergedPRRunner()
	gh := &fakeGH{
		prStates:   map[string]string{"owner/api/feat": "CLOSED"},
		prHeadOIDs: map[string]string{"owner/api/feat": mergedPRTip},
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, gh, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist on no remote") {
		t.Errorf("a closed PR is not a merge; the branch must be kept: %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_NoPRKeepsBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	r := mergedPRRunner()
	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, &fakeGH{}, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist on no remote") {
		t.Errorf("without a PR the branch must be kept: %q", out.String())
	}
}

func TestRunSpaceDelete_DeleteBranch_PRLookupFailureKeepsBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	r := mergedPRRunner()
	gh := &fakeGH{findStateErr: fmt.Errorf("gh is unavailable")}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, gh, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "exist on no remote") {
		t.Errorf("a failed lookup must keep the branch: %q", out.String())
	}
}

func TestRunSpaceDelete_ForceBranchSkipsPRLookup(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, t.TempDir())

	r := mergedPRRunner()
	// remoteURLFn would panic as a nil-lookup signal if gh were consulted: the
	// runner below has no PR path at all because -D deletes regardless.
	r.remoteURLFn = func(_, _ string) (string, error) {
		t.Error("gh must not be consulted with -D")
		return "", fmt.Errorf("unexpected")
	}
	r.branchDeleteFn = func(_, _ string, _ bool) error { return nil }

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, &fakeGH{
		prStates:   map[string]string{"owner/api/feat": "MERGED"},
		prHeadOIDs: map[string]string{"owner/api/feat": mergedPRTip},
	}, SpaceDeleteArgs{Name: "feat", ForceBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "branch deleted") {
		t.Errorf("-D deletes the branch, got %q", out.String())
	}
}

// --- worktree directory removed outside wtg ---

// git's error when asked to remove a worktree whose directory is gone.
var errNotAWorkingTree = errors.New("git worktree remove: exit 128: fatal: '<path>' is not a working tree")

func missingWorktreeRunner() *testRunner {
	r := deleteRunner(func(string) (git.RepoStatus, error) {
		return git.RepoStatus{}, errors.New("cannot change to '<path>': No such file or directory")
	})
	r.localBranchesFn = func(string) ([]string, error) { return nil, errors.New("not a working tree") }
	r.worktreeRemoveFn = func(_, _ string, _ bool) error { return errNotAWorkingTree }
	return r
}

func TestRunSpaceDelete_MissingWorktree_PruneAndContinue(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"api"}, t.TempDir())
	// makeSpace does not create worktree directories; the missing dir is the scenario.

	var pruned bool
	r := missingWorktreeRunner()
	r.worktreePruneFn = func(string) error { pruned = true; return nil }

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !pruned {
		t.Error("stale worktree metadata must be pruned")
	}
	if !strings.Contains(out.String(), "worktree already gone (metadata pruned)") {
		t.Errorf("expected the pruned-worktree outcome, got %q", out.String())
	}
	if !strings.Contains(out.String(), "worktree directory is missing") {
		t.Errorf("expected the pre-flight warning, got %q", out.String())
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted after a successful delete")
	}
}

func TestRunSpaceDelete_MissingWorktree_DeletesBranch(t *testing.T) {
	isolateState(t)
	repoRoot := t.TempDir()
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, repoRoot)

	r := missingWorktreeRunner()
	r.worktreePruneFn = func(string) error { return nil }
	r.commitsOnNoRemoteFn = func(_, _ string) (int, error) { return 0, nil }
	var deletedBranch bool
	r.branchDeleteFn = func(_, _ string, _ bool) error { deletedBranch = true; return nil }

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", DeleteBranch: true, Yes: true}, &bytes.Buffer{}, &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !deletedBranch {
		t.Error("-d should still delete the branch in the main clone")
	}
	if !strings.Contains(out.String(), "worktree already gone (metadata pruned), branch deleted") {
		t.Errorf("unexpected message: %q", out.String())
	}
}

func TestRunSpaceDelete_MissingWorktree_PruneFails(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())

	r := missingWorktreeRunner()
	r.worktreePruneFn = func(string) error { return errors.New("prune refused") }

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out)
	if err == nil || !strings.Contains(err.Error(), "could not be removed") {
		t.Fatalf("a failed prune must keep the state, got %v", err)
	}
	if !strings.Contains(out.String(), "prune worktree metadata") {
		t.Errorf("expected the prune failure, got %q", out.String())
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("state must be preserved when the worktree cannot be cleared")
	}
}

func TestRunSpaceDelete_MissingWorktree_DryRun(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())

	r := missingWorktreeRunner()
	r.worktreePruneFn = func(string) error { return nil }
	fs := trace.NewOsFS(trace.NewRecorder(true))

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, &bytes.Buffer{}, &out, fs); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	if !strings.Contains(out.String(), "would prune worktree metadata") {
		t.Errorf("expected plan wording, got %q", out.String())
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("state should still exist after dry-run delete")
	}
}
