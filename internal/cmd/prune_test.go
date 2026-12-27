package cmd

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
)

func makePruneSpace(t *testing.T, name, spacesRoot string, age time.Duration, repoRoot string, repoNames ...string) *state.Space {
	t.Helper()
	sp := &state.Space{
		Name:      name,
		Branch:    "feat",
		Path:      filepath.Join(spacesRoot, name),
		CreatedAt: time.Now().Add(-age),
	}
	for _, r := range repoNames {
		sp.Repos = append(sp.Repos, state.RepoEntry{
			Name:         r,
			RepoPath:     filepath.Join(repoRoot, r),
			WorktreePath: filepath.Join(sp.Path, r),
		})
	}
	if err := state.Save(sp); err != nil {
		t.Fatalf("save space: %v", err)
	}
	return sp
}

func pruneRunner(integrated bool, reason string) *testRunner {
	return &testRunner{
		defaultBranchFn: func(string) (string, error) { return "main", nil },
		resolveRefFn: func(_, ref string) (string, error) {
			return "sha-" + ref, nil
		},
		checkIntegratedFn: func(_, _, _ string) (string, bool, error) {
			return reason, integrated, nil
		},
		statusFn: func(string) (git.RepoStatus, error) {
			return git.RepoStatus{Branch: "feat", Upstream: "origin/feat"}, nil
		},
		commitsOnNoRemoteFn: func(string, string) (int, error) { return 0, nil },
		worktreeRemoveFn:    func(string, string, bool) error { return nil },
		branchDeleteFn:      func(string, string, bool) error { return nil },
	}
}

func pruneArgs(extra SpacePruneArgs) SpacePruneArgs {
	extra.MinAge = 24 * time.Hour
	if len(extra.Names) == 0 && !extra.All {
		extra.Names = []string{"feat"}
	}
	return extra
}

func TestRunSpacePrune_RequiresNamesOrAll(t *testing.T) {
	isolateState(t)
	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, &testRunner{}, nil, SpacePruneArgs{}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "--all") {
		t.Fatalf("expected names-or---all error, got %v", err)
	}

	err = RunSpacePrune(t.Context(), &config.Config{}, &testRunner{}, nil, SpacePruneArgs{Names: []string{"feat"}, All: true}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected --all conflict error, got %v", err)
	}
}

func TestRunSpacePrune_MinAgeBelowDefaultRequiresAnyAge(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, t.TempDir(), "api")
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	for _, minAge := range []time.Duration{0, time.Hour} {
		err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, SpacePruneArgs{Names: []string{"feat"}, MinAge: minAge}, strings.NewReader(""), &out)
		if err == nil || !strings.Contains(err.Error(), "--any-age") {
			t.Fatalf("min-age %s without --any-age must be refused, got %v", minAge, err)
		}
	}

	out.Reset()
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, SpacePruneArgs{Names: []string{"feat"}, MinAge: time.Hour, AnyAge: true}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("min-age 1h with --any-age: %v", err)
	}
	if !strings.Contains(out.String(), "would prune") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_AllSelectsEveryWorkspace(t *testing.T) {
	isolateState(t)
	// Run from a directory that is not inside a wtg workspace so space discovery
	// sees only the workspaces this test created.
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	makePruneSpace(t, "other", spacesRoot, 48*time.Hour, repoRoot, "web")
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, SpacePruneArgs{All: true, MinAge: 24 * time.Hour}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune --all: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "feat") || !strings.Contains(out.String(), "other") {
		t.Errorf("--all should consider every workspace, got:\n%s", out.String())
	}
}

func TestRunSpacePrune_DryRunPlansIntegratedWorkspace(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"would prune",
		"api: branch is an ancestor of base (base origin/main)",
		"would remove worktrees and state (branches kept)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if _, err := state.Load(sp.Name); err != nil {
		t.Errorf("dry-run must keep the workspace: %v", err)
	}
}

func TestRunSpacePrune_DryRunDeleteBranchNote(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch tip equals base tip")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{DeleteBranch: true}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "would remove worktrees, state, and branches") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_YoungWorkspaceSkipped(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch tip equals base tip")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("young workspace must not be an error: %v", err)
	}
	if !strings.Contains(out.String(), "kept — younger than 24h0m0s") {
		t.Errorf("output: %q", out.String())
	}

	// --any-age disables the guard; --min-age 0 alone is refused.
	out.Reset()
	err = RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, SpacePruneArgs{Names: []string{"feat"}, MinAge: 0}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "--any-age") {
		t.Fatalf("min-age 0 without --any-age must be refused, got %v", err)
	}
	out.Reset()
	err = RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, SpacePruneArgs{Names: []string{"feat"}, MinAge: 0, AnyAge: true}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune --any-age: %v", err)
	}
	if !strings.Contains(out.String(), "would prune") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_NotIntegratedKept(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(false, "changes not in base")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("unintegrated workspace must not be an error: %v", err)
	}
	if !strings.Contains(out.String(), "kept — api: changes not in base (base origin/main)") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_DirtyKeptIsError(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch is an ancestor of base")
	r.statusFn = func(string) (git.RepoStatus, error) {
		return git.RepoStatus{Branch: "feat", Files: []git.FileStatus{{Path: "x.go", Index: 'M', Worktree: '.'}}}, nil
	}

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "needing attention") {
		t.Fatalf("expected attention error, got %v", err)
	}
	if !strings.Contains(out.String(), "kept — api: has uncommitted changes") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_UnpushedKeptIsError(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch tree equals base tree")
	r.commitsOnNoRemoteFn = func(string, string) (int, error) { return 2, nil }

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected attention error")
	}
	if !strings.Contains(out.String(), "has 2 unpushed commit(s)") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_ChangedSecretKept(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	repoPath := sp.Repos[0].RepoPath
	worktreePath := sp.Repos[0].WorktreePath
	if err := os.MkdirAll(repoPath, 0o750); err != nil {
		t.Fatalf("mkdir repo: %v", err)
	}
	if err := os.MkdirAll(worktreePath, 0o750); err != nil {
		t.Fatalf("mkdir worktree: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoPath, ".env"), []byte("A=1\n"), 0o600); err != nil {
		t.Fatalf("write repo secret: %v", err)
	}
	if err := os.WriteFile(filepath.Join(worktreePath, ".env"), []byte("A=2\n"), 0o600); err != nil {
		t.Fatalf("write worktree secret: %v", err)
	}
	cfg := &config.Config{Always: config.AlwaysConfig{Secrets: []string{".env"}}}
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), cfg, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out)
	if err == nil {
		t.Fatal("expected attention error for changed secret")
	}
	if !strings.Contains(out.String(), "changed always.secrets: .env") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_LiveDeletesCandidateAndKeepsBranch(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch is an ancestor of base")
	var removedWorktree, removedBranch bool
	r.worktreeRemoveFn = func(_, _ string, _ bool) error { removedWorktree = true; return nil }
	r.branchDeleteFn = func(_, _ string, _ bool) error { removedBranch = true; return nil }

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if !removedWorktree {
		t.Error("expected worktree removal")
	}
	if removedBranch {
		t.Error("branches must be kept by default")
	}
	if !strings.Contains(out.String(), "pruned — api: branch is an ancestor of base (base origin/main)") {
		t.Errorf("output: %q", out.String())
	}
	if _, err := state.Load(sp.Name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("state should be gone, got %v", err)
	}
	if _, err := os.Stat(sp.Path); !os.IsNotExist(err) {
		t.Errorf("workspace dir should be removed, stat err = %v", err)
	}
}

func TestRunSpacePrune_LiveDeleteBranch(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch is an ancestor of base")
	var deletedBranch string
	r.branchDeleteFn = func(_, branch string, _ bool) error { deletedBranch = branch; return nil }

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{DeleteBranch: true, NoTerminal: true}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if deletedBranch != "feat" {
		t.Errorf("deleted branch = %q, want feat", deletedBranch)
	}
}

func TestRunSpacePrune_CheckPRFallback(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(false, "changes not in base")
	r.remoteURLFn = func(string, string) (string, error) { return "git@github.com:owner/repo.git", nil }
	r.resolveRefFn = func(_, ref string) (string, error) {
		if ref == "refs/heads/feat" {
			return "tip", nil
		}
		return "sha-" + ref, nil
	}
	gh := &fakeGH{
		prStates:   map[string]string{"owner/repo/feat": "MERGED"},
		prHeadOIDs: map[string]string{"owner/repo/feat": "tip"},
	}

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, gh, pruneArgs(SpacePruneArgs{CheckPR: true}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "api: PR #7 merged (base origin/main)") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_OfflineSkipsPR(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(false, "changes not in base")
	r.remoteURLFn = func(p, rem string) (string, error) {
		t.Error("offline prune must not ask gh / remote")
		return "", errors.New("network disabled")
	}

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, &fakeGH{}, pruneArgs(SpacePruneArgs{CheckPR: true, Offline: true}), strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "kept — api: changes not in base") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunSpacePrune_DeclinedPromptExitsNonZero(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneRunner(true, "branch is an ancestor of base")
	// A warning discovered during deletion (here, delete's own refusal) turns
	// a candidate into a kept warning and a non-zero exit. The worktree
	// directory exists; removal fails for another reason.
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	if err := os.MkdirAll(filepath.Join(sp.Path, "api"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	r.worktreeRemoveFn = func(string, string, bool) error { return errors.New("cannot remove worktree") }

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true}), strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "needing attention") {
		t.Fatalf("expected attention error, got %v", err)
	}
	if !strings.Contains(out.String(), "kept —") {
		t.Errorf("output: %q", out.String())
	}
}

var _ = remote.PR{}
