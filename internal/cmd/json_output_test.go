package cmd

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/state"
)

func compareGolden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatalf("mkdir testdata: %v", err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("write golden %s: %v", name, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read golden %s: %v (run with UPDATE_GOLDEN=1 to create)", name, err)
	}
	if got != string(want) {
		t.Errorf("golden %s mismatch:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
	}
}

func makeJSONStatusSpace(t *testing.T, root string) *state.Space {
	t.Helper()
	dir := filepath.Join(root, "spaces", "feat")
	sp := &state.Space{
		Name:        "feat",
		Path:        dir,
		Branch:      "geoff/feat",
		CreatedAt:   time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC),
		GoWorkspace: true,
		Repos: []state.RepoEntry{
			{
				Name:         "github.com/example/api",
				RepoPath:     filepath.Join(root, "api"),
				WorktreePath: filepath.Join(dir, "github.com", "example", "api"),
				Base:         "main",
			},
			{
				Name:         "github.com/example/lib",
				RepoPath:     filepath.Join(root, "lib"),
				WorktreePath: filepath.Join(dir, "github.com", "example", "lib"),
				ReadOnly:     true,
				Ref:          "v2.0.0",
			},
		},
	}
	if err := state.Save(sp); err != nil {
		t.Fatalf("save state: %v", err)
	}
	return sp
}

func statusJSONRunner(t *testing.T, root string, sp *state.Space) *testRunner {
	t.Helper()
	apiWT := sp.Repos[0].WorktreePath
	libWT := sp.Repos[1].WorktreePath
	apiClone := filepath.Join(root, "api")
	libClone := filepath.Join(root, "lib")
	return &testRunner{
		statusFn: func(p string) (git.RepoStatus, error) {
			switch p {
			case apiWT:
				return git.RepoStatus{
					Branch:   "geoff/feat",
					Upstream: "origin/geoff/feat",
					Ahead:    2,
					Files:    []git.FileStatus{{Path: "main.go", Index: 'M', Worktree: '.'}},
				}, nil
			case libWT:
				return git.RepoStatus{}, nil
			case apiClone, libClone:
				return git.RepoStatus{Branch: "main", Upstream: "origin/main"}, nil
			default:
				return git.RepoStatus{}, nil
			}
		},
		defaultBranchFn: func(string) (string, error) { return "main", nil },
		remoteURLFn: func(p, _ string) (string, error) {
			return "https://example.com/" + filepath.Base(p) + ".git", nil
		},
	}
}

func TestStatusJSON_Golden(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	makeRepo(t, root, "api")
	makeRepo(t, root, "lib")
	state.SetSpacesRoot(filepath.Join(root, "spaces"))
	sp := makeJSONStatusSpace(t, root)
	r := statusJSONRunner(t, root, sp)

	var out bytes.Buffer
	if err := RunStatusJSON(discoverCfg(root, 2), r, nil, &out); err != nil {
		t.Fatalf("RunStatusJSON: %v", err)
	}
	got := strings.ReplaceAll(out.String(), root, "$ROOT")
	compareGolden(t, "status.json", got)
}

func TestStatusJSON_NamedWorkspace(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	makeRepo(t, root, "api")
	makeRepo(t, root, "lib")
	sp := makeJSONStatusSpace(t, root)
	r := statusJSONRunner(t, root, sp)

	var out bytes.Buffer
	if err := RunStatusJSON(discoverCfg(root, 2), r, []string{"feat"}, &out); err != nil {
		t.Fatalf("RunStatusJSON: %v", err)
	}
	var doc statusOutputJSON
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if doc.SchemaVersion != jsonSchemaVersion {
		t.Errorf("schema_version = %d, want %d", doc.SchemaVersion, jsonSchemaVersion)
	}
	if len(doc.Repos) != 0 {
		t.Errorf("named status should not include main repos: %+v", doc.Repos)
	}
	if len(doc.Workspaces) != 1 || doc.Workspaces[0].Name != "feat" {
		t.Fatalf("workspaces = %+v", doc.Workspaces)
	}
	if len(doc.Workspaces[0].Repos) != 2 {
		t.Errorf("workspace repos = %+v", doc.Workspaces[0].Repos)
	}
}

func TestStatusJSON_RemoteState(t *testing.T) {
	isolateState(t)
	root := t.TempDir()
	sp := &state.Space{
		Name:      "feat",
		Branch:    "geoff/feat",
		Path:      filepath.Join(root, "spaces", "feat"),
		CreatedAt: time.Now(),
	}
	for _, n := range []string{"none", "unpushed", "pushed"} {
		sp.Repos = append(sp.Repos, state.RepoEntry{
			Name:         n,
			RepoPath:     filepath.Join(root, n),
			WorktreePath: filepath.Join(sp.Path, n),
		})
	}
	if err := state.Save(sp); err != nil {
		t.Fatalf("Save: %v", err)
	}

	r := &testRunner{
		statusFn: func(p string) (git.RepoStatus, error) {
			if filepath.Base(p) == "pushed" {
				return git.RepoStatus{Branch: "geoff/feat", Upstream: "origin/geoff/feat"}, nil
			}
			return git.RepoStatus{Branch: "geoff/feat"}, nil
		},
		remotesListFn: func(p string) ([]string, error) {
			if filepath.Base(p) == "none" {
				return nil, nil
			}
			return []string{"origin"}, nil
		},
	}

	var out bytes.Buffer
	if err := RunStatusJSON(nil, r, []string{"feat"}, &out); err != nil {
		t.Fatalf("RunStatusJSON: %v", err)
	}
	var doc statusOutputJSON
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	want := map[string]string{"none": "none", "unpushed": "unpushed", "pushed": "pushed"}
	for _, rep := range doc.Workspaces[0].Repos {
		if rep.RemoteState != want[rep.Name] {
			t.Errorf("repo %s remote_state = %q, want %q", rep.Name, rep.RemoteState, want[rep.Name])
		}
	}
}

func TestRepoStatusJSON_Golden(t *testing.T) {
	root := t.TempDir()
	apiPath := makeRepo(t, root, "api")
	makeRepo(t, root, "web")
	r := &testRunner{
		statusFn: func(p string) (git.RepoStatus, error) {
			if p == apiPath {
				return git.RepoStatus{Branch: "main", Upstream: "origin/main"}, nil
			}
			return git.RepoStatus{
				Branch:   "feature/x",
				Upstream: "origin/feature/x",
				Ahead:    1,
				Behind:   2,
				Files:    []git.FileStatus{{Path: "web.go", Index: '?', Worktree: '?'}},
			}, nil
		},
		defaultBranchFn: func(string) (string, error) { return "main", nil },
		remoteURLFn: func(p, _ string) (string, error) {
			return "https://example.com/" + filepath.Base(p) + ".git", nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoStatusFormat(discoverCfg(root, 2), r, nil, false, "json", &out); err != nil {
		t.Fatalf("RunRepoStatusFormat: %v", err)
	}
	got := strings.ReplaceAll(out.String(), root, "$ROOT")
	compareGolden(t, "repo-status.json", got)
	// The named-repo path must produce the same schema with one repo.
	if strings.Contains(got, "\"web\"") == false {
		t.Errorf("golden should contain web repo: %s", got)
	}
}

func TestRepoDefaultBranchJSON_Golden(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root, "api")
	r := &testRunner{
		configGetFn: func(_, key string) (string, bool, error) {
			if key == git.DefaultBranchConfigKey {
				return "develop", true, nil
			}
			return "", false, nil
		},
		symbolicRefFn: func(_, ref string) (string, error) {
			if ref == "refs/remotes/origin/HEAD" {
				return "refs/remotes/origin/main", nil
			}
			return "", nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{Format: "json"}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	got := strings.ReplaceAll(out.String(), root, "$ROOT")
	compareGolden(t, "default-branch.json", got)
}

func TestLandDryRunJSON_Golden(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()

	var out bytes.Buffer
	if err := RunSpaceLand(t.Context(), dryGit{r}, &fakeGH{}, SpaceLandArgs{
		Name:     "feat",
		Strategy: "merge",
		NoLink:   true,
		Format:   "json",
	}, &out); err != nil {
		t.Fatalf("RunSpaceLand: %v\n%s", err, out.String())
	}
	compareGolden(t, "land-dry-run.json", out.String())
}

func TestLandJSON_Attention(t *testing.T) {
	isolateState(t)
	makeSpace(t, "feat", "feat", t.TempDir(), []string{"github.com/owner/api"}, "/repos")
	r := landRunner()
	r.statusFn = func(string) (git.RepoStatus, error) { return git.RepoStatus{Branch: "other"}, nil }

	var out bytes.Buffer
	err := RunSpaceLand(t.Context(), r, &fakeGH{}, SpaceLandArgs{Name: "feat", Format: "json"}, &out)
	if err == nil {
		t.Fatal("expected attention error")
	}
	var doc landOutputJSON
	if jsonErr := json.Unmarshal(out.Bytes(), &doc); jsonErr != nil {
		t.Fatalf("decode JSON: %v\n%s", jsonErr, out.String())
	}
	if len(doc.Attention) == 0 || !strings.Contains(doc.Attention[0], "expected feat") {
		t.Errorf("attention = %v", doc.Attention)
	}
	if len(doc.Repos) != 1 || doc.Repos[0].Outcome != "attention" {
		t.Errorf("repos = %+v", doc.Repos)
	}
}

func TestRunPath_JSON(t *testing.T) {
	isolateState(t)
	dir := filepath.Join(t.TempDir(), "feat")
	makeSpace(t, "feat", "feat", dir, nil, "/repos")

	var out bytes.Buffer
	if err := RunPath("feat", "json", &out); err != nil {
		t.Fatalf("RunPath: %v", err)
	}
	var doc struct {
		SchemaVersion int    `json:"schema_version"`
		Path          string `json:"path"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("decode JSON: %v\n%s", err, out.String())
	}
	if doc.SchemaVersion != 1 || doc.Path != dir {
		t.Errorf("got %+v, want schema 1 path %q", doc, dir)
	}
	out.Reset()
	if err := RunPath("feat", "table", &out); err != nil {
		t.Fatalf("RunPath table: %v", err)
	}
	if strings.TrimSpace(out.String()) != dir {
		t.Errorf("table output = %q, want %q", out.String(), dir)
	}
}

func TestRequestedJSON(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"status", "--format=json"}, true},
		{[]string{"status", "--format", "json"}, true},
		{[]string{"status", "--format=table"}, false},
		{[]string{"status"}, false},
		{[]string{"land", "--dry-run", "--format=json"}, true},
	}
	for _, c := range cases {
		if got := RequestedJSON(c.args); got != c.want {
			t.Errorf("RequestedJSON(%v) = %v, want %v", c.args, got, c.want)
		}
	}
}

func TestFormatValidation(t *testing.T) {
	isolateState(t)
	var out bytes.Buffer
	if err := RunPath("x", "yaml", &out); err == nil || !strings.Contains(err.Error(), "invalid --format") {
		t.Errorf("expected invalid format error, got %v", err)
	}
}
