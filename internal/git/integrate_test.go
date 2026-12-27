package git_test

import (
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/git/testhelper"
)

func commitFile(t *testing.T, repo *testhelper.Repo, path, content, msg string) {
	t.Helper()
	repo.WriteFile(path, content)
	repo.GitCmd("add", path)
	repo.GitCmd("commit", "-m", msg)
}

func TestCheckLocalIntegration_DefaultBaseAndLocalBranch(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t) // local-only repo, no remote
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "feature.txt", "feature\n", "feature change")
	repo.GitCmd("checkout", "main")
	repo.GitCmd("merge", "--ff-only", "feature")

	base, reason, ok, err := runner().CheckLocalIntegration(repo.Path, "", "refs/heads/feature")
	if err != nil {
		t.Fatalf("CheckLocalIntegration: %v", err)
	}
	if !ok || base != "main" || reason != "branch tip equals base tip" {
		t.Errorf("got base=%q reason=%q ok=%v; want main/tip equals base tip/true", base, reason, ok)
	}
}

func TestCheckLocalIntegration_NotIntegrated(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "feature.txt", "feature\n", "feature change")
	repo.GitCmd("checkout", "main")

	_, _, ok, err := runner().CheckLocalIntegration(repo.Path, "main", "refs/heads/feature")
	if err != nil {
		t.Fatalf("CheckLocalIntegration: %v", err)
	}
	if ok {
		t.Error("an unmerged feature branch must not be reported as integrated")
	}
}

func TestCheckIntegrated_TipEqualsBaseTip(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "branch tip equals base tip" {
		t.Errorf("got %q, %v; want tip equals base tip", reason, ok)
	}
}

func TestCheckIntegrated_BranchIsAncestorOfBase(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	commitFile(t, repo, "main.txt", "main\n", "advance main")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "branch is an ancestor of base" {
		t.Errorf("got %q, %v; want branch is an ancestor of base", reason, ok)
	}
}

func TestCheckIntegrated_ThreeDotDiffEmpty(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	repo.GitCmd("commit", "--allow-empty", "-m", "noop")
	repo.GitCmd("checkout", "main")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "three-dot diff is empty" {
		t.Errorf("got %q, %v; want three-dot diff is empty", reason, ok)
	}
}

func TestCheckIntegrated_BranchTreeEqualsBaseTree(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "same.txt", "same\n", "feature change")
	repo.GitCmd("checkout", "main")
	commitFile(t, repo, "same.txt", "same\n", "main change")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "branch tree equals base tree" {
		t.Errorf("got %q, %v; want branch tree equals base tree", reason, ok)
	}
}

func TestCheckIntegrated_SimulatedMergeProducesBaseTree(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "c.txt", "C\n", "feature adds c")
	repo.GitCmd("checkout", "main")
	commitFile(t, repo, "b.txt", "B\n", "main adds b")
	commitFile(t, repo, "c.txt", "C\n", "main also adds c")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "simulated merge produces base tree" {
		t.Errorf("got %q, %v; want simulated merge produces base tree", reason, ok)
	}
}

func TestCheckIntegrated_PatchIDMatchesBaseCommit(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	commitFile(t, repo, "f.txt", "line1\nline2\nline3\n", "base f")
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "f.txt", "X\nline2\nline3\n", "feature changes line1")
	repo.GitCmd("checkout", "main")
	commitFile(t, repo, "f.txt", "X\nline2\nline3\n", "squash feature")
	// Later main changes the same line differently so a simulated merge
	// conflicts and the patch-id fallback is what matches.
	commitFile(t, repo, "f.txt", "Z\nline2\nline3\n", "later main change")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if !ok || reason != "patch-id matches a base commit" {
		t.Errorf("got %q, %v; want patch-id matches a base commit", reason, ok)
	}
}

func TestCheckIntegrated_NotIntegrated(t *testing.T) {
	t.Parallel()
	repo := testhelper.Init(t)
	repo.CreateBranch("feature")
	repo.GitCmd("checkout", "feature")
	commitFile(t, repo, "only-feature.txt", "work\n", "unmerged")
	repo.GitCmd("checkout", "main")

	reason, ok, err := runner().CheckIntegrated(repo.Path, "main", "feature")
	if err != nil {
		t.Fatalf("CheckIntegrated: %v", err)
	}
	if ok {
		t.Fatalf("expected not integrated, got %q", reason)
	}
	if !strings.Contains(reason, "not in base") {
		t.Errorf("reason = %q, want changes not in base", reason)
	}
}
