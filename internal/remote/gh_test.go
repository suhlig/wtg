package remote

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// installFakeGH writes an executable `gh` shim into a temp dir and prepends it
// to PATH. The returned function reads back the invocations the shim recorded,
// one per line as "HOST=<host> <args...>". Behaviour is steered by env vars the
// test sets: GH_AUTH_EXIT, GH_VIEW_JSON, GH_MUTATE_EXIT.
func installFakeGH(t *testing.T) func() []string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake gh shim requires a POSIX shell")
	}
	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls.log")
	script := `#!/bin/sh
printf 'HOST=%s %s\n' "$GH_HOST" "$*" >> "` + logPath + `"
case "$1 $2" in
  "auth status")
    echo "logged in to github.com"
    exit "${GH_AUTH_EXIT:-0}" ;;
  "repo view")
    printf '%s\n' "$GH_VIEW_JSON" ;;
  "pr list")
    printf '%s\n' "$GH_PR_LIST_JSON" ;;
  "api user")
    printf '%s\n' "$GH_API_USER" ;;
esac
exit "${GH_MUTATE_EXIT:-0}"
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o700); err != nil {
		t.Fatalf("write fake gh: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() []string {
		data, err := os.ReadFile(logPath)
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(data)), "\n")
	}
}

func TestSystemRunnerAvailable(t *testing.T) {
	installFakeGH(t)
	if err := NewSystemRunner(nil).Available(); err != nil {
		t.Errorf("Available: %v", err)
	}
}

func TestSystemRunnerAvailableMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if err := NewSystemRunner(nil).Available(); err == nil {
		t.Error("Available should fail when gh is not on PATH")
	}
}

func TestSystemRunnerAuthStatus(t *testing.T) {
	calls := installFakeGH(t)
	if err := NewSystemRunner(nil).AuthStatus(context.Background(), GitHubHost); err != nil {
		t.Fatalf("AuthStatus: %v", err)
	}
	assertCall(t, calls(), "HOST=github.com auth status --hostname github.com")
}

func TestSystemRunnerAuthStatusUnauthenticated(t *testing.T) {
	installFakeGH(t)
	t.Setenv("GH_AUTH_EXIT", "1")
	err := NewSystemRunner(nil).AuthStatus(context.Background(), GitHubHost)
	if err == nil || !strings.Contains(err.Error(), "not authenticated") {
		t.Errorf("expected authentication error, got: %v", err)
	}
}

func TestSystemRunnerViewerLogin(t *testing.T) {
	calls := installFakeGH(t)
	t.Setenv("GH_API_USER", "octocat")
	login, err := NewSystemRunner(nil).ViewerLogin(context.Background(), GitHubHost)
	if err != nil {
		t.Fatalf("ViewerLogin: %v", err)
	}
	if login != "octocat" {
		t.Errorf("login = %q, want octocat", login)
	}
	assertCall(t, calls(), "HOST=github.com api user --jq .login")
}

func TestSystemRunnerViewerLoginEmpty(t *testing.T) {
	installFakeGH(t)
	t.Setenv("GH_API_USER", "")
	if _, err := NewSystemRunner(nil).ViewerLogin(context.Background(), GitHubHost); err == nil {
		t.Error("an empty login must be an error")
	}
}

func TestSystemRunnerIsArchived(t *testing.T) {
	calls := installFakeGH(t)
	t.Setenv("GH_VIEW_JSON", `{"isArchived": true}`)

	got, err := NewSystemRunner(nil).IsArchived(context.Background(), GitHubHost, "owner/foo")
	if err != nil {
		t.Fatalf("IsArchived: %v", err)
	}
	if !got {
		t.Error("IsArchived = false, want true")
	}
	assertCall(t, calls(), "HOST=github.com repo view owner/foo --json isArchived")
}

func TestSystemRunnerArchiveAndUnarchive(t *testing.T) {
	calls := installFakeGH(t)
	if err := NewSystemRunner(nil).Archive(context.Background(), GitHubHost, "owner/foo"); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if err := NewSystemRunner(nil).Unarchive(context.Background(), GitHubHost, "owner/foo"); err != nil {
		t.Fatalf("Unarchive: %v", err)
	}
	got := calls()
	assertCall(t, got, "HOST=github.com repo archive owner/foo --yes")
	assertCall(t, got, "HOST=github.com repo unarchive owner/foo --yes")
}

func TestSystemRunnerArchiveFailure(t *testing.T) {
	installFakeGH(t)
	t.Setenv("GH_MUTATE_EXIT", "1")
	if err := NewSystemRunner(nil).Archive(context.Background(), GitHubHost, "owner/foo"); err == nil {
		t.Error("Archive should surface a gh failure")
	}
}

func TestSystemRunnerFindPRState(t *testing.T) {
	calls := installFakeGH(t)
	t.Setenv("GH_PR_LIST_JSON", `[{"number":42,"url":"https://github.com/owner/foo/pull/42","state":"MERGED","headRefOid":"abc123"}]`)
	pr, found, err := NewSystemRunner(nil).FindPRState(context.Background(), GitHubHost, "owner/foo", "feat")
	if err != nil || !found || pr.State != "MERGED" || pr.Number != 42 || pr.HeadRefOid != "abc123" {
		t.Fatalf("FindPRState: got %+v, found=%v, %v", pr, found, err)
	}
	assertCall(t, calls(), "HOST=github.com pr list --repo owner/foo --head feat --state all --limit 10 --json number,url,state,headRefOid")
}

func TestSystemRunnerFindPRState_MergedWinsOverClosed(t *testing.T) {
	installFakeGH(t)
	// gh lists newest first; a closed re-open attempt must not hide the merge.
	t.Setenv("GH_PR_LIST_JSON", `[{"number":9,"state":"CLOSED","headRefOid":"def456"},{"number":3,"state":"MERGED","headRefOid":"abc123"}]`)
	pr, found, err := NewSystemRunner(nil).FindPRState(context.Background(), GitHubHost, "owner/foo", "feat")
	if err != nil || !found || pr.State != "MERGED" || pr.Number != 3 {
		t.Fatalf("FindPRState: got %+v, found=%v, %v", pr, found, err)
	}
}

func TestSystemRunnerFindPRState_None(t *testing.T) {
	installFakeGH(t)
	t.Setenv("GH_PR_LIST_JSON", "[]")
	pr, found, err := NewSystemRunner(nil).FindPRState(context.Background(), GitHubHost, "owner/foo", "feat")
	if err != nil || found || pr.Number != 0 {
		t.Fatalf("FindPRState: got %+v, found=%v, %v; want no PR", pr, found, err)
	}
}

func assertCall(t *testing.T, calls []string, want string) {
	t.Helper()
	if slices.Contains(calls, want) {
		return
	}
	t.Errorf("gh calls %v do not include %q", calls, want)
}

// installSlowGH puts a `gh` on PATH that sleeps, standing in for a GitHub that
// accepts the request and never answers.
func installSlowGH(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake gh shim requires a POSIX shell")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestSystemRunnerTimesOut(t *testing.T) {
	installSlowGH(t)
	s := NewSystemRunner(nil)
	s.SetTimeout(200 * time.Millisecond)

	start := time.Now()
	_, err := s.IsArchived(context.Background(), GitHubHost, "owner/foo")
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("gh was not interrupted promptly: %s", elapsed)
	}
	for _, want := range []string{"gh repo view owner/foo failed", "timed out after 200ms", "git.network_timeout"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q missing %q", err, want)
		}
	}
	if ops := s.Active(); len(ops) != 0 {
		t.Errorf("finished command still active: %+v", ops)
	}
}

func TestSystemRunnerActive(t *testing.T) {
	installSlowGH(t)
	s := NewSystemRunner(nil)
	s.SetTimeout(0)
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { _, err := s.IsArchived(ctx, GitHubHost, "owner/foo"); done <- err }()

	var ops []ActiveOp
	for deadline := time.Now().Add(5 * time.Second); len(ops) == 0 && time.Now().Before(deadline); {
		ops = s.Active()
		time.Sleep(10 * time.Millisecond)
	}
	if len(ops) != 1 || ops[0].Args[0] != "repo" {
		t.Fatalf("Active() = %+v, want the repo view", ops)
	}
	if got := FormatActive(ops, ops[0].Since.Add(65*time.Second)); !strings.Contains(got, "gh repo view owner/foo") || !strings.Contains(got, "1m5s") {
		t.Errorf("FormatActive = %q", got)
	}

	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("expected an error after cancel")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("gh did not stop after its context was cancelled")
	}
}

func TestSystemRunnerFastCallsUnaffectedByTimeout(t *testing.T) {
	installFakeGH(t)
	t.Setenv("GH_VIEW_JSON", `{"isArchived":false}`)
	s := NewSystemRunner(nil)
	s.SetTimeout(30 * time.Second)
	if _, err := s.IsArchived(context.Background(), GitHubHost, "owner/foo"); err != nil {
		t.Fatalf("IsArchived: %v", err)
	}
}

// A timeout is not "not authenticated": the message must say what happened.
func TestSystemRunnerAuthStatusTimeout(t *testing.T) {
	installSlowGH(t)
	s := NewSystemRunner(nil)
	s.SetTimeout(200 * time.Millisecond)
	err := s.AuthStatus(context.Background(), GitHubHost)
	if err == nil || !strings.Contains(err.Error(), "timed out after 200ms") {
		t.Fatalf("got %v, want a timeout", err)
	}
	if strings.Contains(err.Error(), "not authenticated") {
		t.Errorf("a timeout must not be reported as an authentication failure: %v", err)
	}
}

func TestSystemRunnerInterrupt(t *testing.T) {
	installSlowGH(t)
	s := NewSystemRunner(nil)
	s.SetTimeout(0)

	done := make(chan error, 1)
	go func() { _, err := s.IsArchived(context.Background(), GitHubHost, "owner/foo"); done <- err }()
	for deadline := time.Now().Add(5 * time.Second); len(s.Active()) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	s.Interrupt()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "stopped") {
			t.Errorf("got %v, want a 'stopped' error", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("gh did not stop after Interrupt")
	}
}
