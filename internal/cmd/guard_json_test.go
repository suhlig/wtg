package cmd

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/config"
)

func TestRunSpaceDelete_JSONCarriesKeptBranchesAndLedger(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"api"}, t.TempDir())
	r := closeOutRunner()

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, r, nil, SpaceDeleteArgs{
		Name:       "feat",
		Yes:        true,
		NoTerminal: true,
		Format:     "json",
	}, strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		`"schema_version": 1`,
		`"workspace": "feat"`,
		`"kept_branches": [`,
		`"branch": "scratch"`,
		`"ledger": {`,
		`"recorded": 1`,
		`"outcome": "removed"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("delete JSON missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Close-out:") {
		t.Errorf("human output leaked into JSON stdout:\n%s", got)
	}
}

func TestRunSpacePrune_JSONCarriesKeptBranchesAndLedger(t *testing.T) {
	isolateState(t)
	spacesRoot := t.TempDir()
	repoRoot := t.TempDir()
	makePruneSpace(t, "feat", spacesRoot, 48*time.Hour, repoRoot, "api")
	r := pruneCloseOutRunner()

	var out bytes.Buffer
	if err := RunSpacePrune(t.Context(), &config.Config{}, r, nil, pruneArgs(SpacePruneArgs{
		NoTerminal: true,
		Yes:        true,
		Format:     "json",
	}), strings.NewReader(""), &out); err != nil {
		t.Fatalf("RunSpacePrune: %v\n%s", err, out.String())
	}
	got := out.String()
	for _, want := range []string{
		`"schema_version": 1`,
		`"workspaces": [`,
		`"outcome": "pruned"`,
		`"kept_branches": [`,
		`"branch": "scratch"`,
		`"ledger": {`,
		`"recorded": 1`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("prune JSON missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "Close-out:") {
		t.Errorf("human output leaked into JSON stdout:\n%s", got)
	}
}
