package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/state"
)

func pruneCloseOutRunner() *testRunner {
	r := pruneRunner(true, "branch is an ancestor of base")
	r.localBranchesFn = func(string) ([]string, error) { return []string{"feat", "scratch"}, nil }
	r.checkIntegratedFn = func(_, _, branch string) (string, bool, error) {
		if branch == "scratch" {
			return "changes not in base", false, nil
		}
		return "branch is an ancestor of base", true, nil
	}
	r.commitsOnNoRemoteFn = func(_, ref string) (int, error) {
		if ref == "refs/heads/scratch" {
			return 2, nil
		}
		return 0, nil
	}
	r.resolveRefFn = func(_, ref string) (string, error) {
		switch ref {
		case "origin/main", "main":
			return "base", nil
		default:
			return "sha-" + ref, nil
		}
	}
	r.commitsAheadFn = func(_, _, branch string) (int, error) {
		if branch == "scratch" {
			return 2, nil
		}
		return 0, nil
	}
	r.lastCommitDateFn = func(string, string) (time.Time, error) { return keptTestTime, nil }
	return r
}

func TestRunSpacePrune_DryRunShowsCloseOutPlan(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneCloseOutRunner()

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		"Close-out: 1 branch not integrated and not on any remote",
		"scratch",
		"would ask: Keep and record this branch?",
		"would record 1 kept branch(es)",
		"would prune",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(state.KeptBranchesPath()); !os.IsNotExist(err) {
		t.Errorf("dry-run must not write the ledger: %v", err)
	}
}

func TestRunSpacePrune_CloseOutKeepsWorkspaceWithoutYesOnNonTerminal(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneCloseOutRunner()

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true}), strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "needing attention") {
		t.Fatalf("expected attention error, got %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "1 kept branch(es) need confirmation") {
		t.Errorf("output = %q", out.String())
	}
	if _, err := state.Load(sp.Name); err != nil {
		t.Errorf("workspace must remain: %v", err)
	}
	if entries, _ := state.ReadKeptBranches(); len(entries) != 0 {
		t.Errorf("no ledger write expected: %+v", entries)
	}
}

func TestRunSpacePrune_YesPrunesAndRecordsCloseOut(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneCloseOutRunner()

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true, Yes: true}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "Close-out:") || !strings.Contains(out.String(), "recorded 1 kept branch(es)") {
		t.Errorf("output = %q", out.String())
	}
	if _, err := state.Load(sp.Name); err == nil {
		t.Error("workspace should be pruned")
	}
	entries, _ := state.ReadKeptBranches()
	if len(entries) != 1 || entries[0].Branch != "scratch" {
		t.Errorf("ledger = %+v", entries)
	}
}

func TestRunSpacePrune_InteractiveCloseOutDefaultsToKeep(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneCloseOutRunner()

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader("\n"), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if _, err := state.Load(sp.Name); err == nil {
		t.Error("workspace should be pruned after default answer")
	}
	if entries, _ := state.ReadKeptBranches(); len(entries) != 1 {
		t.Errorf("ledger = %+v", entries)
	}
}

func TestRunSpacePrune_LeftoversRefusedNonTerminal(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	note := filepath.Join(sp.Path, "notes.txt")
	if err := os.WriteFile(note, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true}), strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "needing attention") {
		t.Fatalf("expected attention error, got %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "notes.txt") || !strings.Contains(got, "--delete-leftovers") {
		t.Errorf("output should name the entry and the flag:\n%s", got)
	}
	if _, err := state.Load(sp.Name); err != nil {
		t.Errorf("workspace must remain: %v", err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Errorf("leftover must remain: %v", err)
	}
}

func TestRunSpacePrune_LeftoversFlagDeletes(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	note := filepath.Join(sp.Path, "notes.txt")
	if err := os.WriteFile(note, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{NoTerminal: true, DeleteLeftovers: true}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(sp.Path); !os.IsNotExist(err) {
		t.Errorf("workspace root should be removed: %v", err)
	}
}

func TestRunSpacePrune_LeftoversInteractivePrompt(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	note := filepath.Join(sp.Path, "notes.txt")
	if err := os.WriteFile(note, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader("n\n"), &out)
	if err == nil || !strings.Contains(err.Error(), "aborted: nothing pruned") {
		t.Fatalf("declined prompt must abort, got %v", err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Errorf("leftover must remain after decline: %v", err)
	}

	out.Reset()
	if err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader("y\n"), &out); err != nil {
		t.Fatalf("RunSpacePrune accept: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(sp.Path); !os.IsNotExist(err) {
		t.Errorf("workspace root should be removed after consent: %v", err)
	}
}

func TestRunSpacePrune_DryRunLeftoversPlan(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	sp := makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	if err := os.WriteFile(filepath.Join(sp.Path, "notes.txt"), []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := pruneRunner(true, "branch is an ancestor of base")

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{"Leftover entries", "notes.txt (file, 7 B)", "would ask: Delete this entry and remove"} {
		if !strings.Contains(got, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, got)
		}
	}
	out.Reset()
	if err := RunSpacePrune(t.Context(), &config.Config{}, dryGit{r}, nil, pruneArgs(SpacePruneArgs{DeleteLeftovers: true}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune flag: %v", err)
	}
	if !strings.Contains(out.String(), "would delete the leftover entries") {
		t.Errorf("output = %q", out.String())
	}
}
