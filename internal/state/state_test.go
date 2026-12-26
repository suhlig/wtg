package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/trace"
)

func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	SetSpacesRoot("")
}

func exampleSpaceAt(path, name string) *Space {
	return &Space{
		Name:      name,
		Path:      path,
		Branch:    "geoff/" + name,
		CreatedAt: time.Date(2026, 3, 27, 10, 0, 0, 0, time.UTC),
		Repos: []RepoEntry{
			{
				Name:         "api",
				RepoPath:     "/Users/geoff/repos/api",
				WorktreePath: filepath.Join(path, "api"),
			},
			{
				Name:         "myorg/frontend",
				RepoPath:     "/Users/geoff/repos/myorg/frontend",
				WorktreePath: filepath.Join(path, "myorg", "frontend"),
			},
		},
		GoWorkspace: true,
	}
}

func TestSaveAndLoad(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	want := exampleSpaceAt(dir, "myfeature")

	if err := Save(want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if _, err := os.Stat(LocalStatePath(dir)); err != nil {
		t.Fatalf("local state file: %v", err)
	}
	data, _ := os.ReadFile(LocalStatePath(dir))
	if !strings.Contains(string(data), "schema_version: 1") {
		t.Errorf("local state missing schema_version: %s", data)
	}
	if info, err := os.Stat(filepath.Join(dir, LocalDirName)); err != nil || info.Mode().Perm() != 0o750 {
		t.Errorf("state dir mode = %v (err %v), want 0750", info.Mode().Perm(), err)
	}
	if info, err := os.Stat(LocalStatePath(dir)); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("state file mode = %v (err %v), want 0600", info.Mode().Perm(), err)
	}

	got, err := Load(want.Name)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.SchemaVersion != SchemaVersion {
		t.Errorf("SchemaVersion = %d, want %d", got.SchemaVersion, SchemaVersion)
	}
	if got.Name != want.Name || got.Branch != want.Branch || got.Path != want.Path {
		t.Errorf("got %+v, want %+v", got, want)
	}
	if !got.CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("CreatedAt: got %v, want %v", got.CreatedAt, want.CreatedAt)
	}
	if got.GoWorkspace != want.GoWorkspace {
		t.Errorf("GoWorkspace: got %v, want %v", got.GoWorkspace, want.GoWorkspace)
	}
	if len(got.Repos) != len(want.Repos) {
		t.Fatalf("Repos: got %d, want %d", len(got.Repos), len(want.Repos))
	}
	for i, r := range got.Repos {
		w := want.Repos[i]
		if r.Name != w.Name || r.RepoPath != w.RepoPath || r.WorktreePath != w.WorktreePath {
			t.Errorf("Repos[%d]: got %+v, want %+v", i, r, w)
		}
	}
	if _, err := os.Stat(IndexPath()); err != nil {
		t.Errorf("index not written: %v", err)
	}
}

func TestLoad_NotFound(t *testing.T) {
	isolate(t)
	_, err := Load("no-such-space")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected fs.ErrNotExist, got %v", err)
	}
}

func TestLoad_InvalidLocalYAML(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	dir := filepath.Join(root, "bad")
	if err := os.MkdirAll(LocalStateDir(dir), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(LocalStatePath(dir), []byte("{not valid yaml: ["), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	if _, err := Load("bad"); err == nil {
		t.Fatal("expected error for invalid YAML, got nil")
	}
}

func TestList_Empty(t *testing.T) {
	isolate(t)
	spaces, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(spaces) != 0 {
		t.Errorf("got %d spaces, want 0", len(spaces))
	}
}

func TestList_MissingRoot(t *testing.T) {
	isolate(t)
	SetSpacesRoot(filepath.Join(t.TempDir(), "nonexistent"))
	spaces, err := List()
	if err != nil {
		t.Fatalf("List with missing root: %v", err)
	}
	if len(spaces) != 0 {
		t.Errorf("got %d spaces, want 0", len(spaces))
	}
}

func TestList_Multiple(t *testing.T) {
	isolate(t)
	names := []string{"alpha", "beta", "gamma"}
	for _, name := range names {
		dir := filepath.Join(t.TempDir(), name)
		if err := Save(exampleSpaceAt(dir, name)); err != nil {
			t.Fatalf("Save %q: %v", name, err)
		}
	}
	spaces, err := List()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(spaces) != len(names) {
		t.Fatalf("got %d spaces, want %d", len(spaces), len(names))
	}
}

func TestDelete(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	s := exampleSpaceAt(dir, "myfeature")
	if err := Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := Delete(s.Name); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := os.Stat(LocalStatePath(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("local state should be removed, stat err = %v", err)
	}
	if _, err := os.Stat(LocalStateDir(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf(".wtg dir should be removed when empty, stat err = %v", err)
	}
	if _, err := Load(s.Name); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after delete, expected fs.ErrNotExist, got %v", err)
	}
	if _, err := os.Stat(IndexPath()); err == nil {
		data, _ := os.ReadFile(IndexPath())
		if strings.Contains(string(data), s.Name) {
			t.Errorf("index still contains deleted workspace: %s", data)
		}
	}
}

func TestDelete_NotFound(t *testing.T) {
	isolate(t)
	err := Delete("no-such-space")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected fs.ErrNotExist, got %v", err)
	}
}

func TestListEntries_ScansRootWithoutIndex(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	dir := filepath.Join(root, "alpha")
	if err := Save(exampleSpaceAt(dir, "alpha")); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.Remove(IndexPath()); err != nil {
		t.Fatalf("remove index: %v", err)
	}

	entries, err := ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "alpha" || entries[0].Missing != MissingNone || entries[0].Space == nil {
		t.Fatalf("unexpected entries: %+v", entries)
	}

	// Load by name also finds the workspace through the root scan and re-indexes it.
	sp, err := Load("alpha")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if sp.Path != dir {
		t.Errorf("Path = %q, want %q", sp.Path, dir)
	}
	entries, err = ListEntries()
	if err != nil {
		t.Fatalf("ListEntries after load: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "alpha" {
		t.Errorf("unexpected entries after load: %+v", entries)
	}
}

func TestListEntries_ReportsMissingStateAndDirectory(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	alpha := filepath.Join(root, "alpha")
	beta := filepath.Join(root, "beta")
	if err := Save(exampleSpaceAt(alpha, "alpha")); err != nil {
		t.Fatalf("Save alpha: %v", err)
	}
	if err := Save(exampleSpaceAt(beta, "beta")); err != nil {
		t.Fatalf("Save beta: %v", err)
	}
	// Remove alpha's detail file but keep its directory.
	if err := os.Remove(LocalStatePath(alpha)); err != nil {
		t.Fatalf("remove alpha state: %v", err)
	}
	// Remove beta's whole directory.
	if err := os.RemoveAll(beta); err != nil {
		t.Fatalf("remove beta dir: %v", err)
	}

	entries, err := ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	byName := map[string]Entry{}
	for _, e := range entries {
		byName[e.Name] = e
	}
	if e, ok := byName["alpha"]; !ok || e.Missing != MissingState || e.Space != nil {
		t.Errorf("alpha entry = %+v, want state missing", e)
	}
	if e, ok := byName["beta"]; !ok || e.Missing != MissingDirectory || e.Space != nil {
		t.Errorf("beta entry = %+v, want directory missing", e)
	}
	// Load reports the specific problem instead of pretending the workspace is gone.
	if _, err := Load("alpha"); !errors.Is(err, ErrStateMissing) {
		t.Errorf("Load alpha err = %v, want ErrStateMissing", err)
	}
	if _, err := Load("beta"); !errors.Is(err, ErrDirectoryMissing) {
		t.Errorf("Load beta err = %v, want ErrDirectoryMissing", err)
	}
}

func TestLoad_LegacyFallbackAndLocalPrecedence(t *testing.T) {
	isolate(t)
	legacyDir := t.TempDir()
	legacy := exampleSpaceAt(legacyDir, "feat")
	legacy.Branch = "legacy-branch"
	if err := os.MkdirAll(DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	data, err := marshalSpace(legacy)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(legacyPath("feat"), data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}

	got, err := Load("feat")
	if err != nil {
		t.Fatalf("Load legacy: %v", err)
	}
	if !got.IsLegacy() || got.Source() != "legacy" || got.Branch != "legacy-branch" {
		t.Errorf("expected legacy fallback, got %+v source=%q", got, got.Source())
	}

	// Local state wins over legacy; a difference is reported.
	localDir := filepath.Join(t.TempDir(), "feat")
	local := exampleSpaceAt(localDir, "feat")
	local.Branch = "local-branch"
	if err := Save(local); err != nil {
		t.Fatalf("Save local: %v", err)
	}
	got, err = Load("feat")
	if err != nil {
		t.Fatalf("Load local: %v", err)
	}
	if got.Source() != "local" || got.Branch != "local-branch" {
		t.Errorf("local should win, got %+v source=%q", got, got.Source())
	}
	info, err := LoadDetailed("feat")
	if err != nil {
		t.Fatalf("LoadDetailed: %v", err)
	}
	if !info.Conflict {
		t.Error("expected a reported conflict between local and legacy state")
	}
}

func TestListEntries_IncludesLegacy(t *testing.T) {
	isolate(t)
	// The directory must exist: a legacy file for a missing directory is
	// reported as missing instead of discoverable.
	dir := filepath.Join(t.TempDir(), "old")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	legacy := exampleSpaceAt(dir, "old")
	data, _ := marshalSpace(legacy)
	if err := os.MkdirAll(DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(legacyPath("old"), data, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	entries, err := ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	if len(entries) != 1 || entries[0].Name != "old" || entries[0].Source != "legacy" || entries[0].Space == nil {
		t.Fatalf("unexpected entries: %+v", entries)
	}
}

func TestListEntries_DuplicateNameIsError(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	writeLocal := func(dir string) {
		if err := os.MkdirAll(LocalStateDir(dir), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		sp := exampleSpaceAt(dir, "dup")
		data, err := marshalSpace(sp)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if err := os.WriteFile(LocalStatePath(dir), data, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	writeLocal(filepath.Join(root, "one"))
	writeLocal(filepath.Join(root, "two"))

	_, err := ListEntries()
	if err == nil || !strings.Contains(err.Error(), "duplicate workspace name") {
		t.Fatalf("expected duplicate name error, got %v", err)
	}
}

func TestLoad_CWDDiscoveryReindexes(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "standalone")
	sp := exampleSpaceAt(dir, "standalone")
	if err := Save(sp); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := os.Remove(IndexPath()); err != nil {
		t.Fatalf("remove index: %v", err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "api"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	t.Chdir(filepath.Join(dir, "api"))
	got, err := Load("standalone")
	if err != nil {
		t.Fatalf("Load from CWD: %v", err)
	}
	if got.Path != dir {
		t.Errorf("Path = %q, want %q", got.Path, dir)
	}
	idx, err := readIndex()
	if err != nil {
		t.Fatalf("readIndex: %v", err)
	}
	if entry, ok := idx.Workspaces["standalone"]; !ok || entry.Path != dir {
		t.Errorf("CWD discovery should re-index workspace, got %+v", idx.Workspaces)
	}
}

func TestMigrate(t *testing.T) {
	isolate(t)
	writeLegacy := func(name, dir string) {
		if err := os.MkdirAll(DataDir(), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		data, err := marshalSpace(exampleSpaceAt(dir, name))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if err := os.WriteFile(legacyPath(name), data, 0o600); err != nil {
			t.Fatalf("write legacy: %v", err)
		}
	}
	okDir := filepath.Join(t.TempDir(), "feat")
	if err := os.MkdirAll(okDir, 0o750); err != nil {
		t.Fatalf("mkdir workspace: %v", err)
	}
	writeLegacy("feat", okDir)
	writeLegacy("gone", filepath.Join(t.TempDir(), "missing"))

	report, err := Migrate()
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	outcome := map[string]MigrateEntry{}
	for _, e := range report {
		outcome[e.Name] = e
	}
	if e := outcome["feat"]; e.Outcome != "migrated" {
		t.Errorf("feat outcome = %+v, want migrated", e)
	}
	if _, err := os.Stat(LocalStatePath(okDir)); err != nil {
		t.Errorf("local state not written: %v", err)
	}
	if _, err := os.Stat(legacyPath("feat")); err != nil {
		t.Errorf("legacy file should be kept for one release: %v", err)
	}
	if e := outcome["gone"]; e.Outcome != "missing directory" {
		t.Errorf("gone outcome = %+v, want missing directory", e)
	}
	if _, err := os.Stat(LocalStatePath(filepath.Join(t.TempDir(), "missing"))); err == nil {
		t.Error("missing workspace should not get a local state file")
	}
}

func TestMigrate_DryRunWritesNothing(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "feat")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	data, _ := marshalSpace(exampleSpaceAt(dir, "feat"))
	if err := os.WriteFile(legacyPath("feat"), data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}

	rec := trace.NewRecorder(true)
	fsys := trace.NewOsFS(rec)
	report, err := Migrate(fsys)
	if err != nil {
		t.Fatalf("Migrate dry-run: %v", err)
	}
	if len(report) != 1 || report[0].Outcome != "would migrate" {
		t.Fatalf("report = %+v, want would migrate", report)
	}
	if _, err := os.Stat(LocalStatePath(dir)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("dry-run must not write local state, stat err = %v", err)
	}
}

func TestReindexAndForget(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	for _, name := range []string{"alpha", "beta"} {
		dir := filepath.Join(root, name)
		if err := Save(exampleSpaceAt(dir, name)); err != nil {
			t.Fatalf("Save %s: %v", name, err)
		}
	}
	if err := os.Remove(IndexPath()); err != nil {
		t.Fatalf("remove index: %v", err)
	}
	n, err := Reindex()
	if err != nil {
		t.Fatalf("Reindex: %v", err)
	}
	if n != 2 {
		t.Errorf("Reindex count = %d, want 2", n)
	}
	idx, err := readIndex()
	if err != nil {
		t.Fatalf("readIndex: %v", err)
	}
	if len(idx.Workspaces) != 2 {
		t.Errorf("index workspaces = %+v, want 2", idx.Workspaces)
	}

	removed, err := Forget("alpha")
	if err != nil || !removed.Index {
		t.Fatalf("Forget alpha = %+v, %v; want Index true, nil", removed, err)
	}
	removed, err = Forget("alpha")
	if err != nil || removed.Index || removed.Legacy {
		t.Fatalf("second Forget alpha = %+v, %v; want nothing removed", removed, err)
	}
	idx, _ = readIndex()
	if _, ok := idx.Workspaces["alpha"]; ok {
		t.Error("alpha should be gone from the index")
	}
}

// writeLegacyFile writes a legacy state file for name pointing at dir.
func writeLegacyFile(t *testing.T, name, dir string) {
	t.Helper()
	if err := os.MkdirAll(DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	data, err := marshalSpace(exampleSpaceAt(dir, name))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(legacyPath(name), data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
}

func TestForget_RemovesLegacyFileForMissingDirectory(t *testing.T) {
	isolate(t)
	// The legacy file points at a directory that does not exist: the workspace
	// was hand-deleted during the compatibility window.
	writeLegacyFile(t, "feat", filepath.Join(t.TempDir(), "feat"))

	res, err := Forget("feat")
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if !res.Legacy {
		t.Errorf("expected Legacy true for a legacy file whose directory is gone, got %+v", res)
	}
	if _, err := os.Stat(legacyPath("feat")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stale legacy state file must be removed, stat err = %v", err)
	}
	// The workspace must no longer be discovered; other environments may
	// legitimately contain additional entries (e.g. the running directory).
	entries, err := ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	for _, e := range entries {
		if e.Name == "feat" {
			t.Errorf("workspace must not be discovered after forget, got %+v", e)
		}
	}
}

func TestForget_KeepsLegacyFileForExistingDirectory(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "feat")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	writeLegacyFile(t, "feat", dir)

	res, err := Forget("feat")
	if err != nil {
		t.Fatalf("Forget: %v", err)
	}
	if res.Legacy || res.LegacyKept == "" {
		t.Errorf("expected the legacy file kept for a live workspace, got %+v", res)
	}
	if _, err := os.Stat(legacyPath("feat")); err != nil {
		t.Errorf("legacy file for an existing workspace must be kept: %v", err)
	}
}

func TestForget_DryRunKeepsLegacyFile(t *testing.T) {
	isolate(t)
	writeLegacyFile(t, "feat", filepath.Join(t.TempDir(), "feat"))

	res, err := Forget("feat", trace.NewOsFS(trace.NewRecorder(true)))
	if err != nil {
		t.Fatalf("Forget dry-run: %v", err)
	}
	if !res.Legacy {
		t.Errorf("dry-run should plan the legacy removal, got %+v", res)
	}
	if _, err := os.Stat(legacyPath("feat")); err != nil {
		t.Errorf("dry-run must not remove the legacy file: %v", err)
	}
}

func TestListEntries_LegacyMissingDirectory(t *testing.T) {
	isolate(t)
	// A legacy file for a hand-deleted workspace must be reported as missing,
	// not as a discoverable workspace.
	writeLegacyFile(t, "feat", filepath.Join(t.TempDir(), "feat"))

	entries, err := ListEntries()
	if err != nil {
		t.Fatalf("ListEntries: %v", err)
	}
	var feat *Entry
	for i := range entries {
		if entries[i].Name == "feat" {
			feat = &entries[i]
		}
	}
	if feat == nil {
		t.Fatal("the legacy entry is missing from ListEntries")
	}
	if feat.Space != nil || feat.Missing != MissingDirectory || feat.Source != "legacy" {
		t.Errorf("entry = %+v, want a legacy entry with MissingDirectory", *feat)
	}
}

func TestReindex_DuplicateNames(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	SetSpacesRoot(root)
	for _, dirName := range []string{"one", "two"} {
		dir := filepath.Join(root, dirName)
		if err := os.MkdirAll(LocalStateDir(dir), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		data, _ := marshalSpace(exampleSpaceAt(dir, "dup"))
		if err := os.WriteFile(LocalStatePath(dir), data, 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	if _, err := Reindex(); err == nil || !strings.Contains(err.Error(), "duplicate workspace name") {
		t.Fatalf("expected duplicate name error, got %v", err)
	}
}

func TestMigrate_ReadOnlyWorkspaceKeepsLegacy(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.MkdirAll(DataDir(), 0o750); err != nil {
		t.Fatalf("mkdir legacy: %v", err)
	}
	data, _ := marshalSpace(exampleSpaceAt(dir, "ro"))
	if err := os.WriteFile(legacyPath("ro"), data, 0o600); err != nil {
		t.Fatalf("write legacy: %v", err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) })

	report, err := Migrate()
	if err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	if len(report) != 1 || report[0].Outcome != "failed" {
		t.Fatalf("report = %+v, want failed", report)
	}
	if _, err := os.Stat(legacyPath("ro")); err != nil {
		t.Errorf("legacy file should be kept on failure: %v", err)
	}
}
