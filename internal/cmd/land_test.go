package cmd

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
)

func TestWithSiblingBlock_append(t *testing.T) {
	body := "Some PR description."
	got := withSiblingBlock(body, "my-feature", []string{"owner/api#1", "owner/payments#2"})
	if !strings.Contains(got, siblingBlockStart) {
		t.Errorf("missing start marker: %q", got)
	}
	if !strings.Contains(got, siblingBlockEnd) {
		t.Errorf("missing end marker: %q", got)
	}
	if !strings.Contains(got, "my-feature") {
		t.Errorf("missing workspace name: %q", got)
	}
	if !strings.Contains(got, "owner/api#1") {
		t.Errorf("missing sibling ref: %q", got)
	}
	if !strings.Contains(got, "Some PR description.") {
		t.Errorf("original body was lost: %q", got)
	}
}

func TestWithSiblingBlock_empty(t *testing.T) {
	got := withSiblingBlock("", "feat", []string{"owner/b#1"})
	if !strings.HasPrefix(got, siblingBlockStart) {
		t.Errorf("expected block at start of empty body, got: %q", got)
	}
}

func TestWithSiblingBlock_replace(t *testing.T) {
	initial := withSiblingBlock("Original body.", "feat", []string{"owner/a#1"})
	updated := withSiblingBlock(initial, "feat", []string{"owner/a#1", "owner/b#2"})

	// The original body must be present and the markers appear only once.
	if strings.Count(updated, siblingBlockStart) != 1 {
		t.Errorf("start marker appears %d times, want 1: %q", strings.Count(updated, siblingBlockStart), updated)
	}
	if !strings.Contains(updated, "owner/b#2") {
		t.Errorf("updated block missing new sibling: %q", updated)
	}
	if !strings.Contains(updated, "Original body.") {
		t.Errorf("original body was lost after replace: %q", updated)
	}
}

func TestWithSiblingBlock_idempotent(t *testing.T) {
	body := "A description."
	siblings := []string{"owner/x#5"}
	first := withSiblingBlock(body, "feat", siblings)
	second := withSiblingBlock(first, "feat", siblings)
	if first != second {
		t.Errorf("withSiblingBlock not idempotent:\nfirst:  %q\nsecond: %q", first, second)
	}
}

// --- RunSpaceLand: exit codes and --dry-run (ADR 0019 D11.1, ADR 0021 D3) ---

// dryGH is a fakeGH that reports dry-run mode, like the production runner does
// when the recorder is in dry-run mode.
type dryGH struct{ *fakeGH }

func (dryGH) DryRun() bool { return true }

// dryGit is a testRunner that reports dry-run mode.
type dryGit struct{ *testRunner }

func (dryGit) DryRun() bool { return true }

func landRunner() *testRunner {
	return &testRunner{
		statusFn:        func(string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "feat"}, nil },
		defaultBranchFn: func(string) (string, error) { return "main", nil },
		commitsAheadFn:  func(_, _, _ string) (int, error) { return 1, nil },
		configGetFn:     func(_, _ string) (string, bool, error) { return "", false, nil },
		remoteURLFn:     func(string, string) (string, error) { return "git@github.com:owner/repo.git", nil },
		pushFn:          func(string, string) error { return nil },
		pushToFn:        func(_, _, _ string) error { return nil },
		fastForwardFn:   func(_, _ string) error { return nil },
	}
}

func TestRunSpaceLand_ExitsNonZeroWhenARepoNeedsAttention(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.statusFn = func(string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "other"}, nil }

	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", NoLink: true}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "needs attention") {
		t.Fatalf("a repo on the wrong branch must make land fail, got %v", err)
	}
}

func TestRunSpaceLand_NothingToLandIsNotAFailure(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.commitsAheadFn = func(_, _, _ string) (int, error) { return 0, nil }

	if err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", NoLink: true}, io.Discard); err != nil {
		t.Fatalf("nothing to land must exit 0: %v", err)
	}
}

func TestRunSpaceLand_DryRun_PlansAndDoesNotLinkBodies(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api", "github.com/owner/web"}, "/repos")
	gh := &fakeGH{}

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), dryGit{landRunner()}, dryGH{gh}, SpaceLandArgs{Name: "feat"}, &out)
	if err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "would push feat and open PR") {
		t.Errorf("expected plan wording, got:\n%s", got)
	}
	if !strings.Contains(got, "would link 2 sibling PRs") {
		t.Errorf("expected 'would link 2 sibling PRs', got:\n%s", got)
	}
	if len(gh.prBodies) != 0 {
		t.Errorf("a dry run must not write PR bodies: %v", gh.prBodies)
	}
}

func TestRunSpaceLand_DryRun_MergeStrategyPlansPushToDefaultBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	// A production dry-run runner skips PushTo at the boundary; this test only
	// checks the wording that the command derives from the dry-run state.
	r := landRunner()

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), dryGit{r}, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge"}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "would push feat to origin/main") || strings.Contains(got, "landed (merge)") {
		t.Errorf("expected plan wording, got:\n%s", got)
	}
}

func TestRunSpaceLand_PRStrategy_NonGitHubRemoteFails(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.remoteURLFn = func(string, string) (string, error) { return "git@example.com:owner/repo.git", nil }
	var pushed bool
	r.pushFn = func(string, string) error { pushed = true; return nil }

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "pr", NoLink: true}, &out)
	if err == nil {
		t.Fatal("a non-GitHub remote with the pr strategy must fail the run")
	}
	if !pushed {
		t.Error("the branch is pushed before the failure is reported (ADR 0019 E10)")
	}
	if !strings.Contains(out.String(), "pr strategy needs a GitHub remote") {
		t.Errorf("expected the E10 message, got:\n%s", out.String())
	}
}

// --- recorded base branch (ADR 0018 D1, ADR 0019 D4) ---

// spaceWithBase records a per-repo base branch for the single repo in a space
// whose short name is name.
func spaceWithBase(t *testing.T, name, base string) {
	t.Helper()
	sp, err := state.Load("feat")
	if err != nil {
		t.Fatalf("load space: %v", err)
	}
	for i := range sp.Repos {
		if sp.Repos[i].Name == name {
			sp.Repos[i].Base = base
		}
	}
	if err := state.Save(sp); err != nil {
		t.Fatalf("save space: %v", err)
	}
}

func TestRunSpaceLand_UsesRecordedBaseBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	spaceWithBase(t, "github.com/owner/api", "develop")

	r := landRunner()
	r.defaultBranchFn = func(string) (string, error) {
		t.Error("a recorded base must win over the default branch")
		return "main", nil
	}
	var gotBase, gotRemote string
	r.commitsAheadFn = func(_, base, _ string) (int, error) { gotBase = base; return 1, nil }
	r.pushToFn = func(_, _, remoteBranch string) error { gotRemote = remoteBranch; return nil }

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if gotBase != "origin/develop" {
		t.Errorf("counted commits against %q, want origin/develop", gotBase)
	}
	if gotRemote != "develop" {
		t.Errorf("merge-landed into %q, want develop", gotRemote)
	}
}

func TestRunSpaceLand_RecordedBaseIsThePRBase(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	spaceWithBase(t, "github.com/owner/api", "develop")

	gh := &fakeGH{}
	if err := RunSpaceLand(t.Context(), landRunner(), gh, SpaceLandArgs{Name: "feat", Strategy: "pr", NoLink: true}, io.Discard); err != nil {
		t.Fatalf("RunSpaceLand: %v", err)
	}
	if gh.createBase != "develop" {
		t.Errorf("PR base: got %q, want develop", gh.createBase)
	}
}

// --- --delete-remote-branch (ADR 0019 D13) ---

func TestRunSpaceLand_MergeDeletesRemoteBranch(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	r := landRunner()
	r.remoteBranchExistsFn = func(_, _ string) (bool, error) { return true, nil }
	var deleted string
	r.pushDeleteRemoteFn = func(_, branch string) error { deleted = branch; return nil }

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true, DeleteRemoteBranch: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if deleted != "feat" {
		t.Errorf("deleted %q on the remote, want feat", deleted)
	}
	if !strings.Contains(out.String(), "origin/feat deleted") {
		t.Errorf("the row should say the remote branch is gone, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_MergeDeleteRemoteBranch_NotPushed(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	r := landRunner()
	r.remoteBranchExistsFn = func(_, _ string) (bool, error) { return false, nil }
	// pushDeleteRemoteFn stays nil: a branch that was never pushed must not be
	// deleted, and the stub panics if it is called.

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true, DeleteRemoteBranch: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "landed (merge)") {
		t.Errorf("expected a plain merge-landing row, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_MergeDeleteRemoteBranch_FailureNeedsAttention(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	r := landRunner()
	r.remoteBranchExistsFn = func(_, _ string) (bool, error) { return true, nil }
	r.pushDeleteRemoteFn = func(_, _ string) error { return errors.New("push rejected") }

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true, DeleteRemoteBranch: true}, &out)
	if err == nil {
		t.Fatalf("a failed remote-branch deletion must exit non-zero:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "origin/feat not deleted") {
		t.Errorf("expected the deletion failure to be reported, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_DryRun_PlansRemoteBranchDeletion(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), dryGit{landRunner()}, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true, DeleteRemoteBranch: true}, &out)
	if err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "would push feat to origin/main and delete origin/feat") {
		t.Errorf("expected the plan to include the deletion, got:\n%s", out.String())
	}
}

// --- land --delete (ADR 0019 D13) ---

func TestLandCommand_DeleteStaysPutWhenLandNeedsAttention(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	r := landRunner()
	r.statusFn = func(string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "other"}, nil }

	err := LandCommand(r, &fakeGH{}).Run(t.Context(), []string{"land", "feat", "--delete", "--no-link", "--strategy", "merge"})
	if err == nil {
		t.Fatal("a repo on the wrong branch must fail the land")
	}
	if _, statErr := state.Load("feat"); statErr != nil {
		t.Errorf("a failed land must not delete the workspace: %v", statErr)
	}
}

// --- wtg.landStrategy=auto (#13) ---

func autoStrategyConfig(r *testRunner) {
	r.configGetFn = func(_ string, key string) (string, bool, error) {
		if key == "wtg.landStrategy" {
			return "auto", true, nil
		}
		return "", false, nil
	}
}

func TestRunSpaceLand_Auto_NonGitHubUsesMerge(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	autoStrategyConfig(r)
	r.remoteURLFn = func(string, string) (string, error) { return "git@example.com:owner/repo.git", nil }
	var pushedTo string
	r.pushToFn = func(_, _, remoteBranch string) error { pushedTo = remoteBranch; return nil }
	// gh must not be consulted for a non-GitHub host.
	gh := &fakeGH{viewerErr: errors.New("gh must not be called")}

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, gh, SpaceLandArgs{Name: "feat", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if pushedTo != "main" {
		t.Errorf("merge landing should push to main, got %q", pushedTo)
	}
	if !strings.Contains(out.String(), "landed (merge)") {
		t.Errorf("expected merge landing, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_Auto_OwnedGitHubRepoUsesMerge(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	autoStrategyConfig(r)
	gh := &fakeGH{viewerLogin: "owner"}

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, gh, SpaceLandArgs{Name: "feat", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "landed (merge)") {
		t.Errorf("owner repo should use merge by default, got:\n%s", out.String())
	}
	if gh.createBase != "" {
		t.Errorf("merge must not create a PR (base %q)", gh.createBase)
	}
}

func TestRunSpaceLand_Auto_UnownedGitHubRepoUsesPR(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	autoStrategyConfig(r)
	gh := &fakeGH{viewerLogin: "someone-else"}

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, gh, SpaceLandArgs{Name: "feat", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "PR https://github.com/owner/repo/pull/1") {
		t.Errorf("a repo not owned by the gh user should use pr, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_Auto_InconclusiveFallsBackToPRWithNote(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	autoStrategyConfig(r)
	gh := &fakeGH{viewerErr: errors.New("gh is not authenticated")}

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, gh, SpaceLandArgs{Name: "feat", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "cannot determine the GitHub user") || !strings.Contains(got, "using pr") {
		t.Errorf("inconclusive auto should say it fell back to pr: %q", got)
	}
	if !strings.Contains(got, "PR https://github.com/owner/repo/pull/1") {
		t.Errorf("fallback should still create a PR: %q", got)
	}
}

func TestRunSpaceLand_UnknownStrategyIsAnError(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.configGetFn = func(_ string, key string) (string, bool, error) {
		if key == "wtg.landStrategy" {
			return "bogus", true, nil
		}
		return "", false, nil
	}
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", NoLink: true}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "unknown wtg.landStrategy") {
		t.Fatalf("expected unknown-strategy error, got %v", err)
	}
}

// --- no remote preflight (#6) ---

func TestRunSpaceLand_NoRemoteSkipsWithClearReason(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/local"}, "/repos")
	r := landRunner()
	r.remotesListFn = func(string) ([]string, error) { return nil, nil }
	r.commitsAheadFn = func(string, string, string) (int, error) {
		t.Error("no-remote repos must be reported before counting commits")
		return 0, nil
	}

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true}, &out)
	if err == nil || !strings.Contains(err.Error(), "needs attention") {
		t.Fatalf("expected attention error, got %v", err)
	}
	if !strings.Contains(out.String(), "no remote configured; wtg land cannot publish it") {
		t.Errorf("expected a clear per-repo reason, got:\n%s", out.String())
	}

	out.Reset()
	_ = RunSpaceLand(t.Context(), dryGit{r}, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true}, &out)
	if !strings.Contains(out.String(), "no remote configured; wtg land cannot publish it") {
		t.Errorf("dry-run should show the same reason, got:\n%s", out.String())
	}
}

func TestRunSpaceLand_MixedNoRemoteStillLandsOtherRepos(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api", "github.com/owner/local"}, "/repos")
	r := landRunner()
	r.remotesListFn = func(repoPath string) ([]string, error) {
		if strings.HasSuffix(repoPath, "/local") {
			return nil, nil
		}
		return []string{"origin"}, nil
	}

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true}, &out)
	if err == nil {
		t.Fatal("a local-only repo needs attention")
	}
	got := out.String()
	if !strings.Contains(got, "landed (merge)") {
		t.Errorf("the remote-backed repo should still land:\n%s", got)
	}
	if !strings.Contains(got, "no remote configured") {
		t.Errorf("the local-only repo should be named:\n%s", got)
	}
}

// --- end-of-life guidance (#9) ---

func TestRunSpaceLand_NothingToLandGivesNextStep(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.commitsAheadFn = func(_, _, _ string) (int, error) { return 0, nil }

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", NoLink: true}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"nothing to land; the branch is integrated", "--delete", "wtg prune --check-pr --delete-branch"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
}

func TestRunSpaceLand_PostLandGuidanceMergeAndPR(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")

	var mergeOut bytes.Buffer
	if err := RunSpaceLand(t.Context(), landRunner(), &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "merge", NoLink: true}, &mergeOut); err != nil {
		t.Fatalf("merge land: %v", err)
	}
	for _, want := range []string{"remove the workspace with --delete", "wtg.landDelete", "wtg prune --delete-branch"} {
		if !strings.Contains(mergeOut.String(), want) {
			t.Errorf("merge guidance missing %q:\n%s", want, mergeOut.String())
		}
	}

	var prOut bytes.Buffer
	if err := RunSpaceLand(t.Context(), landRunner(), &fakeGH{}, SpaceLandArgs{Name: "feat", Strategy: "pr", NoLink: true}, &prOut); err != nil {
		t.Fatalf("pr land: %v", err)
	}
	for _, want := range []string{"survives until the PR merges", "wtg prune --check-pr --delete-branch"} {
		if !strings.Contains(prOut.String(), want) {
			t.Errorf("pr guidance missing %q:\n%s", want, prOut.String())
		}
	}
}

// --- wtg.landDelete (#9) ---

func TestResolveLandDelete_UnanimousAndMixed(t *testing.T) {
	sp := &state.Space{Repos: []state.RepoEntry{
		{Name: "a", RepoPath: "/repos/a"},
		{Name: "b", RepoPath: "/repos/b"},
		{Name: "link", RepoPath: "/repos/link", Symlink: true},
		{Name: "ro", RepoPath: "/repos/ro", ReadOnly: true},
	}}
	values := map[string]bool{"/repos/a": true, "/repos/b": true, "/repos/link": false, "/repos/ro": false}
	r := &testRunner{configGetBoolFn: func(repoPath, key string) (bool, bool, error) {
		if key != "wtg.landDelete" {
			t.Errorf("unexpected key %q", key)
		}
		return values[repoPath], true, nil
	}}

	got, note, err := resolveLandDelete(r, sp, false, false)
	if err != nil || !got || note != "" {
		t.Fatalf("all voters true: got %v note %q err %v", got, note, err)
	}
	if got, _, _ := resolveLandDelete(r, sp, false, true); got {
		t.Error("--no-delete must keep the workspace")
	}
	if got, _, _ := resolveLandDelete(r, sp, true, false); !got {
		t.Error("--delete must remove the workspace")
	}

	values["/repos/b"] = false
	got, note, err = resolveLandDelete(r, sp, false, false)
	if err != nil || got {
		t.Fatalf("mixed config must keep the workspace: got %v err %v", got, err)
	}
	if !strings.Contains(note, "b") || !strings.Contains(note, "--delete") {
		t.Errorf("mixed note should name the repo and the override: %q", note)
	}

	values["/repos/a"] = false
	if got, note, _ := resolveLandDelete(r, sp, false, false); got || note != "" {
		t.Errorf("when nobody opted in there is no note: got %v note %q", got, note)
	}
}

func TestResolveLandDelete_ZeroVotersDoesNotDelete(t *testing.T) {
	sp := &state.Space{Repos: []state.RepoEntry{
		{Name: "link", RepoPath: "/repos/link", Symlink: true},
		{Name: "ro", RepoPath: "/repos/ro", ReadOnly: true},
	}}
	r := &testRunner{}
	got, note, err := resolveLandDelete(r, sp, false, false)
	if err != nil || got || note != "" {
		t.Fatalf("zero voters must keep the workspace: got %v note %q err %v", got, note, err)
	}
}

func TestLandCommand_LandDeleteConfigRemovesWorkspace(t *testing.T) {
	isolateState(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"github.com/owner/api"}, t.TempDir())

	r := landRunner()
	r.worktreeRemoveFn = func(string, string, bool) error { return nil }
	r.configGetFn = func(_ string, key string) (string, bool, error) {
		if key == "wtg.landStrategy" {
			return "merge", true, nil
		}
		return "", false, nil
	}
	r.configGetBoolFn = func(_ string, key string) (bool, bool, error) {
		if key == "wtg.landDelete" {
			return true, true, nil
		}
		return false, false, nil
	}

	if err := LandCommand(r, &fakeGH{}).Run(t.Context(), []string{"land", "feat", "--no-link"}); err != nil {
		t.Fatalf("LandCommand: %v", err)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("wtg.landDelete=true should remove the workspace after a clean land")
	}
}

func TestLandCommand_NoDeleteOverridesConfig(t *testing.T) {
	isolateState(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"github.com/owner/api"}, t.TempDir())

	r := landRunner()
	r.configGetFn = func(_ string, key string) (string, bool, error) {
		if key == "wtg.landStrategy" {
			return "merge", true, nil
		}
		return "", false, nil
	}
	r.configGetBoolFn = func(_ string, key string) (bool, bool, error) {
		if key == "wtg.landDelete" {
			return true, true, nil
		}
		return false, false, nil
	}

	if err := LandCommand(r, &fakeGH{}).Run(t.Context(), []string{"land", "feat", "--no-delete", "--no-link"}); err != nil {
		t.Fatalf("LandCommand: %v", err)
	}
	if _, err := state.Load("feat"); err != nil {
		t.Errorf("--no-delete must keep the workspace: %v", err)
	}
}

func TestLandCommand_DeleteAndNoDeleteConflict(t *testing.T) {
	runner := landRunner()
	err := LandCommand(runner, &fakeGH{}).Run(t.Context(), []string{"land", "feat", "--delete", "--no-delete"})
	if err == nil || !strings.Contains(err.Error(), "cannot be combined") {
		t.Fatalf("expected flag conflict error, got %v", err)
	}
}

// PR numbers are counted per repository, so two repos in one workspace will
// often both get #1. Each PR must still list the other as a sibling.
func TestLinkSiblings_SamePRNumberInDifferentRepos(t *testing.T) {
	gh := &fakeGH{}
	results := []landResult{
		{opResult: opResult{name: "github.com/owner/api"}, pr: remote.PR{Number: 1}},
		{opResult: opResult{name: "github.com/owner/web"}, pr: remote.PR{Number: 1}},
	}

	if err := linkSiblings(t.Context(), gh, "my-feature", results, io.Discard); err != nil {
		t.Fatalf("linkSiblings: %v", err)
	}

	if body := gh.prBodies["owner/api/1"]; !strings.Contains(body, "- owner/web#1") {
		t.Errorf("api PR body must list web as sibling, got %q", body)
	}
	if body := gh.prBodies["owner/web/1"]; !strings.Contains(body, "- owner/api#1") {
		t.Errorf("web PR body must list api as sibling, got %q", body)
	}
}
