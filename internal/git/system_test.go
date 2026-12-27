package git_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/git/testhelper"
)

func runner() *git.SystemRunner { return git.New() }

// --- WorktreeList / WorktreeAdd / WorktreeRemove ---

func TestWorktreeAdd_NewBranch(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "feature", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}

	wts, err := r.WorktreeList(repo.Path)
	if err != nil {
		t.Fatalf("WorktreeList: %v", err)
	}

	resolvedWtPath, _ := filepath.EvalSymlinks(wtPath)
	var found bool
	for _, wt := range wts {
		resolvedPath, _ := filepath.EvalSymlinks(wt.Path)
		if resolvedPath == resolvedWtPath && wt.Branch == "feature" {
			found = true
		}
	}
	if !found {
		t.Errorf("worktree not found in list: %+v", wts)
	}
}

func TestWorktreeAdd_WithBase(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	// Add a second commit so we can branch from the first (parent) commit.
	repo.Commit("second commit")

	// Resolve the parent commit hash using exec.Command since run() is unexported.
	out, err := exec.Command("git", "-C", repo.Path, "rev-parse", "HEAD~1").Output()
	if err != nil {
		t.Fatalf("rev-parse HEAD~1: %v", err)
	}
	parentHash := strings.TrimSpace(string(out))

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "based", parentHash, true); err != nil {
		t.Fatalf("WorktreeAdd with base: %v", err)
	}

	// The worktree's HEAD should be at the parent, not the latest commit.
	wtOut, err := exec.Command("git", "-C", wtPath, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatalf("rev-parse wt HEAD: %v", err)
	}
	wtHEAD := strings.TrimSpace(string(wtOut))
	if wtHEAD != parentHash {
		t.Errorf("worktree HEAD: got %q, want parent %q", wtHEAD, parentHash)
	}
}

func TestWorktreeAdd_ExistingBranch(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	repo.CreateBranch("existing")

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "existing", "", false); err != nil {
		t.Fatalf("WorktreeAdd existing branch: %v", err)
	}

	wts, err := r.WorktreeList(repo.Path)
	if err != nil {
		t.Fatalf("WorktreeList: %v", err)
	}
	var found bool
	for _, wt := range wts {
		if wt.Branch == "existing" {
			found = true
		}
	}
	if !found {
		t.Error("worktree for existing branch not found")
	}
}

func TestWorktreeRemove(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "feature", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	if err := r.WorktreeRemove(repo.Path, wtPath, false); err != nil {
		t.Fatalf("WorktreeRemove: %v", err)
	}

	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Error("worktree directory still exists after remove")
	}
}

func TestWorktreePrune(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "feature", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	if err := os.RemoveAll(wtPath); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}

	infos, err := r.WorktreeList(repo.Path)
	if err != nil {
		t.Fatalf("WorktreeList: %v", err)
	}
	var listedBefore bool
	for _, info := range infos {
		if info.Path == wtPath {
			listedBefore = true
		}
	}
	if !listedBefore {
		t.Error("stale worktree metadata should be listed before the prune")
	}

	if err := r.WorktreePrune(repo.Path); err != nil {
		t.Fatalf("WorktreePrune: %v", err)
	}

	infos, err = r.WorktreeList(repo.Path)
	if err != nil {
		t.Fatalf("WorktreeList: %v", err)
	}
	for _, info := range infos {
		if info.Path == wtPath {
			t.Error("stale worktree metadata still listed after prune")
		}
	}
}

func TestWorktreeRemove_Force(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "feature", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	// Write an untracked file to make the worktree dirty, requiring --force.
	testhelper.RepoAt(t, wtPath).WriteFile("dirty.go", "package main\n")

	if err := r.WorktreeRemove(repo.Path, wtPath, true); err != nil {
		t.Fatalf("WorktreeRemove(force): %v", err)
	}
	if _, err := os.Stat(wtPath); !os.IsNotExist(err) {
		t.Error("worktree directory still exists after force remove")
	}
}

func TestWorktreeList_MainWorktree(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	wts, err := runner().WorktreeList(repo.Path)
	if err != nil {
		t.Fatalf("WorktreeList: %v", err)
	}
	if len(wts) != 1 {
		t.Fatalf("got %d worktrees, want 1", len(wts))
	}
	// git resolves symlinks in worktree paths; use EvalSymlinks to compare fairly
	// (on macOS /var is a symlink to /private/var).
	gotPath, _ := filepath.EvalSymlinks(wts[0].Path)
	wantPath, _ := filepath.EvalSymlinks(repo.Path)
	if gotPath != wantPath {
		t.Errorf("Path: got %q, want %q", wts[0].Path, repo.Path)
	}
	if wts[0].Branch != "main" {
		t.Errorf("Branch: got %q, want %q", wts[0].Branch, "main")
	}
}

// --- BranchExists / BranchDelete / BranchMerged ---

func TestBranchExists(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	exists, err := r.BranchExists(repo.Path, "main")
	if err != nil {
		t.Fatalf("BranchExists(main): %v", err)
	}
	if !exists {
		t.Error("main branch should exist")
	}

	exists, err = r.BranchExists(repo.Path, "no-such-branch")
	if err != nil {
		t.Fatalf("BranchExists(no-such-branch): %v", err)
	}
	if exists {
		t.Error("no-such-branch should not exist")
	}
}

func TestRemoteBranchExists(t *testing.T) {
	t.Parallel()
	local, remote := testhelper.InitWithRemote(t)
	r := runner()

	// Push a branch to the remote, but keep it remote-only in local.
	local.GitCmd("push", "origin", "main:refs/heads/remote-only")

	exists, err := r.RemoteBranchExists(local.Path, "remote-only")
	if err != nil {
		t.Fatalf("RemoteBranchExists(remote-only): %v", err)
	}
	if !exists {
		t.Error("remote-only branch should be detected as existing on remote")
	}

	// Local branch for it should not exist.
	localExists, err := r.BranchExists(local.Path, "remote-only")
	if err != nil {
		t.Fatalf("BranchExists(remote-only): %v", err)
	}
	if localExists {
		t.Error("remote-only branch should not appear as a local branch")
	}

	// Non-existent branch.
	exists, err = r.RemoteBranchExists(local.Path, "no-such-branch")
	if err != nil {
		t.Fatalf("RemoteBranchExists(no-such-branch): %v", err)
	}
	if exists {
		t.Error("no-such-branch should not exist on remote")
	}

	_ = remote
}

func TestPush_SetsUpstream(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()

	local.GitCmd("checkout", "-b", "my-feature")
	local.Commit("feature commit")

	if err := r.Push(local.Path, "my-feature"); err != nil {
		t.Fatalf("Push: %v", err)
	}

	// After push with --set-upstream, git status should report an upstream.
	s, err := r.Status(local.Path)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if s.Upstream == "" {
		t.Error("upstream should be set after Push")
	}
}

func TestBranchDelete(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	repo.CreateBranch("to-delete")

	if err := r.BranchDelete(repo.Path, "to-delete", false); err != nil {
		t.Fatalf("BranchDelete: %v", err)
	}

	exists, err := r.BranchExists(repo.Path, "to-delete")
	if err != nil {
		t.Fatalf("BranchExists after delete: %v", err)
	}
	if exists {
		t.Error("branch still exists after delete")
	}
}

func TestBranchDelete_Force(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	// Add a commit on a worktree so the branch is unmerged, requiring -D.
	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "unmerged", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	testhelper.RepoAt(t, wtPath).Commit("unmerged commit")
	if err := r.WorktreeRemove(repo.Path, wtPath, false); err != nil {
		t.Fatalf("WorktreeRemove: %v", err)
	}

	// Safe delete should fail (unmerged).
	if err := r.BranchDelete(repo.Path, "unmerged", false); err == nil {
		t.Fatal("expected error for unmerged branch with -d")
	}
	// Force delete should succeed.
	if err := r.BranchDelete(repo.Path, "unmerged", true); err != nil {
		t.Fatalf("BranchDelete(force): %v", err)
	}
	exists, err := r.BranchExists(repo.Path, "unmerged")
	if err != nil {
		t.Fatalf("BranchExists: %v", err)
	}
	if exists {
		t.Error("branch still exists after force delete")
	}
}

func TestBranchMerged(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	// A branch created from HEAD is immediately merged (its tip == HEAD).
	repo.CreateBranch("merged-branch")
	merged, err := r.BranchMerged(repo.Path, "merged-branch")
	if err != nil {
		t.Fatalf("BranchMerged(merged-branch): %v", err)
	}
	if !merged {
		t.Error("branch at HEAD should be considered merged")
	}
}

func TestBranchMerged_NotMerged(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	// Create a worktree on a new branch, add a commit — branch is ahead of main.
	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(repo.Path, wtPath, "ahead-branch", "", true); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	wt := testhelper.RepoAt(t, wtPath)
	wt.Commit("extra commit")

	merged, err := r.BranchMerged(repo.Path, "ahead-branch")
	if err != nil {
		t.Fatalf("BranchMerged(ahead-branch): %v", err)
	}
	if merged {
		t.Error("branch with unmerged commits should not be considered merged")
	}
}

// --- Status ---

func TestStatus_Clean(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	s, err := runner().Status(repo.Path)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if s.Branch != "main" {
		t.Errorf("Branch: %q", s.Branch)
	}
	if len(s.Files) != 0 {
		t.Errorf("expected no files, got %d", len(s.Files))
	}
}

func TestStatus_Dirty(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.WriteFile("dirty.go", "package main\n")

	s, err := runner().Status(repo.Path)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if len(s.Files) != 1 {
		t.Fatalf("got %d files, want 1", len(s.Files))
	}
	if s.Files[0].Path != "dirty.go" {
		t.Errorf("Files[0].Path: %q", s.Files[0].Path)
	}
	if s.Files[0].Index != '?' || s.Files[0].Worktree != '?' {
		t.Errorf("XY: %c%c, want ??", s.Files[0].Index, s.Files[0].Worktree)
	}
}

// --- DefaultBranch / Fetch / FastForward ---

func TestDefaultBranch(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	branch, err := runner().DefaultBranch(local.Path)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if branch != "main" {
		t.Errorf("DefaultBranch: got %q, want %q", branch, "main")
	}
}

// TestDefaultBranch_RepairsMissingRef covers repos whose cached origin/HEAD was
// never set (e.g. not created by "git clone"): DefaultBranch must discover the
// default branch from the remote instead of failing.
func TestDefaultBranch_RepairsMissingRef(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.GitCmd("symbolic-ref", "--delete", "refs/remotes/origin/HEAD")

	branch, err := runner().DefaultBranch(local.Path)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if branch != "main" {
		t.Errorf("DefaultBranch: got %q, want %q", branch, "main")
	}
}

// TestDefaultBranch_RepairsDirectRef covers repos where origin/HEAD exists as a
// plain commit ref rather than a symbolic one. "git symbolic-ref" fails on it
// ("is not a symbolic ref"); DefaultBranch must repair it from the remote.
func TestDefaultBranch_RepairsDirectRef(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.GitCmd("update-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/main")

	branch, err := runner().DefaultBranch(local.Path)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if branch != "main" {
		t.Errorf("DefaultBranch: got %q, want %q", branch, "main")
	}
}

// TestDefaultBranch_FallsBackWhenRepairFails covers clones where origin/HEAD is
// missing and "git remote set-head origin --auto" cannot repair it because
// origin's default branch was never fetched: git refuses to point origin/HEAD
// at a remote-tracking ref that does not exist locally ("Not a valid ref:
// refs/remotes/origin/main"). DefaultBranch must still find the branch by asking
// the remote directly.
func TestDefaultBranch_FallsBackWhenRepairFails(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.GitCmd("symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	local.GitCmd("update-ref", "-d", "refs/remotes/origin/main")

	branch, err := runner().DefaultBranch(local.Path)
	if err != nil {
		t.Fatalf("DefaultBranch: %v", err)
	}
	if branch != "main" {
		t.Errorf("DefaultBranch: got %q, want %q", branch, "main")
	}
}

// TestDefaultBranch_ReportsRepairFailure covers the case where neither the
// cached ref nor its repair works and the remote cannot be queried: the returned
// error must describe the real failure (here, an unreachable origin) rather than
// the misleading "is not a symbolic ref" from reading the cached ref.
func TestDefaultBranch_ReportsRepairFailure(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	// Two local branches and no conventional default name, so local inference
	// cannot succeed and the remote failure is what gets reported.
	local.GitCmd("branch", "-m", "main", "work")
	local.GitCmd("branch", "other")
	local.GitCmd("symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	local.GitCmd("remote", "set-url", "origin", filepath.Join(t.TempDir(), "missing.git"))

	_, err := runner().DefaultBranch(local.Path)
	if err == nil {
		t.Fatal("DefaultBranch: expected error")
	}
	if !strings.Contains(err.Error(), "remote set-head origin --auto") {
		t.Errorf("error should surface the repair failure, got: %v", err)
	}
	if strings.Contains(err.Error(), "is not a symbolic ref") {
		t.Errorf("error should not surface the cached-ref failure, got: %v", err)
	}
}

func TestFetchAndFastForward(t *testing.T) {
	t.Parallel()
	local, remote := testhelper.InitWithRemote(t)
	r := runner()

	// Push a new commit to remote via a second clone.
	second := testhelper.RepoAt(t, t.TempDir())
	second.GitCmd("clone", remote.Path, ".")
	second.GitCmd("config", "user.email", "test@example.com")
	second.GitCmd("config", "user.name", "Test")
	second.Commit("remote-commit")
	second.GitCmd("push", "origin", "main")

	if err := r.Fetch(local.Path); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if err := r.FastForward(local.Path, "main"); err != nil {
		t.Fatalf("FastForward: %v", err)
	}

	s, err := r.Status(local.Path)
	if err != nil {
		t.Fatalf("Status after fast-forward: %v", err)
	}
	if s.Ahead != 0 || s.Behind != 0 {
		t.Errorf("expected ahead=0 behind=0, got %d/%d", s.Ahead, s.Behind)
	}
}

// --- RemoteURL ---

func TestRemoteURL(t *testing.T) {
	t.Parallel()
	local, remote := testhelper.InitWithRemote(t)
	url, err := runner().RemoteURL(local.Path, "origin")
	if err != nil {
		t.Fatalf("RemoteURL: %v", err)
	}
	if url != remote.Path {
		t.Errorf("RemoteURL: got %q, want %q", url, remote.Path)
	}
}

// --- WorktreeRepair ---

func TestWorktreeRepair_Supported(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	// On any supported git version (≥ 2.29), repair with no args should be a no-op.
	err := runner().WorktreeRepair(repo.Path)
	if err != nil && !errors.Is(err, git.ErrRepairUnsupported) {
		t.Fatalf("WorktreeRepair: %v", err)
	}
}

// --- PendingWork ---

func TestPendingWork_Clean(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	unpushed, stashes, err := runner().PendingWork(local.Path)
	if err != nil {
		t.Fatalf("PendingWork: %v", err)
	}
	if unpushed != 0 || stashes != 0 {
		t.Errorf("got unpushed=%d stashes=%d, want 0/0", unpushed, stashes)
	}
}

func TestPendingWork_UnpushedOnCurrentBranch(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.Commit("local-only") // main is now ahead of origin/main

	unpushed, stashes, err := runner().PendingWork(local.Path)
	if err != nil {
		t.Fatalf("PendingWork: %v", err)
	}
	if unpushed != 1 {
		t.Errorf("unpushed: got %d, want 1", unpushed)
	}
	if stashes != 0 {
		t.Errorf("stashes: got %d, want 0", stashes)
	}
}

// TestPendingWork_UnpushedOnOtherBranch covers the case Status misses: commits
// on a branch that is not the current one and is not on any remote.
func TestPendingWork_UnpushedOnOtherBranch(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()
	local.CreateBranch("wip")

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAdd(local.Path, wtPath, "wip", "", false); err != nil {
		t.Fatalf("WorktreeAdd: %v", err)
	}
	testhelper.RepoAt(t, wtPath).Commit("wip commit")
	if err := r.WorktreeRemove(local.Path, wtPath, false); err != nil {
		t.Fatalf("WorktreeRemove: %v", err)
	}

	unpushed, _, err := r.PendingWork(local.Path)
	if err != nil {
		t.Fatalf("PendingWork: %v", err)
	}
	if unpushed != 1 {
		t.Errorf("unpushed: got %d, want 1 (commit lives only on branch wip)", unpushed)
	}
}

func TestPendingWork_Stash(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.WriteFile("README.md", "# changed\n") // modify a tracked file
	local.GitCmd("stash")

	unpushed, stashes, err := runner().PendingWork(local.Path)
	if err != nil {
		t.Fatalf("PendingWork: %v", err)
	}
	if stashes != 1 {
		t.Errorf("stashes: got %d, want 1", stashes)
	}
	if unpushed != 0 {
		t.Errorf("unpushed: got %d, want 0", unpushed)
	}
}

// TestPendingWork_NoRemote documents that with no remote every commit counts as
// unpushed; callers that care about that case check for an origin first.
func TestPendingWork_NoRemote(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t) // one commit, no remote
	unpushed, stashes, err := runner().PendingWork(repo.Path)
	if err != nil {
		t.Fatalf("PendingWork: %v", err)
	}
	if unpushed != 1 {
		t.Errorf("unpushed: got %d, want 1 (no remote means every commit is unpushed)", unpushed)
	}
	if stashes != 0 {
		t.Errorf("stashes: got %d, want 0", stashes)
	}
}

// --- CommitsOnNoRemote ---

func TestCommitsOnNoRemote(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()

	// Never pushed: one commit exists only here.
	local.GitCmd("checkout", "-b", "feat")
	local.Commit("one")
	if n, err := r.CommitsOnNoRemote(local.Path, "refs/heads/feat"); err != nil || n != 1 {
		t.Fatalf("never pushed: got %d, %v; want 1", n, err)
	}

	// Pushed: on a remote now.
	local.GitCmd("push", "-u", "origin", "feat")
	if n, _ := r.CommitsOnNoRemote(local.Path, "refs/heads/feat"); n != 0 {
		t.Fatalf("pushed: got %d; want 0", n)
	}

	// Pushed earlier, plus a newer commit.
	local.Commit("two")
	if n, _ := r.CommitsOnNoRemote(local.Path, "refs/heads/feat"); n != 1 {
		t.Fatalf("pushed earlier plus newer commit: got %d; want 1", n)
	}

	// Merge-landed: origin/main contains the tip, origin/feat does not.
	local.GitCmd("push", "origin", "feat:main")
	if n, _ := r.CommitsOnNoRemote(local.Path, "refs/heads/feat"); n != 0 {
		t.Fatalf("merge-landed: got %d; want 0", n)
	}
}

// --- PushDeleteRemote ---

func TestPushDeleteRemote(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()

	local.GitCmd("checkout", "-b", "feat")
	local.Commit("one")
	local.GitCmd("push", "-u", "origin", "feat")
	if err := r.PushDeleteRemote(local.Path, "feat"); err != nil {
		t.Fatalf("PushDeleteRemote: %v", err)
	}
	// A successful push updates this clone's remote-tracking ref, so the ref
	// surviving here would mean the delete never reached the remote.
	if exists, err := r.RemoteBranchExists(local.Path, "feat"); err != nil || exists {
		t.Errorf("origin/feat still exists after PushDeleteRemote (err %v)", err)
	}
}

// --- detached worktrees (ADR 0024) ---

func TestWorktreeAddDetached_AtTag(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	repo.Commit("second")
	repo.GitCmd("tag", "-a", "v1.0.0", "-m", "v1.0.0")

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAddDetached(repo.Path, wtPath, "v1.0.0"); err != nil {
		t.Fatalf("WorktreeAddDetached: %v", err)
	}

	st, err := r.Status(wtPath)
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Branch != "" {
		t.Errorf("branch = %q, want a detached HEAD", st.Branch)
	}
	tagCommit, err := r.ResolveRef(repo.Path, "v1.0.0")
	if err != nil {
		t.Fatalf("ResolveRef tag: %v", err)
	}
	head, err := r.ResolveRef(wtPath, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef HEAD: %v", err)
	}
	if head != tagCommit {
		t.Errorf("HEAD = %s, want %s", head, tagCommit)
	}
}

func TestWorktreeAddDetached_BranchCheckedOutElsewhere(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	// main is checked out in the main worktree; a detached worktree at its tip
	// must still work (that is why read-only members are detached).
	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAddDetached(repo.Path, wtPath, "main"); err != nil {
		t.Fatalf("WorktreeAddDetached: %v", err)
	}
	if st, err := r.Status(wtPath); err != nil || st.Branch != "" {
		t.Fatalf("Status = %+v, %v; want a detached HEAD", st, err)
	}
}

func TestCheckoutDetached_Advances(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	old, err := r.ResolveRef(repo.Path, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef: %v", err)
	}
	repo.Commit("second")

	wtPath := filepath.Join(t.TempDir(), "wt")
	if err := r.WorktreeAddDetached(repo.Path, wtPath, old); err != nil {
		t.Fatalf("WorktreeAddDetached: %v", err)
	}
	tip, err := r.ResolveRef(repo.Path, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef: %v", err)
	}
	if err := r.CheckoutDetached(wtPath, tip); err != nil {
		t.Fatalf("CheckoutDetached: %v", err)
	}
	got, err := r.ResolveRef(wtPath, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef: %v", err)
	}
	if got != tip {
		t.Errorf("HEAD = %s, want %s", got, tip)
	}
}

func TestResolveRef_UnknownRefFails(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	if _, err := runner().ResolveRef(repo.Path, "no-such-ref"); err == nil {
		t.Fatal("expected an error for a ref that does not exist")
	}
}

func TestRevListCount_Behind(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	base, err := r.ResolveRef(repo.Path, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef: %v", err)
	}
	repo.Commit("second")
	repo.Commit("third")

	aOnly, bOnly, err := r.RevListCount(repo.Path, base, "HEAD")
	if err != nil {
		t.Fatalf("RevListCount: %v", err)
	}
	if aOnly != 0 || bOnly != 2 {
		t.Errorf("counts = (%d, %d), want (0, 2)", aOnly, bOnly)
	}
}

func TestShowFile_ReadsAtRev(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()
	base, err := r.ResolveRef(repo.Path, "HEAD")
	if err != nil {
		t.Fatalf("ResolveRef: %v", err)
	}
	repo.WriteFile("go.mod", "module example.com/org/lib\n")
	repo.GitCmd("add", ".")
	repo.GitCmd("commit", "-m", "add module")

	data, err := r.ShowFile(repo.Path, base, "README.md")
	if err != nil {
		t.Fatalf("ShowFile README.md: %v", err)
	}
	if !strings.Contains(string(data), "# test") {
		t.Errorf("ShowFile content = %q", data)
	}
	if _, err := r.ShowFile(repo.Path, base, "go.mod"); err == nil {
		t.Error("go.mod did not exist at the older rev; expected an error")
	}
	if data, err := r.ShowFile(repo.Path, "HEAD", "go.mod"); err != nil {
		t.Fatalf("ShowFile go.mod at HEAD: %v", err)
	} else if !strings.Contains(string(data), "module example.com/org/lib") {
		t.Errorf("ShowFile content = %q", data)
	}
}

func TestToplevel_FromSubdirectory(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	sub := filepath.Join(repo.Path, "nested", "deeper")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	got, err := runner().Toplevel(sub)
	if err != nil {
		t.Fatalf("Toplevel: %v", err)
	}
	want, _ := filepath.EvalSymlinks(repo.Path)
	gotResolved, _ := filepath.EvalSymlinks(got)
	if gotResolved != want {
		t.Errorf("Toplevel = %q, want %q", gotResolved, want)
	}
}

func TestToplevel_NotARepositoryFails(t *testing.T) {
	t.Parallel()
	if _, err := runner().Toplevel(t.TempDir()); err == nil {
		t.Fatal("expected an error outside a repository")
	}
}

// --- network timeout and active commands ---

// hangingRemote returns a repo whose origin is a command that never answers,
// standing in for a server that accepts the connection and then stalls.
func hangingRemote(t *testing.T, sleepSeconds string) *testhelper.Repo {
	t.Helper()
	repo := testhelper.Init(t)
	repo.GitCmd("remote", "add", "origin", "ext::sleep "+sleepSeconds)
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "protocol.ext.allow")
	t.Setenv("GIT_CONFIG_VALUE_0", "always")
	return repo
}

func TestFetch_TimesOutAndNamesTheLimit(t *testing.T) {
	repo := hangingRemote(t, "61.1")
	r := runner()
	r.SetNetworkTimeout(300 * time.Millisecond)

	start := time.Now()
	err := r.Fetch(repo.Path)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("fetch was not interrupted promptly: %s", elapsed)
	}
	for _, want := range []string{"fetch origin", "timed out after 300ms", "git.network_timeout"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if ops := r.Active(); len(ops) != 0 {
		t.Errorf("finished command still listed as active: %+v", ops)
	}
}

func TestActive_ListsRunningCommand(t *testing.T) {
	repo := hangingRemote(t, "61.2") // a duration no other process uses
	r := runner()
	r.SetNetworkTimeout(0) // no timeout: only the test ends the command

	done := make(chan error, 1)
	go func() { done <- r.Fetch(repo.Path) }()

	var ops []git.ActiveOp
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ops = r.Active(); len(ops) > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(ops) != 1 || ops[0].Repo != repo.Path || ops[0].Args[0] != "fetch" {
		t.Fatalf("Active() = %+v, want one fetch in %s", ops, repo.Path)
	}
	if got := git.FormatActive(ops, ops[0].Since.Add(65*time.Second)); !strings.Contains(got, repo.Path) || !strings.Contains(got, "1m5s") {
		t.Errorf("FormatActive = %q", got)
	}

	// Release the stuck fetch, and its transport helper with it.
	r.Interrupt()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected an error from the interrupted fetch")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("fetch did not return after Interrupt")
	}
}

func TestLocalCommandsAreNotTimedOut(t *testing.T) {
	repo := testhelper.Init(t)
	r := runner()
	r.SetNetworkTimeout(time.Nanosecond) // would fail any command it applied to
	if _, err := r.Status(repo.Path); err != nil {
		t.Fatalf("Status must not be subject to the network timeout: %v", err)
	}
}

func TestInterrupt_StopsRunningCommand(t *testing.T) {
	repo := hangingRemote(t, "61.3")
	r := runner()
	r.SetNetworkTimeout(0)

	done := make(chan error, 1)
	go func() { done <- r.Fetch(repo.Path) }()
	for deadline := time.Now().Add(10 * time.Second); len(r.Active()) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}

	r.Interrupt()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "interrupted") {
			t.Errorf("got %v, want an 'interrupted' error", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("fetch did not stop after Interrupt")
	}
	if out, _ := exec.Command("pgrep", "-f", "sleep 61.3").Output(); len(out) > 0 {
		t.Errorf("transport helper outlived the interrupted fetch: %s", out)
	}
}

func TestConfigGetBool(t *testing.T) {
	repo := testhelper.Init(t)

	if _, found, err := runner().ConfigGetBool(repo.Path, "wtg.landDelete"); err != nil || found {
		t.Fatalf("unset key: found=%v err=%v, want false/nil", found, err)
	}
	repo.GitCmd("config", "wtg.landDelete", "true")
	if v, found, err := runner().ConfigGetBool(repo.Path, "wtg.landDelete"); err != nil || !found || !v {
		t.Fatalf("true key: v=%v found=%v err=%v", v, found, err)
	}
	repo.GitCmd("config", "wtg.landDelete", "no")
	if v, found, err := runner().ConfigGetBool(repo.Path, "wtg.landDelete"); err != nil || !found || v {
		t.Fatalf("false key: v=%v found=%v err=%v", v, found, err)
	}
	repo.GitCmd("config", "wtg.landDelete", "maybe")
	if _, _, err := runner().ConfigGetBool(repo.Path, "wtg.landDelete"); err == nil {
		t.Error("an invalid boolean value must be an error")
	}
}

func TestLocalBaseStatus_BehindOrigin(t *testing.T) {
	local, remote := testhelper.InitWithRemote(t)
	other := testhelper.RepoAt(t, t.TempDir())
	other.GitCmd("clone", remote.Path, ".")
	other.GitCmd("config", "user.email", "test@example.com")
	other.GitCmd("config", "user.name", "Test")
	other.WriteFile("remote.txt", "remote\n")
	other.GitCmd("add", ".")
	other.GitCmd("commit", "-m", "advance remote")
	other.GitCmd("push", "origin", "main")
	local.GitCmd("fetch", "origin")

	branch, ahead, behind, ok, err := runner().LocalBaseStatus(local.Path)
	if err != nil {
		t.Fatalf("LocalBaseStatus: %v", err)
	}
	if !ok || branch != "main" || ahead != 0 || behind != 1 {
		t.Fatalf("got branch=%q ahead=%d behind=%d ok=%v; want main/0/1/true", branch, ahead, behind, ok)
	}
}

func TestLocalBaseStatus_NoRemoteIsInconclusive(t *testing.T) {
	repo := testhelper.Init(t)
	if _, _, _, ok, err := runner().LocalBaseStatus(repo.Path); err != nil || ok {
		t.Fatalf("no origin: ok=%v err=%v, want false/nil", ok, err)
	}
}
