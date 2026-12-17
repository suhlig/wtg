package git_test

import (
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/git/testhelper"
)

func TestResolveDefaultBranch_PrefersStoredOverride(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.GitCmd("config", "--local", "wtg.defaultBranch", "develop")

	info, err := git.ResolveDefaultBranch(runner(), local.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "develop" || info.Source != git.DefaultBranchOverride {
		t.Errorf("got %q (%s), want develop (override)", info.Branch, info.Source)
	}
	if !info.Cached {
		t.Error("expected Cached=true for a stored value")
	}
	if !info.Stale || info.RemoteHead != "main" {
		t.Errorf("expected stale against origin/HEAD main, got Stale=%v RemoteHead=%q", info.Stale, info.RemoteHead)
	}
}

func TestResolveDefaultBranch_CachesRemoteDetection(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()

	info, err := git.ResolveDefaultBranch(r, local.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "main" || info.Source != git.DefaultBranchRemote {
		t.Errorf("got %q (%s), want main (remote)", info.Branch, info.Source)
	}
	cached, found, err := r.ConfigGet(local.Path, git.DefaultBranchConfigKey)
	if err != nil || !found || cached != "main" {
		t.Errorf("stored value = %q (found %v, err %v), want main", cached, found, err)
	}

	// The next resolution reads the stored value as an override without asking
	// the remote again.
	again, err := git.ResolveDefaultBranch(r, local.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("second ResolveDefaultBranch: %v", err)
	}
	if again.Branch != "main" || again.Source != git.DefaultBranchOverride {
		t.Errorf("second resolution got %q (%s), want main (override)", again.Branch, again.Source)
	}
	if again.Stale {
		t.Error("a cache that matches origin/HEAD must not be stale")
	}
}

func TestResolveDefaultBranch_RefreshUpdatesStoredValue(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	r := runner()
	if _, err := git.ResolveDefaultBranch(r, local.Path, git.DefaultBranchOptions{}); err != nil {
		t.Fatalf("initial ResolveDefaultBranch: %v", err)
	}

	// Move origin/HEAD to another branch in the local clone.
	local.GitCmd("update-ref", "refs/remotes/origin/develop", "HEAD")
	local.GitCmd("symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/develop")

	stale, err := git.ResolveDefaultBranch(r, local.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("stale ResolveDefaultBranch: %v", err)
	}
	if stale.Branch != "main" || stale.Source != git.DefaultBranchOverride || !stale.Stale {
		t.Errorf("got %q (%s) stale=%v, want cached main flagged stale", stale.Branch, stale.Source, stale.Stale)
	}

	refreshed, err := git.ResolveDefaultBranch(r, local.Path, git.DefaultBranchOptions{Refresh: true})
	if err != nil {
		t.Fatalf("refresh ResolveDefaultBranch: %v", err)
	}
	if refreshed.Branch != "develop" || refreshed.Source != git.DefaultBranchRemote {
		t.Errorf("got %q (%s), want develop (remote)", refreshed.Branch, refreshed.Source)
	}
	if !refreshed.Changed || refreshed.Stored != "main" {
		t.Errorf("expected Changed=true Stored=main, got Changed=%v Stored=%q", refreshed.Changed, refreshed.Stored)
	}
	cached, found, err := r.ConfigGet(local.Path, git.DefaultBranchConfigKey)
	if err != nil || !found || cached != "develop" {
		t.Errorf("stored value after refresh = %q (found %v, err %v), want develop", cached, found, err)
	}
}

func TestResolveDefaultBranch_LocalInferenceSingleBranch(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.GitCmd("branch", "-m", "main", "work")

	info, err := git.ResolveDefaultBranch(runner(), repo.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "work" || info.Source != git.DefaultBranchLocal {
		t.Errorf("got %q (%s), want work (local)", info.Branch, info.Source)
	}
	if _, found, _ := runner().ConfigGet(repo.Path, git.DefaultBranchConfigKey); found {
		t.Error("a local inference must not be cached")
	}
}

func TestResolveDefaultBranch_LocalInferenceConventional(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")

	info, err := git.ResolveDefaultBranch(runner(), repo.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "main" || info.Source != git.DefaultBranchLocal {
		t.Errorf("got %q (%s), want main (local)", info.Branch, info.Source)
	}
}

func TestResolveDefaultBranch_LocalInferenceInitDefaultBranch(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.GitCmd("branch", "-m", "main", "release")
	repo.CreateBranch("feature")
	repo.GitCmd("config", "--local", "init.defaultBranch", "feature")

	info, err := git.ResolveDefaultBranch(runner(), repo.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "feature" || info.Source != git.DefaultBranchLocal {
		t.Errorf("got %q (%s), want feature (local)", info.Branch, info.Source)
	}
}

func TestResolveDefaultBranch_UnknownReportsActionableError(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.GitCmd("branch", "-m", "main", "work")
	repo.CreateBranch("other")

	_, err := git.ResolveDefaultBranch(runner(), repo.Path, git.DefaultBranchOptions{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "cannot determine default branch") ||
		!strings.Contains(err.Error(), "--set") {
		t.Errorf("error should be actionable, got: %v", err)
	}
}

func TestResolveDefaultBranch_BareRepoUsesHEAD(t *testing.T) {
	t.Parallel()
	local, remote := testhelper.InitWithRemote(t)
	local.GitCmd("push", "origin", "HEAD:refs/heads/other")
	remote.GitCmd("symbolic-ref", "HEAD", "refs/heads/other")

	info, err := git.ResolveDefaultBranch(runner(), remote.Path, git.DefaultBranchOptions{})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "other" || info.Source != git.DefaultBranchLocal {
		t.Errorf("got %q (%s), want other (local)", info.Branch, info.Source)
	}
}

func TestResolveDefaultBranch_OfflineSkipsNetwork(t *testing.T) {
	t.Parallel()
	local, _ := testhelper.InitWithRemote(t)
	local.CreateBranch("feature")
	local.GitCmd("symbolic-ref", "--delete", "refs/remotes/origin/HEAD")
	local.GitCmd("remote", "set-url", "origin", t.TempDir()+"/missing.git")

	info, err := git.ResolveDefaultBranch(runner(), local.Path, git.DefaultBranchOptions{Offline: true})
	if err != nil {
		t.Fatalf("ResolveDefaultBranch: %v", err)
	}
	if info.Branch != "main" || info.Source != git.DefaultBranchLocal {
		t.Errorf("got %q (%s), want main (local)", info.Branch, info.Source)
	}
}

func TestConfigSetUnset(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	r := runner()

	if err := r.ConfigUnset(repo.Path, "wtg.missing"); err != nil {
		t.Fatalf("ConfigUnset on missing key should be a no-op: %v", err)
	}
	if err := r.ConfigSet(repo.Path, "wtg.example", "value"); err != nil {
		t.Fatalf("ConfigSet: %v", err)
	}
	got, found, err := r.ConfigGet(repo.Path, "wtg.example")
	if err != nil || !found || got != "value" {
		t.Fatalf("ConfigGet = %q (found %v, err %v), want value", got, found, err)
	}
	if err := r.ConfigUnset(repo.Path, "wtg.example"); err != nil {
		t.Fatalf("ConfigUnset: %v", err)
	}
	if _, found, err := r.ConfigGet(repo.Path, "wtg.example"); err != nil || found {
		t.Errorf("key still present after ConfigUnset (found %v, err %v)", found, err)
	}
}
