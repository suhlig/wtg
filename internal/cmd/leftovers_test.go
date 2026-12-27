package cmd

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
)

func TestFindLeftovers_ClassifiesAndSkipsOwned(t *testing.T) {
	cfg := &config.Config{
		Always: config.AlwaysConfig{
			Files: []string{"/somewhere/CLAUDE.md"},
			Repos: []string{"shared"},
		},
	}
	root := t.TempDir()
	sp := &state.Space{
		Name:   "feat",
		Branch: "feat",
		Path:   root,
		Repos: []state.RepoEntry{
			{Name: "github.com/org/api", WorktreePath: filepath.Join(root, "github.com", "org", "api")},
			{Name: "shared", WorktreePath: filepath.Join(root, "shared"), Symlink: true},
		},
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(filepath.Join(root, ".wtg"), 0o750))
	must(os.MkdirAll(filepath.Join(root, "github.com", "org", "api"), 0o750))
	must(os.MkdirAll(filepath.Join(root, "notes-dir"), 0o750))
	must(os.MkdirAll(filepath.Join(root, "empty-dir"), 0o750))
	must(os.WriteFile(filepath.Join(root, "notes.txt"), []byte("hello"), 0o600))
	must(os.WriteFile(filepath.Join(root, "empty.txt"), nil, 0o600))
	must(os.WriteFile(filepath.Join(root, "notes-dir", "inner.txt"), []byte("abc"), 0o600))
	must(os.WriteFile(filepath.Join(root, "go.work"), []byte("go 1.22\n"), 0o600))
	must(os.WriteFile(filepath.Join(root, "go.work.sum"), []byte("x\n"), 0o600))
	must(os.WriteFile(filepath.Join(root, "CLAUDE.md"), []byte("context\n"), 0o600))
	outside := t.TempDir()
	must(os.WriteFile(filepath.Join(outside, "keep.txt"), []byte("keep"), 0o600))
	must(os.Symlink(outside, filepath.Join(root, "linked")))
	must(os.Symlink(outside, filepath.Join(root, "shared")))

	got := findLeftovers(cfg, sp)
	byName := map[string]leftoverEntry{}
	for _, e := range got {
		byName[e.Name] = e
	}
	for _, owned := range []string{".wtg", "github.com", "shared", "go.work", "go.work.sum", "CLAUDE.md"} {
		if _, ok := byName[owned]; ok {
			t.Errorf("owned entry %q reported as leftover: %+v", owned, byName[owned])
		}
	}
	for _, want := range []string{"notes.txt", "empty.txt", "notes-dir", "empty-dir", "linked"} {
		if _, ok := byName[want]; !ok {
			t.Errorf("expected leftover %q, got %v", want, byName)
		}
	}
	if e := byName["notes.txt"]; e.Kind != "file" || e.Empty || e.Size != 5 {
		t.Errorf("notes.txt = %+v", e)
	}
	if e := byName["empty.txt"]; e.Kind != "file" || !e.Empty {
		t.Errorf("empty.txt = %+v", e)
	}
	if e := byName["notes-dir"]; e.Kind != "directory" || e.Empty || e.Size != 3 {
		t.Errorf("notes-dir = %+v", e)
	}
	if e := byName["empty-dir"]; e.Kind != "directory" || !e.Empty {
		t.Errorf("empty-dir = %+v", e)
	}
	if e := byName["linked"]; e.Kind != "symlink" {
		t.Errorf("linked = %+v", e)
	}
	if !strings.Contains(byName["empty.txt"].describe(), "(empty)") {
		t.Errorf("empty file description = %q", byName["empty.txt"].describe())
	}
	if !strings.Contains(byName["empty-dir"].describe(), "(empty)") {
		t.Errorf("empty dir description = %q", byName["empty-dir"].describe())
	}
}

func TestRunSpaceDelete_Leftovers_RefusedWithoutFlag(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")
	note := filepath.Join(spacePath, "notes.txt")
	if err := os.WriteFile(note, []byte("scratch\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{
		Name:       "feat",
		Yes:        true, // --yes must not imply --delete-leftovers
		NoTerminal: true,
	}, strings.NewReader(""), &out)
	if err == nil || !strings.Contains(err.Error(), "notes.txt") || !strings.Contains(err.Error(), "--delete-leftovers") {
		t.Fatalf("expected refusal naming the entry and the flag, got %v\n%s", err, out.String())
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("nothing may be deleted on refusal")
	}
	if _, err := os.Stat(note); err != nil {
		t.Errorf("leftover file must remain: %v", err)
	}
	if !strings.Contains(out.String(), "notes.txt (file, 8 B)") {
		t.Errorf("output should list the leftover: %q", out.String())
	}
}

func TestRunSpaceDelete_Leftovers_InteractiveDecline(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")
	note := filepath.Join(spacePath, "notes.txt")
	if err := os.WriteFile(note, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{
		Name: "feat",
	}, strings.NewReader("n\n"), &out)
	if err == nil || !strings.Contains(err.Error(), "aborted: nothing deleted") {
		t.Fatalf("declined prompt must abort, got %v", err)
	}
	if _, err := os.Stat(note); err != nil {
		t.Errorf("leftover must stay after decline: %v", err)
	}
	if _, err := state.Load("feat"); err != nil {
		t.Error("state must remain after decline")
	}
	if !strings.Contains(out.String(), "Delete this entry and remove") {
		t.Errorf("prompt missing from output: %q", out.String())
	}
}

func TestRunSpaceDelete_Leftovers_InteractiveConsentRemovesOnlyLeftovers(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")

	outside := t.TempDir()
	target := filepath.Join(outside, "keep.txt")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(spacePath, "notes.txt")
	dir := filepath.Join(spacePath, "scratch")
	link := filepath.Join(spacePath, "linked")
	if err := os.WriteFile(file, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{
		Name: "feat",
	}, strings.NewReader("y\n"), &out); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	if _, err := os.Lstat(link); !os.IsNotExist(err) {
		t.Errorf("symlink should be removed: %v", err)
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("symlink target must be untouched: %v", err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("leftover file should be removed: %v", err)
	}
	if _, err := os.Stat(spacePath); !os.IsNotExist(err) {
		t.Errorf("workspace root should be removed: %v", err)
	}
}

func TestRunSpaceDelete_Leftovers_FlagDeletesAndRecords(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")
	file := filepath.Join(spacePath, "notes.txt")
	dir := filepath.Join(spacePath, "scratch")
	if err := os.WriteFile(file, []byte("scratch"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}

	rec := trace.NewRecorder(false)
	f := trace.NewOsFS(rec)
	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, &testRunner{}, nil, SpaceDeleteArgs{
		Name:            "feat",
		NoTerminal:      true,
		DeleteLeftovers: true,
	}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("RunSpaceDelete: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(spacePath); !os.IsNotExist(err) {
		t.Errorf("workspace root should be removed: %v", err)
	}
	var lines []string
	for _, e := range rec.Entries() {
		lines = append(lines, e.Line)
	}
	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "remove "+file) {
		t.Errorf("summary should record the file removal:\n%s", joined)
	}
	if !strings.Contains(joined, "remove -r "+dir) {
		t.Errorf("summary should record the directory removal:\n%s", joined)
	}
}

func TestRunSpaceDelete_Leftovers_DryRunListsAndPlans(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, nil, "")
	note := filepath.Join(spacePath, "notes.txt")
	if err := os.WriteFile(note, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	rec := trace.NewRecorder(true)
	f := trace.NewOsFS(rec)
	var out bytes.Buffer
	if err := RunSpaceDelete(t.Context(), &config.Config{}, dryGit{&testRunner{}}, nil, SpaceDeleteArgs{
		Name: "feat",
	}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("RunSpaceDelete: %v", err)
	}
	got := out.String()
	for _, want := range []string{"Leftover entries", "notes.txt (file, (empty))", "would ask: Delete this entry and remove"} {
		if !strings.Contains(got, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, got)
		}
	}
	if _, err := os.Stat(note); err != nil {
		t.Errorf("dry-run must not remove the leftover: %v", err)
	}

	out.Reset()
	if err := RunSpaceDelete(t.Context(), &config.Config{}, dryGit{&testRunner{}}, nil, SpaceDeleteArgs{
		Name:            "feat",
		DeleteLeftovers: true,
	}, strings.NewReader(""), &out, f); err != nil {
		t.Fatalf("RunSpaceDelete with flag: %v", err)
	}
	if !strings.Contains(out.String(), "would delete the leftover entries") {
		t.Errorf("dry-run with flag should say it would delete:\n%s", out.String())
	}
}

func TestLandCommand_DeleteLeftoversRequiresDelete(t *testing.T) {
	isolateState(t)
	spacePath := t.TempDir()
	makeSpace(t, "feat", "feat", spacePath, []string{"github.com/owner/api"}, t.TempDir())
	err := LandCommand(landRunner(), &fakeGH{}).Run(t.Context(), []string{"land", "feat", "--delete-leftovers", "--no-link"})
	if err == nil || !strings.Contains(err.Error(), "requires workspace deletion") {
		t.Fatalf("expected --delete-leftovers to require workspace deletion, got %v", err)
	}
}
