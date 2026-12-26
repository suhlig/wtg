package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"go.yaml.in/yaml/v3"
)

func writeLegacyState(t *testing.T, sp *state.Space) {
	t.Helper()
	if err := os.MkdirAll(state.DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir legacy dir: %v", err)
	}
	data, err := yaml.Marshal(sp)
	if err != nil {
		t.Fatalf("marshal legacy: %v", err)
	}
	if err := os.WriteFile(filepath.Join(state.DataDir(), sp.Name+".yaml"), data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
}

func TestRunStateShow(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "feat")
	makeSpace(t, "feat", "geoff/feat", dir, []string{"api"}, "/repos")

	var out bytes.Buffer
	if err := RunStateShow([]string{"feat"}, &out); err != nil {
		t.Fatalf("RunStateShow: %v", err)
	}
	got := out.String()
	for _, want := range []string{"name: feat", "branch: geoff/feat", "source: local", "state_file: " + state.LocalStatePath(dir), "api"} {
		if !strings.Contains(got, want) {
			t.Errorf("show output missing %q:\n%s", want, got)
		}
	}
}

func TestRunStateShow_InferredFromCWD(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "feat")
	makeSpace(t, "feat", "geoff/feat", dir, []string{"api"}, "/repos")
	t.Chdir(dir)

	var out bytes.Buffer
	if err := RunStateShow(nil, &out); err != nil {
		t.Fatalf("RunStateShow: %v", err)
	}
	if !strings.Contains(out.String(), "name: feat") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunStateMigrate(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeLegacyState(t, &state.Space{
		Name:      "old",
		Path:      dir,
		Branch:    "old",
		CreatedAt: time.Now(),
	})

	var out bytes.Buffer
	if err := RunStateMigrate(&out); err != nil {
		t.Fatalf("RunStateMigrate: %v", err)
	}
	if !strings.Contains(out.String(), "old: migrated") {
		t.Errorf("output: %q", out.String())
	}
	if _, err := os.Stat(state.LocalStatePath(dir)); err != nil {
		t.Errorf("local state not written: %v", err)
	}
}

func TestRunStateReindex(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	state.SetSpacesRoot(root)
	for _, name := range []string{"alpha", "beta"} {
		makeSpace(t, name, name, filepath.Join(root, name), []string{"api"}, "/repos")
	}
	if err := os.Remove(state.IndexPath()); err != nil {
		t.Fatalf("remove index: %v", err)
	}

	var out bytes.Buffer
	if err := RunStateReindex(&out); err != nil {
		t.Fatalf("RunStateReindex: %v", err)
	}
	if !strings.Contains(out.String(), "indexed 2 workspace(s)") {
		t.Errorf("output: %q", out.String())
	}
	if _, err := os.Stat(state.IndexPath()); err != nil {
		t.Errorf("index not rebuilt: %v", err)
	}
}

func TestRunStateForget(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", filepath.Join(t.TempDir(), "feat"), nil, "/repos")

	var out bytes.Buffer
	if err := RunStateForget("feat", &out); err != nil {
		t.Fatalf("RunStateForget: %v", err)
	}
	if !strings.Contains(out.String(), "forgot feat") {
		t.Errorf("output: %q", out.String())
	}
	out.Reset()
	if err := RunStateForget("feat", &out); err != nil {
		t.Fatalf("second RunStateForget: %v", err)
	}
	if !strings.Contains(out.String(), "not in the index") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunStateForget_RemovesStaleLegacyFile(t *testing.T) {
	isolateState(t)
	// A legacy state file for a workspace whose directory was hand-deleted:
	// forget must remove it so the workspace stops being discovered.
	writeLegacyState(t, &state.Space{Name: "feat", Path: filepath.Join(t.TempDir(), "feat")})

	var out bytes.Buffer
	if err := RunStateForget("feat", &out); err != nil {
		t.Fatalf("RunStateForget: %v", err)
	}
	if !strings.Contains(out.String(), "removed the stale legacy state file") {
		t.Errorf("output: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(state.DataDir(), "feat.yaml")); !os.IsNotExist(err) {
		t.Errorf("stale legacy state file should be removed")
	}
	// The workspace must no longer be discovered; other environments may
	// legitimately contain additional entries (e.g. the running directory).
	entries, err := state.ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	for _, e := range entries {
		if e.Name == "feat" {
			t.Errorf("workspace must not be discovered after forget, got %+v", e)
		}
	}
}

func TestRunStateForget_KeepsLegacyFileForExistingWorkspace(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "feat")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeLegacyState(t, &state.Space{Name: "feat", Path: dir})

	var out bytes.Buffer
	if err := RunStateForget("feat", &out); err != nil {
		t.Fatalf("RunStateForget: %v", err)
	}
	if !strings.Contains(out.String(), "run wtg state migrate") {
		t.Errorf("output should point at migrate: %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(state.DataDir(), "feat.yaml")); err != nil {
		t.Errorf("legacy file for an existing workspace must be kept: %v", err)
	}
}

func TestRunStateForget_DryRunKeepsIndex(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", filepath.Join(t.TempDir(), "feat"), nil, "/repos")
	rec := trace.NewRecorder(true)
	f := trace.NewOsFS(rec)

	var out bytes.Buffer
	if err := RunStateForget("feat", &out, f); err != nil {
		t.Fatalf("RunStateForget dry-run: %v", err)
	}
	if !strings.Contains(out.String(), "would forget feat") {
		t.Errorf("output: %q", out.String())
	}
	data, err := os.ReadFile(state.IndexPath())
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if !strings.Contains(string(data), "feat") {
		t.Errorf("dry-run must keep the index entry: %s", data)
	}
}

func TestRunStatus_MissingStateAndDirectory(t *testing.T) {
	isolateState(t)
	alpha := filepath.Join(t.TempDir(), "alpha")
	beta := filepath.Join(t.TempDir(), "beta")
	makeSpace(t, "alpha", "alpha", alpha, nil, "/repos")
	makeSpace(t, "beta", "beta", beta, nil, "/repos")
	if err := os.Remove(state.LocalStatePath(alpha)); err != nil {
		t.Fatalf("remove alpha state: %v", err)
	}
	if err := os.RemoveAll(beta); err != nil {
		t.Fatalf("remove beta dir: %v", err)
	}

	var out bytes.Buffer
	if err := RunSpaceStatus(&testRunner{}, nil, false, &out); err != nil {
		t.Fatalf("RunSpaceStatus: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "alpha") || !strings.Contains(got, "state missing") {
		t.Errorf("missing state not reported:\n%s", got)
	}
	if !strings.Contains(got, "beta") || !strings.Contains(got, "directory missing") {
		t.Errorf("missing directory not reported:\n%s", got)
	}
}

func TestRunSpaceDelete_RemovesLocalStateAndRoot(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	spaceDir := filepath.Join(root, "feat")
	makeSpace(t, "feat", "feat", spaceDir, nil, "/repos")
	cfg := &config.Config{
		Discovery: config.DiscoveryConfig{RootDir: t.TempDir(), MaxDepth: 1},
		Spaces:    config.SpacesConfig{RootDir: root},
	}

	var out bytes.Buffer
	err := RunSpaceDelete(context.Background(), cfg, &testRunner{}, nil,
		SpaceDeleteArgs{Name: "feat", NoTerminal: true}, strings.NewReader(""), &out)
	if err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(spaceDir); !os.IsNotExist(err) {
		t.Errorf("workspace dir should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(state.LocalStatePath(spaceDir)); !os.IsNotExist(err) {
		t.Errorf("local state should be removed, stat err = %v", err)
	}
}

func TestRunSpaceAdd_LegacyStateRequiresMigrate(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeLegacyState(t, &state.Space{
		Name:      "old",
		Path:      dir,
		Branch:    "old",
		CreatedAt: time.Now(),
	})
	cfg := &config.Config{
		Discovery: config.DiscoveryConfig{RootDir: t.TempDir(), MaxDepth: 1},
		Spaces:    config.SpacesConfig{RootDir: filepath.Dir(dir)},
	}

	var out bytes.Buffer
	err := RunSpaceAdd(cfg, &testRunner{}, SpaceAddArgs{Name: "old", Repos: []string{"api"}}, &out)
	if err == nil || !strings.Contains(err.Error(), "wtg state migrate") {
		t.Fatalf("expected migrate hint, got %v", err)
	}
}
