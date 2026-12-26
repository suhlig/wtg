package cmd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// StatusCommand returns the top-level `wtg status` command.
func StatusCommand(runner git.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:      "status",
		Usage:     "show status of repos and workspaces",
		ArgsUsage: "[<workspace>...]",
		Description: `Without arguments, shows a combined view: main repo clone status at the top,
then per-repo status for every workspace. The workspace containing the current
directory is shown first.

Each workspace repo row shows whether its branch is publishable: "no remote"
when the repo has no remote configured, "not pushed" when a remote exists but
the branch has no upstream, otherwise ahead/behind counts against upstream.

Pass one or more workspace names to show those workspaces explicitly.
Use --long (-l) to expand each dirty repo with its individual file changes.
A workspace argument of "." means the workspace containing the current
directory.`,
		ShellComplete: completeSpaces,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:    "long",
				Aliases: []string{"l"},
				Usage:   "show individual modified files per repo",
			},
			outputFormatFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			names := cmd.Args().Slice()
			detailed := cmd.Bool("long")
			format := cmd.String("format")
			if err := validateFormat(format); err != nil {
				return err
			}
			if len(names) > 0 {
				cfg, err := config.Load(cmd.Root().String("config"))
				if err == nil {
					state.SetSpacesRoot(cfg.Spaces.RootDir)
				}
				if formatIsJSON(format) {
					return RunStatusJSON(cfg, runner, names, os.Stdout, fsys...)
				}
				if err := RunSpaceStatus(runner, names, detailed, os.Stdout, fsys...); err != nil {
					return err
				}
				return nil
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			state.SetSpacesRoot(cfg.Spaces.RootDir)
			if formatIsJSON(format) {
				return RunStatusJSON(cfg, runner, nil, os.Stdout, fsys...)
			}
			_, _ = fmt.Fprintf(os.Stdout, "%s\n", ui.SectionHeader("REPOS"))
			if err := RunRepoStatus(cfg, runner, nil, false, os.Stdout); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(os.Stdout)
			_, _ = fmt.Fprintf(os.Stdout, "%s\n", ui.SectionHeader("SPACES"))
			if err := RunSpaceStatus(runner, nil, detailed, os.Stdout, fsys...); err != nil {
				return err
			}
			return nil
		},
	}
}

// RunSpaceStatus shows workspace status. With no arguments it prints per-repo
// detail for every space; the space containing the current directory is shown
// first. With named spaces it shows full per-repo detail for each. The
// --detailed flag adds individual modified-file listings under each repo row.
func RunSpaceStatus(runner git.Runner, names []string, detailed bool, out io.Writer, fsys ...trace.FS) error {
	if len(names) == 0 {
		entries, err := state.ListEntries()
		if err != nil {
			return fmt.Errorf("list spaces: %w", err)
		}
		var spaces []*state.Space
		var missing []state.Entry
		for _, e := range entries {
			if e.Space != nil {
				spaces = append(spaces, e.Space)
			} else {
				missing = append(missing, e)
			}
		}
		sort.Slice(spaces, func(i, j int) bool { return spaces[i].Name < spaces[j].Name })

		// If CWD is inside a known space, sort that space to the front.
		if current := spaceContainingCWD(spaces); current != nil {
			for i, sp := range spaces {
				if sp.Name == current.Name {
					spaces = append([]*state.Space{sp}, append(spaces[:i:i], spaces[i+1:]...)...)
					break
				}
			}
		}

		for i, sp := range spaces {
			if i > 0 {
				_, _ = fmt.Fprintln(out)
			}
			if err := printSpaceDetail(runner, sp, detailed, out); err != nil {
				return err
			}
		}
		for _, e := range missing {
			_, _ = fmt.Fprintf(out, "%s %s  %s  %s\n",
				ui.Warn.Render(ui.SymWarn), e.Name, ui.Muted.Render(e.Path), e.Missing)
		}
		return printKeptStatus(runner, out, fsys...)
	}

	for i, name := range names {
		if i > 0 {
			_, _ = fmt.Fprintln(out)
		}
		sp, err := state.Load(name)
		if err != nil {
			return fmt.Errorf("load space %q: %w", name, err)
		}
		if err := printSpaceDetail(runner, sp, detailed, out); err != nil {
			return err
		}
	}
	return printKeptStatus(runner, out, fsys...)
}

// workspaceRepoJSON is one repo entry in a workspace's status JSON.
type workspaceRepoJSON struct {
	Name         string `json:"name"`
	RepoPath     string `json:"repo_path"`
	WorktreePath string `json:"worktree_path"`
	Kind         string `json:"kind"`
	Branch       string `json:"branch"`
	Base         string `json:"base,omitempty"`
	Clean        *bool  `json:"clean,omitempty"`
	Modified     int    `json:"modified"`
	Untracked    int    `json:"untracked"`
	Ahead        int    `json:"ahead"`
	Behind       int    `json:"behind"`
	// RemoteState describes how publishable the branch is: "none" (no remote
	// configured), "unpushed" (no upstream), or "pushed". Empty for read-only
	// members and when status is unavailable.
	RemoteState string `json:"remote_state,omitempty"`
	ReadOnly    bool   `json:"read_only"`
	Ref         string `json:"ref,omitempty"`
	Error       string `json:"error,omitempty"`
}

// workspaceStatusJSON is one workspace in the status JSON document.
type workspaceStatusJSON struct {
	Name        string              `json:"name"`
	Path        string              `json:"path"`
	Branch      string              `json:"branch,omitempty"`
	CreatedAt   string              `json:"created_at,omitempty"`
	GoWorkspace bool                `json:"go_workspace"`
	Missing     string              `json:"missing,omitempty"`
	Repos       []workspaceRepoJSON `json:"repos"`
	Drift       []string            `json:"drift,omitempty"`
}

// statusOutputJSON is the top-level `wtg status --format=json` document.
type statusOutputJSON struct {
	SchemaVersion int                   `json:"schema_version"`
	Repos         []mainRepoStatusJSON  `json:"repos"`
	Workspaces    []workspaceStatusJSON `json:"workspaces"`
	KeptBranches  []keptBranchJSON      `json:"kept_branches,omitempty"`
	Attention     []string              `json:"attention"`
}

func buildWorkspaceStatusJSON(runner git.Runner, sp *state.Space, attention *[]string) workspaceStatusJSON {
	w := workspaceStatusJSON{
		Name:        sp.Name,
		Path:        sp.Path,
		Branch:      sp.Branch,
		GoWorkspace: sp.GoWorkspace,
		Repos:       []workspaceRepoJSON{},
	}
	if !sp.CreatedAt.IsZero() {
		w.CreatedAt = sp.CreatedAt.Format(time.RFC3339)
	}
	results := collectSpaceRepos(runner, sp)
	for _, rs := range results {
		kind := "worktree"
		switch {
		case rs.entry.Symlink:
			kind = "symlink"
		case rs.entry.ReadOnly:
			kind = "read_only"
		}
		j := workspaceRepoJSON{
			Name:         rs.entry.Name,
			RepoPath:     rs.entry.RepoPath,
			WorktreePath: rs.entry.WorktreePath,
			Kind:         kind,
			Branch:       rs.st.Branch,
			Base:         rs.entry.Base,
			ReadOnly:     rs.entry.ReadOnly,
			Ref:          rs.entry.Ref,
		}
		if rs.err != nil {
			j.Error = rs.err.Error()
			*attention = append(*attention, fmt.Sprintf("%s/%s: status unavailable: %v", sp.Name, rs.entry.Name, rs.err))
		} else if !rs.entry.Symlink {
			modified, untracked := classifyFiles(rs.st.Files)
			clean := modified == 0 && untracked == 0
			j.Clean = &clean
			j.Modified, j.Untracked = modified, untracked
			j.Ahead, j.Behind = rs.st.Ahead, rs.st.Behind
			if !rs.entry.ReadOnly {
				switch {
				case !rs.remotesOK:
				case len(rs.remotes) == 0:
					j.RemoteState = "none"
				case rs.st.Upstream == "":
					j.RemoteState = "unpushed"
				default:
					j.RemoteState = "pushed"
				}
			}
			if modified+untracked > 0 {
				*attention = append(*attention, fmt.Sprintf("%s/%s: uncommitted changes", sp.Name, rs.entry.Name))
			}
			if !rs.entry.ReadOnly && sp.Branch != "" && rs.st.Branch != sp.Branch {
				on := rs.st.Branch
				if on == "" {
					on = "detached HEAD"
				}
				*attention = append(*attention, fmt.Sprintf("%s/%s: on branch %s, expected %s", sp.Name, rs.entry.Name, on, sp.Branch))
			}
		}
		w.Repos = append(w.Repos, j)
	}
	for _, f := range driftFindings(runner, sp.Repos) {
		w.Drift = append(w.Drift, f.text)
	}
	return w
}

func missingWorkspaceStatusJSON(e state.Entry) workspaceStatusJSON {
	return workspaceStatusJSON{
		Name:    e.Name,
		Path:    e.Path,
		Missing: string(e.Missing),
		Repos:   []workspaceRepoJSON{},
	}
}

// RunStatusJSON emits the `wtg status --format=json` document. With no names
// the document contains the main repo clones and all workspaces; with names it
// contains only the named workspaces. stdout receives only the JSON document
// (ADR 0031 D5).
func RunStatusJSON(cfg *config.Config, runner git.Runner, names []string, out io.Writer, fsys ...trace.FS) error {
	doc := statusOutputJSON{
		SchemaVersion: jsonSchemaVersion,
		Repos:         []mainRepoStatusJSON{},
		Workspaces:    []workspaceStatusJSON{},
		Attention:     []string{},
	}
	if len(names) == 0 {
		if cfg != nil {
			infos, err := collectRepoStatuses(cfg, runner, nil, true)
			if err != nil {
				return err
			}
			for _, info := range infos {
				doc.Repos = append(doc.Repos, info.json())
				doc.Attention = append(doc.Attention, info.attention()...)
			}
		}
		entries, err := state.ListEntries()
		if err != nil {
			return fmt.Errorf("list spaces: %w", err)
		}
		for _, e := range entries {
			if e.Space == nil {
				doc.Workspaces = append(doc.Workspaces, missingWorkspaceStatusJSON(e))
				doc.Attention = append(doc.Attention, fmt.Sprintf("%s: %s", e.Name, e.Missing))
				continue
			}
			doc.Workspaces = append(doc.Workspaces, buildWorkspaceStatusJSON(runner, e.Space, &doc.Attention))
		}
	} else {
		for _, name := range names {
			sp, err := state.Load(name)
			if err != nil {
				return fmt.Errorf("load space %q: %w", name, err)
			}
			doc.Workspaces = append(doc.Workspaces, buildWorkspaceStatusJSON(runner, sp, &doc.Attention))
		}
	}
	sort.Slice(doc.Workspaces, func(i, j int) bool { return doc.Workspaces[i].Name < doc.Workspaces[j].Name })
	if active, _, err := reconcileKept(runner, cmdFS(fsys...), true); err == nil {
		for _, e := range active {
			doc.KeptBranches = append(doc.KeptBranches, ledgerEntryJSON(e))
		}
	}
	return writeJSON(out, doc)
}

// printKeptStatus prints the compact kept-branches section only when the
// ledger has active entries (ADR 0046 D4).
func printKeptStatus(runner git.Runner, out io.Writer, fsys ...trace.FS) error {
	active, cleared, err := reconcileKept(runner, cmdFS(fsys...), true)
	if err != nil {
		return err
	}
	if cleared > 0 {
		word := "entries"
		if cleared == 1 {
			word = "entry"
		}
		_, _ = fmt.Fprintf(out, "\nCleared %d resolved kept-branch %s.\n", cleared, word)
	}
	if len(active) == 0 {
		return nil
	}
	_, _ = fmt.Fprintf(out, "\n%s\n", ui.SectionHeader("KEPT BRANCHES"))
	now := time.Now()
	tbl := ui.NewTableWriter(out)
	for _, e := range active {
		repo := e.RepoName
		if repo == "" {
			repo = filepath.Base(e.RepoPath)
		}
		tbl.Row(repo, e.Branch, shortHash(e.Tip), formatKeptAge(e.RecordedAt, now), e.LastState)
	}
	tbl.Flush()
	return nil
}

// spaceContainingCWD returns the first space whose path contains the current
// working directory, or nil if the CWD is not inside any known space.
func spaceContainingCWD(spaces []*state.Space) *state.Space {
	cwd, err := os.Getwd()
	if err != nil {
		return nil
	}
	for _, sp := range spaces {
		rel, err := filepath.Rel(sp.Path, cwd)
		if err == nil && !strings.HasPrefix(rel, "..") {
			return sp
		}
	}
	return nil
}

// repoStatusResult holds the git status (or error) for one worktree.
type repoStatusResult struct {
	entry     state.RepoEntry
	st        git.RepoStatus
	remotes   []string // configured remote names; nil unless remotesOK
	remotesOK bool     // false when the remote list could not be read
	err       error
}

// collectSpaceRepos gathers status for each non-symlink repo in a space.
func collectSpaceRepos(runner git.Runner, sp *state.Space) []repoStatusResult {
	results := make([]repoStatusResult, len(sp.Repos))
	var g errgroup.Group
	for i, r := range sp.Repos {
		if r.Symlink {
			results[i] = repoStatusResult{entry: r}
			continue
		}
		g.Go(func() error {
			st, err := runner.Status(r.WorktreePath)
			rs := repoStatusResult{entry: r, st: st, err: err}
			// The remote list is what lets the space view say "no remote"
			// or "not pushed" instead of the ambiguous "(local)" (issue #8).
			// On failure it degrades to the upstream-based rendering.
			if err == nil {
				if names, rerr := runner.Remotes(r.WorktreePath); rerr == nil {
					rs.remotes, rs.remotesOK = names, true
				}
			}
			results[i] = rs
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to results[i]
	return results
}

// printSpaceDetail prints the space header followed by a per-repo status table.
// When detailed is true it appends modified-file listings under each dirty repo.
func printSpaceDetail(runner git.Runner, sp *state.Space, detailed bool, out io.Writer) error {
	_, _ = fmt.Fprintf(out, "%s  %s\n",
		ui.Bold.Render(sp.Name),
		ui.Muted.Render(sp.Path),
	)

	results := collectSpaceRepos(runner, sp)

	// Render repo rows into a buffer so column widths are computed across
	// all repos before we interleave file lines in detailed mode.
	var buf bytes.Buffer
	tbl := ui.NewTableWriter(&buf)
	for _, rs := range results {
		switch {
		case rs.entry.Symlink:
			tbl.Row(
				"  "+rs.entry.Name,
				ui.Muted.Render(rs.entry.RepoPath),
				ui.Muted.Render(ui.SymLink+" symlink"),
			)
			continue
		case rs.entry.ReadOnly:
			tbl.Row(append([]string{"  " + rs.entry.Name}, readOnlyStatusCols(rs.entry, rs.st, rs.err)...)...)
			continue
		}
		tbl.Row(append([]string{"  " + rs.entry.Name}, worktreeStatusCols(rs.st, rs.err, sp.Branch, rs.remotes, rs.remotesOK)...)...)
	}
	tbl.Flush()

	if !detailed {
		if _, err := io.Copy(out, &buf); err != nil {
			return err
		}
		return printSpaceDrift(runner, sp, out)
	}

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	for i, rs := range results {
		if i < len(lines) {
			_, _ = fmt.Fprintln(out, lines[i])
		}
		if rs.entry.Symlink {
			continue
		}
		if rs.err == nil {
			for _, f := range rs.st.Files {
				x, y := f.Index, f.Worktree
				if x == '.' {
					x = ' '
				}
				if y == '.' {
					y = ' '
				}
				xStr := ui.Muted.Render(string(x))
				if x != ' ' && x != '?' {
					xStr = ui.OK.Render(string(x))
				}
				yStr := ui.Muted.Render(string(y))
				if y != ' ' && y != '?' {
					yStr = ui.Warn.Render(string(y))
				}
				_, _ = fmt.Fprintf(out, "    %s%s  %s\n", xStr, yStr, f.Path)
			}
		}
	}
	return printSpaceDrift(runner, sp, out)
}

// printSpaceDrift prints the go.work drift lines for one space, if any
// (ADR 0024 D6). Drift is information: it never fails the command.
func printSpaceDrift(runner git.Runner, sp *state.Space, out io.Writer) error {
	lines := renderDrift(driftFindings(runner, sp.Repos))
	if len(lines) == 0 {
		return nil
	}
	for _, line := range lines {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	return nil
}

// readOnlyStatusCols returns the columns for a read-only member: the ref it is
// pinned to or follows instead of a branch, then the working-tree state
// (ADR 0024 D7). A modified worktree is flagged, because a read-only member is
// expected to stay clean.
func readOnlyStatusCols(e state.RepoEntry, st git.RepoStatus, err error) []string {
	if err != nil {
		return []string{readOnlyRefCol(e), ui.Fail.Render(ui.SymFail + " " + err.Error())}
	}
	return []string{readOnlyRefCol(e), statusCol(st.Files)}
}

// readOnlyRefCol renders the ref a read-only member is pinned to or follows.
func readOnlyRefCol(e state.RepoEntry) string {
	ref := e.Ref
	if ref == "" {
		ref = "detached HEAD"
	}
	return ui.Muted.Render(ui.SymReadOnly + " read-only @ " + ref)
}

// worktreeStatusCols returns the branch, status, and publish-state columns for
// one worktree row. The expected branch is the space's branch.
func worktreeStatusCols(st git.RepoStatus, err error, spaceBranch string, remotes []string, remotesOK bool) []string {
	if err != nil {
		return []string{ui.Fail.Render(ui.SymFail + " " + err.Error())}
	}
	return []string{
		branchCol(st.Branch, spaceBranch),
		statusCol(st.Files),
		publishCol(st, remotes, remotesOK),
	}
}

// publishCol renders how publishable the worktree's branch is (issue #8):
// "no remote" when the repo has no remote configured, "not pushed" when a
// remote exists but the branch has no upstream, otherwise the ahead/behind
// rendering. An unreadable remote list degrades to the upstream-based
// rendering. This replaces the ambiguous "(local)" in the space view, so
// `wtg land` and `wtg delete` surprises are predictable.
func publishCol(st git.RepoStatus, remotes []string, remotesOK bool) string {
	switch {
	case !remotesOK:
		return aheadBehindCol(st.Ahead, st.Behind, st.Upstream != "")
	case len(remotes) == 0:
		return ui.Muted.Render("no remote")
	case st.Upstream == "":
		return ui.Muted.Render("not pushed")
	default:
		return aheadBehindCol(st.Ahead, st.Behind, true)
	}
}
