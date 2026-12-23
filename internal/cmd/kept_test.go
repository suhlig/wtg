package cmd

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
)

var keptTestTime = time.Date(2026, 11, 18, 10, 0, 0, 0, time.UTC)

// closeOutRunner returns a testRunner with a workspace branch "feat" that is
// clean and integrated, plus a non-checked-out branch "scratch" that is
// unmerged and unpushed (a close-out candidate).
func closeOutRunner() *testRunner {
	return &testRunner{
		defaultBranchFn: func(string) (string, error) { return "main", nil },
		localBranchesFn: func(string) ([]string, error) { return []string{"feat", "scratch", "main"}, nil },
		checkIntegratedFn: func(_, baseRef, branch string) (string, bool, error) {
			if branch == "scratch" {
				return "changes not in base", false, nil
			}
			return "branch is an ancestor of base", true, nil
		},
		commitsOnNoRemoteFn: func(_, ref string) (int, error) {
			if ref == "refs/heads/scratch" {
				return 3, nil
			}
			return 0, nil
		},
		resolveRefFn: func(_, ref string) (string, error) {
			switch ref {
			case "refs/heads/scratch":
				return "1234567890abcdef1234567890abcdef12345678", nil
			case "origin/main":
				return "baseline", nil
			case "main":
				return "baseline", nil
			default:
				return "sha-" + ref, nil
			}
		},
		shortRevFn: func(_, rev string) (string, error) {
			if len(rev) > 7 {
				return rev[:7], nil
			}
			return rev, nil
		},
		commitsAheadFn: func(_, _, branch string) (int, error) {
			if branch == "scratch" {
				return 4, nil
			}
			return 0, nil
		},
		lastCommitDateFn: func(_, _ string) (time.Time, error) { return keptTestTime, nil },
		remoteURLFn:      func(string, string) (string, error) { return "git@github.com:example/api.git", nil },
		statusFn:         func(string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "feat"}, nil },
		worktreeRemoveFn: func(string, string, bool) error { return nil },
		branchDeleteFn:   func(string, string, bool) error { return nil },
	}
}

func TestRunSpaceDelete_CloseOut_ReportsAndRecordsKeptBranch(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	sp := makeSpace(t, "feat", "feat", spacePath, []string{"api"}, t.TempDir())
	r := closeOutRunner()

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{
		Name:       "feat",
		Yes:        true,
		NoTerminal: true,
	}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"Close-out: 1 branch not integrated and not on any remote",
		"api", "scratch", "1234567", "4 ahead of origin/main", "2026-11-18T10:00:00Z",
		"(unmerged, unpushed)", "workspace feat",
		"git push -u origin scratch",
		"git log origin/main..scratch",
		"git branch -v",
		"wtg land feat",
		"recorded 1 kept branch(es)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	entries, err := state.ReadKeptBranches()
	if err != nil {
		t.Fatalf("ReadKeptBranches: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("ledger entries = %+v, want 1", entries)
	}
	e := entries[0]
	if e.Branch != "scratch" || e.Tip != "1234567890abcdef1234567890abcdef12345678" ||
		e.RepoName != "api" || e.RepoPath != sp.Repos[0].RepoPath ||
		e.Remote != "git@github.com:example/api.git" || e.Base != "origin/main" ||
		e.Workspace != "feat" || e.LastState != "unmerged, unpushed" {
		t.Errorf("ledger entry = %+v", e)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("state should be deleted")
	}
}

func TestRunSpaceDelete_CloseOut_InteractiveDeclineAborts(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	var removed bool
	r.worktreeRemoveFn = func(string, string, bool) error { removed = true; return nil }

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("n\n"), &out)
	if err == nil || !strings.Contains(err.Error(), "aborted: nothing deleted") {
		t.Fatalf("declined close-out prompt must abort, got %v", err)
	}
	if removed {
		t.Error("no worktree may be removed after declining")
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("state must remain after declining")
	}
	if _, err := state.ReadKeptBranches(); err != nil {
		t.Fatalf("read ledger: %v", err)
	}
	if entries, _ := state.ReadKeptBranches(); len(entries) != 0 {
		t.Errorf("nothing may be recorded after declining: %+v", entries)
	}
}

func TestRunSpaceDelete_CloseOut_InteractiveDefaultKeepsAndRecords(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader("\n"), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	entries, _ := state.ReadKeptBranches()
	if len(entries) != 1 || entries[0].Branch != "scratch" {
		t.Errorf("default answer should keep and record: %+v", entries)
	}
}

func TestRunSpaceDelete_CloseOut_NoTerminalRefusesWithoutYes(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", NoTerminal: true}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("expected refusal mentioning --yes, got %v", err)
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("nothing may be deleted")
	}
}

func TestRunSpaceDelete_CloseOut_IntegratedAndPushedBranchesIgnored(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	r.localBranchesFn = func(string) ([]string, error) { return []string{"feat", "pushed"}, nil }
	r.checkIntegratedFn = func(_, _, branch string) (string, bool, error) {
		if branch == "pushed" {
			return "changes not in base", false, nil
		}
		return "branch is an ancestor of base", true, nil
	}
	r.commitsOnNoRemoteFn = func(_, ref string) (int, error) {
		if ref == "refs/heads/pushed" {
			return 0, nil // on a remote already
		}
		return 0, nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{Name: "feat", Yes: true}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	if strings.Contains(out.String(), "Close-out") {
		t.Errorf("no close-out expected for integrated/pushed branches:\n%s", out.String())
	}
	if entries, _ := state.ReadKeptBranches(); len(entries) != 0 {
		t.Errorf("nothing should be recorded: %+v", entries)
	}
}

func TestRunSpaceDelete_CloseOut_ForceBranchReportsAndSkipsLedger(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	r.localBranchesFn = func(string) ([]string, error) { return []string{"feat"}, nil }
	r.checkIntegratedFn = func(_, _, _ string) (string, bool, error) { return "changes not in base", false, nil }
	r.commitsOnNoRemoteFn = func(_, ref string) (int, error) {
		if ref == "refs/heads/feat" {
			return 2, nil
		}
		return 0, nil
	}
	var deletedForce bool
	r.branchDeleteFn = func(_, branch string, force bool) error {
		if branch == "feat" && force {
			deletedForce = true
		}
		return nil
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{
		Name:        "feat",
		ForceBranch: true,
		Yes:         true,
		NoTerminal:  true,
	}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"-D will force-delete branch feat", "would force-delete with -D", "(unmerged, unpushed)"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if !deletedForce {
		t.Error("expected the branch to be force-deleted")
	}
	if entries, _ := state.ReadKeptBranches(); len(entries) != 0 {
		t.Errorf("a force-deleted branch must not be recorded: %+v", entries)
	}
}

func TestRunSpaceDelete_CloseOut_DryRunShowsPlan(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	rec := trace.NewRecorder(true)
	f := trace.NewOsFS(rec)

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, dryGit{r}, nil, SpaceDeleteArgs{Name: "feat"}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"Close-out:", "would ask: Keep and record this branch?", "would record 1 kept branch(es)"} {
		if !strings.Contains(got, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(state.KeptBranchesPath()); !os.IsNotExist(err) {
		t.Errorf("dry-run must not write the ledger: %v", err)
	}
	var plan []string
	for _, e := range rec.Entries() {
		plan = append(plan, e.Line)
	}
	joined := strings.Join(plan, "\n")
	if !strings.Contains(joined, "kept-branches.yaml") {
		t.Errorf("dry-run plan should show the ledger write:\n%s", joined)
	}
	if !strings.Contains(joined, "keep branch scratch in api") {
		t.Errorf("dry-run plan should show the candidate decision:\n%s", joined)
	}
}

func TestRunSpaceDelete_CloseOut_NoRecordSuppressesLedger(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	rec := trace.NewRecorder(false)
	f := trace.NewOsFS(rec)

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{
		Name:       "feat",
		Yes:        true,
		NoTerminal: true,
		NoRecord:   true,
	}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(state.KeptBranchesPath()); !os.IsNotExist(err) {
		t.Errorf("--no-record must not write the ledger: %v", err)
	}
	var lines []string
	for _, e := range rec.Entries() {
		lines = append(lines, e.Line)
	}
	if !strings.Contains(strings.Join(lines, "\n"), "not recorded") {
		t.Errorf("summary should show the decision without recording:\n%s", strings.Join(lines, "\n"))
	}
}

type failKeptFS struct {
	trace.FS
	err error
}

func (f failKeptFS) WriteFile(path string, data []byte, perm fs.FileMode) error {
	if strings.HasSuffix(path, "kept-branches.yaml") {
		return f.err
	}
	return f.FS.WriteFile(path, data, perm)
}

func TestRunSpaceDelete_CloseOut_LedgerWriteFailureWarnsButDeletes(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()
	f := failKeptFS{FS: trace.NewOsFS(nil), err: errors.New("disk full")}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{
		Name:       "feat",
		Yes:        true,
		NoTerminal: true,
	}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("ledger failure must not block delete: %v\n%s", err, out.String())
	}
	got := out.String()
	if !strings.Contains(got, "kept-branch ledger not saved") || !strings.Contains(got, "scratch") {
		t.Errorf("expected a warning with the candidate, got:\n%s", got)
	}
	if !strings.Contains(got, "git push -u origin scratch") {
		t.Errorf("recovery commands should be printed on ledger failure:\n%s", got)
	}
	if _, err := state.Load("feat"); err == nil {
		t.Error("workspace should still be deleted")
	}
}

// --- kept command ---

func TestRunKeptList_MissingLedgerAndForget(t *testing.T) {
	isolateState(t)
	r := closeOutRunner()
	var out bytes.Buffer
	if err := RunKeptList(r, "table", &out); err != nil {
		t.Fatalf("RunKeptList: %v", err)
	}
	if !strings.Contains(out.String(), "No kept branches.") {
		t.Errorf("output = %q", out.String())
	}

	if _, err := state.RecordKeptBranches([]state.KeptBranch{{
		RepoPath:   "/repos/api",
		RepoName:   "api",
		Branch:     "scratch",
		Tip:        "1234567890abcdef",
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Now().Add(-3 * time.Hour),
		LastState:  "unmerged, unpushed",
	}}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	out.Reset()
	if err := RunKeptForget("api", "scratch", &out); err != nil {
		t.Fatalf("RunKeptForget: %v", err)
	}
	if !strings.Contains(out.String(), "forgot api scratch") {
		t.Errorf("output = %q", out.String())
	}
	out.Reset()
	if err := RunKeptForget("api", "scratch", &out); err != nil {
		t.Fatalf("RunKeptForget missing: %v", err)
	}
	if !strings.Contains(out.String(), "no kept branch") {
		t.Errorf("output = %q", out.String())
	}
}

func TestRunKeptList_ShowsAndReconcilesActiveEntry(t *testing.T) {
	isolateState(t)
	r := closeOutRunner()
	r.branchExistsFn = func(string, string) (bool, error) { return true, nil }
	if _, err := state.RecordKeptBranches([]state.KeptBranch{{
		RepoPath:   "/repos/api",
		RepoName:   "api",
		Branch:     "scratch",
		Tip:        "1234567890abcdef",
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Now().Add(-2 * time.Hour),
		LastState:  "unmerged, unpushed",
	}}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	var out bytes.Buffer
	if err := RunKeptList(r, "table", &out); err != nil {
		t.Fatalf("RunKeptList: %v", err)
	}
	got := out.String()
	for _, want := range []string{"REPOSITORY", "api", "scratch", "1234567", "unmerged, unpushed", "feat"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}

	out.Reset()
	if err := RunKeptList(r, "json", &out); err != nil {
		t.Fatalf("RunKeptList json: %v", err)
	}
	for _, want := range []string{`"schema_version": 1`, `"branch": "scratch"`, `"repo": "api"`, `"last_state": "unmerged, unpushed"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("JSON missing %q:\n%s", want, out.String())
		}
	}
}

func TestRunKeptList_ClearsResolvedEntry(t *testing.T) {
	isolateState(t)
	r := closeOutRunner()
	r.branchExistsFn = func(string, string) (bool, error) { return true, nil }
	r.checkIntegratedFn = func(_, _, _ string) (string, bool, error) {
		return "branch is an ancestor of base", true, nil
	}
	if _, err := state.RecordKeptBranches([]state.KeptBranch{{
		RepoPath:   "/repos/api",
		RepoName:   "api",
		Branch:     "scratch",
		Tip:        "abc",
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Now(),
		LastState:  "unmerged, unpushed",
	}}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	var out bytes.Buffer
	if err := RunKeptList(r, "table", &out); err != nil {
		t.Fatalf("RunKeptList: %v", err)
	}
	if !strings.Contains(out.String(), "Cleared 1 resolved kept-branch entry.") {
		t.Errorf("output = %q", out.String())
	}
	entries, _ := state.ReadKeptBranches()
	if len(entries) != 0 {
		t.Errorf("resolved entry should be removed: %+v", entries)
	}
}

func TestKeptStatus_OnlyShowsWhenNonEmpty(t *testing.T) {
	isolateState(t)
	r := closeOutRunner()
	r.branchExistsFn = func(string, string) (bool, error) { return true, nil }
	var out bytes.Buffer
	if err := printKeptStatus(r, &out); err != nil {
		t.Fatalf("printKeptStatus: %v", err)
	}
	if out.Len() != 0 {
		t.Errorf("empty ledger should print nothing, got %q", out.String())
	}
	if _, err := state.RecordKeptBranches([]state.KeptBranch{{
		RepoPath:   "/repos/api",
		RepoName:   "api",
		Branch:     "scratch",
		Tip:        "1234567890abcdef",
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Now(),
		LastState:  "unmerged, unpushed",
	}}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	if err := printKeptStatus(r, &out); err != nil {
		t.Fatalf("printKeptStatus: %v", err)
	}
	if !strings.Contains(out.String(), "KEPT BRANCHES") || !strings.Contains(out.String(), "scratch") {
		t.Errorf("output = %q", out.String())
	}
}

func TestStatusJSON_IncludesKeptBranches(t *testing.T) {
	isolateState(t)
	t.Chdir(t.TempDir())
	r := closeOutRunner()
	r.branchExistsFn = func(string, string) (bool, error) { return true, nil }
	if _, err := state.RecordKeptBranches([]state.KeptBranch{{
		RepoPath:   "/repos/api",
		RepoName:   "api",
		Branch:     "scratch",
		Tip:        "1234567890abcdef",
		Base:       "origin/main",
		Workspace:  "feat",
		RecordedAt: time.Now(),
		LastState:  "unmerged, unpushed",
	}}); err != nil {
		t.Fatalf("RecordKeptBranches: %v", err)
	}
	var out bytes.Buffer
	if err := RunStatusJSON(nil, r, nil, &out); err != nil {
		t.Fatalf("RunStatusJSON: %v", err)
	}
	if !strings.Contains(out.String(), `"kept_branches"`) || !strings.Contains(out.String(), `"scratch"`) {
		t.Errorf("status JSON missing kept branches:\n%s", out.String())
	}
}
