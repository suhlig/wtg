package cmd

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// closeOutCandidate is a local branch that is neither integrated into its
// effective base nor present on any remote (ADR 0046 D1).
type closeOutCandidate struct {
	Workspace  string
	RepoName   string
	RepoPath   string
	Remote     string
	Branch     string
	Tip        string
	TipShort   string
	Ahead      int
	LastCommit time.Time
	Base       string // base branch name, without origin/
	BaseRef    string // effective base ref, e.g. origin/main
	Unmerged   bool
	Unpushed   bool
	WillDelete bool // an explicit force-delete would delete this branch
}

func (c closeOutCandidate) stateText() string {
	var parts []string
	if c.Unmerged {
		parts = append(parts, "unmerged")
	}
	if c.Unpushed {
		parts = append(parts, "unpushed")
	}
	return strings.Join(parts, ", ")
}

type closeOutOptions struct {
	checkPR bool
	offline bool
}

// discoverCloseOut finds close-out candidates in every real worktree member of
// sp. Repositories are checked in parallel (ADR 0023, ADR 0046 D6); symlinked
// always.repos and read-only members are left out.
func discoverCloseOut(ctx context.Context, runner git.Runner, gh remote.Runner, sp *state.Space, opts closeOutOptions) []closeOutCandidate {
	type repoResult struct {
		candidates []closeOutCandidate
	}
	results := make([]repoResult, len(sp.Repos))
	var wg sync.WaitGroup
	for i, r := range sp.Repos {
		if r.Symlink || r.ReadOnly {
			continue
		}
		wg.Add(1)
		go func(i int, r state.RepoEntry) {
			defer wg.Done()
			results[i].candidates = discoverRepoCloseOut(ctx, runner, gh, sp, r, opts)
		}(i, r)
	}
	wg.Wait()

	var all []closeOutCandidate
	for _, res := range results {
		all = append(all, res.candidates...)
	}
	return all
}

func discoverRepoCloseOut(ctx context.Context, runner git.Runner, gh remote.Runner, sp *state.Space, r state.RepoEntry, opts closeOutOptions) []closeOutCandidate {
	branches, err := runner.LocalBranches(r.WorktreePath)
	if err != nil || len(branches) == 0 {
		return nil
	}
	sorted := append([]string(nil), branches...)
	sort.Strings(sorted)

	base := r.Base
	if base == "" {
		base, err = defaultBranchReadOnly(runner, r.WorktreePath)
		if err != nil {
			return nil
		}
	}
	baseRef := "origin/" + base
	if _, err := runner.ResolveRef(r.WorktreePath, baseRef); err != nil {
		if _, localErr := runner.ResolveRef(r.WorktreePath, base); localErr != nil {
			return nil
		}
		baseRef = base
	}

	var out []closeOutCandidate
	for _, branch := range sorted {
		if branch == "" {
			continue
		}
		_, integrated, err := runner.CheckIntegrated(r.WorktreePath, baseRef, branch)
		if err != nil || integrated {
			continue
		}
		if opts.checkPR && !opts.offline && gh != nil {
			if mergedPRForBranch(ctx, runner, gh, r, branch) != "" {
				continue
			}
		}
		unpushed, err := runner.CommitsOnNoRemote(r.WorktreePath, "refs/heads/"+branch)
		if err != nil || unpushed == 0 {
			continue
		}
		tip, err := runner.ResolveRef(r.WorktreePath, "refs/heads/"+branch)
		if err != nil {
			continue
		}
		tipShort, err := runner.ShortRev(r.WorktreePath, tip)
		if err != nil {
			tipShort = shortHash(tip)
		}
		ahead, err := runner.CommitsAhead(r.WorktreePath, baseRef, branch)
		if err != nil {
			ahead = unpushed
		}
		lastCommit, _ := runner.LastCommitDate(r.WorktreePath, tip)
		remoteURL, _ := runner.RemoteURL(r.RepoPath, "origin")
		out = append(out, closeOutCandidate{
			Workspace:  sp.Name,
			RepoName:   r.Name,
			RepoPath:   r.RepoPath,
			Remote:     remoteURL,
			Branch:     branch,
			Tip:        tip,
			TipShort:   tipShort,
			Ahead:      ahead,
			LastCommit: lastCommit,
			Base:       base,
			BaseRef:    baseRef,
			Unmerged:   true,
			Unpushed:   true,
		})
	}
	return out
}

func shortHash(hash string) string {
	if len(hash) > 7 {
		return hash[:7]
	}
	return hash
}

// printCloseOut renders the close-out section with copyable recovery commands
// (ADR 0046 D2/D5).
func printCloseOut(w io.Writer, candidates []closeOutCandidate) {
	if len(candidates) == 0 {
		return
	}
	noun := "branches"
	if len(candidates) == 1 {
		noun = "branch"
	}
	_, _ = fmt.Fprintf(w, "Close-out: %d %s not integrated and not on any remote:\n", len(candidates), noun)
	for _, c := range candidates {
		date := "unknown"
		if !c.LastCommit.IsZero() {
			date = c.LastCommit.UTC().Format(time.RFC3339)
		}
		_, _ = fmt.Fprintf(w, "  %s  %s  %s  %d ahead of %s  last commit %s  (%s)  workspace %s\n",
			c.RepoName, c.Branch, c.TipShort, c.Ahead, c.BaseRef, date, c.stateText(), c.Workspace)
		if c.WillDelete {
			_, _ = fmt.Fprintf(w, "    would force-delete with -D\n")
		}
		_, _ = fmt.Fprintf(w, "    (in %s)\n", c.RepoPath)
		_, _ = fmt.Fprintf(w, "    git push -u origin %s\n", c.Branch)
		_, _ = fmt.Fprintf(w, "    git log %s..%s\n", c.BaseRef, c.Branch)
		_, _ = fmt.Fprintf(w, "    git branch -v\n")
		_, _ = fmt.Fprintf(w, "    wtg land %s\n", c.Workspace)
	}
}

func printForceDelete(w io.Writer, sp *state.Space) {
	for _, r := range sp.Repos {
		if r.Symlink || r.ReadOnly {
			continue
		}
		_, _ = fmt.Fprintf(w, "  %s -D will force-delete branch %s in %s\n", ui.SymWarn, sp.Branch, r.Name)
	}
}

func closeOutPrompt(n int) string {
	if n == 1 {
		return "Keep and record this branch?"
	}
	return fmt.Sprintf("Keep and record these %d branches?", n)
}

// ledgerResult records what happened to the ledger write (ADR 0046 D7).
type ledgerResult struct {
	Recorded int    `json:"recorded"`
	Skipped  bool   `json:"skipped,omitempty"`
	Path     string `json:"path,omitempty"`
	Error    string `json:"error,omitempty"`
}

type keptBranchJSON struct {
	Workspace  string `json:"workspace"`
	Repo       string `json:"repo"`
	RepoPath   string `json:"repo_path"`
	Remote     string `json:"remote,omitempty"`
	Branch     string `json:"branch"`
	Tip        string `json:"tip"`
	Base       string `json:"base,omitempty"`
	Ahead      int    `json:"ahead,omitempty"`
	LastCommit string `json:"last_commit,omitempty"`
	State      string `json:"state,omitempty"`
	RecordedAt string `json:"recorded_at,omitempty"`
	LastState  string `json:"last_state,omitempty"`
}

func candidateJSON(c closeOutCandidate) keptBranchJSON {
	j := keptBranchJSON{
		Workspace: c.Workspace,
		Repo:      c.RepoName,
		RepoPath:  c.RepoPath,
		Remote:    c.Remote,
		Branch:    c.Branch,
		Tip:       c.Tip,
		Base:      c.Base,
		Ahead:     c.Ahead,
		State:     c.stateText(),
	}
	if !c.LastCommit.IsZero() {
		j.LastCommit = c.LastCommit.UTC().Format(time.RFC3339)
	}
	return j
}

func ledgerEntryJSON(e state.KeptBranch) keptBranchJSON {
	j := keptBranchJSON{
		Workspace:  e.Workspace,
		Repo:       e.RepoName,
		RepoPath:   e.RepoPath,
		Remote:     e.Remote,
		Branch:     e.Branch,
		Tip:        e.Tip,
		Base:       e.Base,
		LastState:  e.LastState,
		State:      e.LastState,
		RecordedAt: e.RecordedAt.Format(time.RFC3339),
	}
	if j.Repo == "" {
		j.Repo = filepath.Base(e.RepoPath)
	}
	return j
}

// recordKeptCandidates writes the kept branches to the ledger through f
// (ADR 0046 D3/D6/D7). A failed write warns and prints the candidates with
// their recovery commands, but never blocks the removal.
func recordKeptCandidates(candidates []closeOutCandidate, noRecord bool, dry bool, f trace.FS, out io.Writer) ledgerResult {
	if len(candidates) == 0 {
		return ledgerResult{}
	}
	if dry && !trace.IsDryRun(f) {
		f = trace.NewOsFS(trace.NewRecorder(true))
	}
	res := ledgerResult{Path: state.KeptBranchesPath()}
	if noRecord {
		res.Skipped = true
		for _, c := range candidates {
			trace.Note(f, fmt.Sprintf("keep branch %s in %s (not recorded)", c.Branch, c.RepoName))
		}
		return res
	}
	now := time.Now().UTC()
	entries := make([]state.KeptBranch, len(candidates))
	for i, c := range candidates {
		entries[i] = state.KeptBranch{
			RepoPath:   c.RepoPath,
			RepoName:   c.RepoName,
			Remote:     c.Remote,
			Branch:     c.Branch,
			Tip:        c.Tip,
			Base:       c.BaseRef,
			Workspace:  c.Workspace,
			RecordedAt: now,
			LastState:  c.stateText(),
		}
	}
	n, err := state.RecordKeptBranches(entries, f)
	if err != nil {
		res.Error = err.Error()
		printCloseOut(out, candidates)
		_, _ = fmt.Fprintf(out, "  %s kept-branch ledger not saved: %v; the branches remain in git\n", ui.SymWarn, err)
		return res
	}
	res.Recorded = n
	for _, c := range candidates {
		trace.Note(f, fmt.Sprintf("keep branch %s in %s", c.Branch, c.RepoName))
	}
	if dry {
		_, _ = fmt.Fprintf(out, "  %s would record %d kept branch(es) in %s\n", ui.SymPlan, n, state.KeptBranchesPath())
	} else {
		_, _ = fmt.Fprintf(out, "  %s recorded %d kept branch(es) in %s\n", ui.SymOK, n, state.KeptBranchesPath())
	}
	return res
}

// reconcileKept removes entries whose branch no longer exists, is integrated
// into its base, or is now on a remote (ADR 0046 D4). It returns the active
// entries and how many were cleared.
func reconcileKept(runner git.Runner, f trace.FS, persist bool) ([]state.KeptBranch, int, error) {
	entries, err := state.ReadKeptBranches()
	if err != nil {
		return nil, 0, err
	}
	var active []state.KeptBranch
	cleared := 0
	for _, e := range entries {
		if keptEntryResolved(runner, e) {
			cleared++
			continue
		}
		active = append(active, e)
	}
	if persist && cleared > 0 {
		if err := state.ReplaceKeptBranches(active, f); err != nil {
			return active, cleared, err
		}
	}
	return active, cleared, nil
}

func defaultBranchReadOnly(runner git.Runner, repoPath string) (string, error) {
	if r, ok := runner.(interface {
		DefaultBranchReadOnly(string) (string, error)
	}); ok {
		return r.DefaultBranchReadOnly(repoPath)
	}
	return runner.DefaultBranch(repoPath)
}

func keptEntryResolved(runner git.Runner, e state.KeptBranch) bool {
	exists, err := runner.BranchExists(e.RepoPath, e.Branch)
	if err == nil && !exists {
		return true
	}
	if err != nil {
		return false
	}
	baseRef := e.Base
	if baseRef == "" {
		base, err := defaultBranchReadOnly(runner, e.RepoPath)
		if err != nil {
			return false
		}
		baseRef = "origin/" + base
	}
	if _, integrated, err := runner.CheckIntegrated(e.RepoPath, baseRef, e.Branch); err == nil && integrated {
		return true
	}
	if n, err := runner.CommitsOnNoRemote(e.RepoPath, "refs/heads/"+e.Branch); err == nil && n == 0 {
		return true
	}
	return false
}

// KeptCommand returns the `wtg kept` command group (ADR 0046 D4).
func KeptCommand(runner git.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:  "kept",
		Usage: "review and manage kept branches not integrated into their base",
		Description: `Branches that remain after a workspace removal and are neither integrated
into their effective base nor on any remote are recorded in a user-local
ledger at $XDG_STATE_HOME/wtg/kept-branches.yaml (default
~/.local/state/wtg/kept-branches.yaml). The ledger is a reminder only; the
branches themselves stay in git.`,
		Commands: []*cli.Command{
			{
				Name:  "list",
				Usage: "list kept branches, clearing entries that are now resolved",
				Description: `Shows active kept branches with repository, branch, tip, age, last state,
and workspace, and reconciles the ledger: entries whose branch is gone,
integrated into its base, or pushed to a remote are cleared.`,
				Flags: []cli.Flag{outputFormatFlag()},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					return RunKeptList(runner, cmd.String("format"), os.Stdout, fsys...)
				},
			},
			{
				Name:      "forget",
				Usage:     "remove an entry from the kept-branch ledger",
				ArgsUsage: "<repo> <branch>",
				Description: `Removes an entry matching <repo> (path, short name, or base name) and
<branch> from the ledger without touching the branch.`,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					if cmd.Args().Len() != 2 {
						return fmt.Errorf("usage: wtg kept forget <repo> <branch>")
					}
					return RunKeptForget(cmd.Args().Get(0), cmd.Args().Get(1), os.Stdout, fsys...)
				},
			},
		},
	}
}

type keptListJSON struct {
	SchemaVersion int              `json:"schema_version"`
	Branches      []keptBranchJSON `json:"branches"`
	Cleared       int              `json:"cleared,omitempty"`
}

// RunKeptList renders the kept-branch ledger (ADR 0046 D4).
func RunKeptList(runner git.Runner, format string, out io.Writer, fsys ...trace.FS) error {
	if err := validateFormat(format); err != nil {
		return err
	}
	f := cmdFS(fsys...)
	active, cleared, err := reconcileKept(runner, f, true)
	if err != nil {
		return err
	}
	if formatIsJSON(format) {
		doc := keptListJSON{
			SchemaVersion: jsonSchemaVersion,
			Branches:      []keptBranchJSON{},
			Cleared:       cleared,
		}
		for _, e := range active {
			doc.Branches = append(doc.Branches, ledgerEntryJSON(e))
		}
		return writeJSON(out, doc)
	}
	if cleared > 0 {
		word := "entries"
		if cleared == 1 {
			word = "entry"
		}
		_, _ = fmt.Fprintf(out, "Cleared %d resolved kept-branch %s.\n", cleared, word)
	}
	if len(active) == 0 {
		_, _ = fmt.Fprintln(out, "No kept branches.")
		return nil
	}
	now := time.Now()
	tbl := ui.NewTableWriter(out)
	tbl.Row("REPOSITORY", "BRANCH", "TIP", "AGE", "LAST STATE", "WORKSPACE")
	for _, e := range active {
		repo := e.RepoName
		if repo == "" {
			repo = filepath.Base(e.RepoPath)
		}
		tbl.Row(repo, e.Branch, shortHash(e.Tip), formatKeptAge(e.RecordedAt, now), e.LastState, e.Workspace)
	}
	tbl.Flush()
	return nil
}

func formatKeptAge(t, now time.Time) string {
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "0m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// RunKeptForget removes one entry from the ledger without touching the branch.
func RunKeptForget(repo, branch string, out io.Writer, fsys ...trace.FS) error {
	f := cmdFS(fsys...)
	removed, err := state.ForgetKeptBranch(repo, branch, f)
	if err != nil {
		return err
	}
	if !removed {
		_, _ = fmt.Fprintf(out, "%s no kept branch %s %s in the ledger\n", ui.SymWarn, repo, branch)
		return nil
	}
	if trace.IsDry(f) {
		_, _ = fmt.Fprintf(out, "%s would forget %s %s\n", ui.SymPlan, repo, branch)
		return nil
	}
	_, _ = fmt.Fprintf(out, "%s forgot %s %s\n", ui.SymOK, repo, branch)
	return nil
}

func cmdFS(fsys ...trace.FS) trace.FS {
	if len(fsys) > 0 && fsys[0] != nil {
		return fsys[0]
	}
	return trace.NewOsFS(nil)
}

// confirmDefaultYes writes a [Y/n] prompt and returns true for empty input or
// y/Y (ADR 0046 D5).
func confirmDefaultYes(r *bufio.Reader, out io.Writer, message string) (bool, error) {
	_, _ = fmt.Fprintf(out, "%s [Y/n]: ", message)
	line, err := r.ReadString('\n')
	if err != nil && err != io.EOF {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "", "y", "yes":
		return true, nil
	default:
		return false, nil
	}
}
