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

	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/ui"
)

// StatusCommand returns the top-level `wtg status` command.
func StatusCommand(runner git.Runner) *cli.Command {
	return &cli.Command{
		Name:      "status",
		Usage:     "show status of repos and workspaces",
		ArgsUsage: "[<workspace>...]",
		Description: `Without arguments, shows a combined view: main repo clone status at the top,
then per-repo status for every workspace. The workspace containing the current
directory is shown first.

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
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			names := cmd.Args().Slice()
			detailed := cmd.Bool("long")
			if len(names) > 0 {
				if cfg, err := config.Load(cmd.Root().String("config")); err == nil {
					state.SetSpacesRoot(cfg.Spaces.RootDir)
				}
				return RunSpaceStatus(runner, names, detailed, os.Stdout)
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			state.SetSpacesRoot(cfg.Spaces.RootDir)
			_, _ = fmt.Fprintf(os.Stdout, "%s\n", ui.SectionHeader("REPOS"))
			if err := RunRepoStatus(cfg, runner, nil, false, os.Stdout); err != nil {
				return err
			}
			_, _ = fmt.Fprintln(os.Stdout)
			_, _ = fmt.Fprintf(os.Stdout, "%s\n", ui.SectionHeader("SPACES"))
			return RunSpaceStatus(runner, nil, detailed, os.Stdout)
		},
	}
}

// RunSpaceStatus shows workspace status. With no arguments it prints per-repo
// detail for every space; the space containing the current directory is shown
// first. With named spaces it shows full per-repo detail for each. The
// --detailed flag adds individual modified-file listings under each repo row.
func RunSpaceStatus(runner git.Runner, names []string, detailed bool, out io.Writer) error {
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
		return nil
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
	entry state.RepoEntry
	st    git.RepoStatus
	err   error
}

// printSpaceDetail prints the space header followed by a per-repo status table.
// When detailed is true it appends modified-file listings under each dirty repo.
func printSpaceDetail(runner git.Runner, sp *state.Space, detailed bool, out io.Writer) error {
	_, _ = fmt.Fprintf(out, "%s  %s\n",
		ui.Bold.Render(sp.Name),
		ui.Muted.Render(sp.Path),
	)

	results := make([]repoStatusResult, len(sp.Repos))
	var g errgroup.Group
	for i, r := range sp.Repos {
		if r.Symlink {
			results[i] = repoStatusResult{entry: r}
			continue
		}
		g.Go(func() error {
			st, err := runner.Status(r.WorktreePath)
			results[i] = repoStatusResult{entry: r, st: st, err: err}
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to results[i]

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
		tbl.Row(append([]string{"  " + rs.entry.Name}, worktreeStatusCols(rs.st, rs.err, sp.Branch)...)...)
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

// worktreeStatusCols returns the branch, status, and ahead/behind columns for
// one worktree row. The expected branch is the space's branch.
func worktreeStatusCols(st git.RepoStatus, err error, spaceBranch string) []string {
	if err != nil {
		return []string{ui.Fail.Render(ui.SymFail + " " + err.Error())}
	}
	return []string{
		branchCol(st.Branch, spaceBranch),
		statusCol(st.Files),
		aheadBehindCol(st.Ahead, st.Behind, st.Upstream != ""),
	}
}
