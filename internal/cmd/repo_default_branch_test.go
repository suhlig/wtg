package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/suhlig/wtg/internal/git"
)

func TestRunRepoDefaultBranch_OverrideAndMismatch(t *testing.T) {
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
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "develop (override)") {
		t.Errorf("output missing override value: %q", got)
	}
	if !strings.Contains(got, "origin/HEAD points to main") {
		t.Errorf("output missing mismatch warning: %q", got)
	}
}

func TestRunRepoDefaultBranch_Set(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root, "api")

	var gotKey, gotValue, gotRepo string
	r := &testRunner{
		configSetFn: func(repoPath, key, value string) error {
			gotRepo, gotKey, gotValue = repoPath, key, value
			return nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{Set: "develop"}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	if gotKey != git.DefaultBranchConfigKey || gotValue != "develop" {
		t.Errorf("set %q=%q, want %q=develop", gotKey, gotValue, git.DefaultBranchConfigKey)
	}
	if !strings.HasSuffix(gotRepo, "api") {
		t.Errorf("set applied to %q, want api repo", gotRepo)
	}
	if !strings.Contains(out.String(), "develop (override)") {
		t.Errorf("output: %q", out.String())
	}
}

func TestRunRepoDefaultBranch_ClearReDetectsAndCaches(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root, "api")
	stored := map[string]string{git.DefaultBranchConfigKey: "develop"}
	unsetCalled := false

	r := &testRunner{
		configGetFn: func(_, key string) (string, bool, error) {
			v, ok := stored[key]
			return v, ok, nil
		},
		configSetFn: func(_, key, value string) error {
			stored[key] = value
			return nil
		},
		configUnsetFn: func(_, key string) error {
			unsetCalled = true
			delete(stored, key)
			return nil
		},
		symbolicRefFn: func(_, ref string) (string, error) {
			if ref == "refs/remotes/origin/HEAD" {
				return "refs/remotes/origin/main", nil
			}
			return "", nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{Clear: true}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	if !unsetCalled {
		t.Error("expected ConfigUnset to be called")
	}
	if !strings.Contains(out.String(), "main (remote)") {
		t.Errorf("output: %q", out.String())
	}
	if stored[git.DefaultBranchConfigKey] != "main" {
		t.Errorf("re-detected value not cached: %v", stored)
	}
}

func TestRunRepoDefaultBranch_RefreshReportsUpdate(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root, "api")
	stored := map[string]string{git.DefaultBranchConfigKey: "main"}

	r := &testRunner{
		configGetFn: func(_, key string) (string, bool, error) {
			v, ok := stored[key]
			return v, ok, nil
		},
		configSetFn: func(_, key, value string) error {
			stored[key] = value
			return nil
		},
		symbolicRefFn: func(_, ref string) (string, error) {
			if ref == "refs/remotes/origin/HEAD" {
				return "refs/remotes/origin/develop", nil
			}
			return "", nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{Refresh: true}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	if !strings.Contains(out.String(), "develop (remote), was main") {
		t.Errorf("output: %q", out.String())
	}
	if stored[git.DefaultBranchConfigKey] != "develop" {
		t.Errorf("refreshed value not cached: %v", stored)
	}
}

func TestRunRepoDefaultBranch_Unknown(t *testing.T) {
	root := t.TempDir()
	makeRepo(t, root, "api")

	r := &testRunner{
		symbolicRefFn: func(_, _ string) (string, error) {
			return "", errors.New("not a symbolic ref")
		},
		localBranchesFn: func(string) ([]string, error) {
			return []string{"work", "other"}, nil
		},
	}

	var out bytes.Buffer
	if err := RunRepoDefaultBranch(discoverCfg(root, 2), r, []string{"api"}, RepoDefaultBranchOptions{}, &out); err != nil {
		t.Fatalf("RunRepoDefaultBranch: %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "unknown") || !strings.Contains(got, "--set") {
		t.Errorf("output should report unknown with a hint: %q", got)
	}
}
