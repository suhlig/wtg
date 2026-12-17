package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/urfave/cli/v3"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// RemoveCommand returns the `wtg remove` command.
func RemoveCommand(runner git.Runner, gh remote.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:      "remove",
		Aliases:   []string{"rm"},
		Usage:     "remove repos from a workspace",
		ArgsUsage: "[<workspace>] <repo>...",
		Description: `Removes the specified repos' worktrees from a workspace and updates go.work.
By default, branches are left untouched — use --delete-branch (-d) or
--force-delete-branch (-D) to also delete them.

Prompts for confirmation if any repo has uncommitted changes or unpushed
commits. To remove all repos at once, use wtg delete instead. -d deletes a
branch whose work is upstream, including a merged pull request, which
git's own ancestry check cannot see after a squash or rebase merge.

A repo argument of "." means the repo containing the current directory.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically.`,
		ShellComplete: completeSpaceMembers,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:    "delete-branch",
				Aliases: []string{"d"},
				Usage:   "delete branch if fully merged into upstream",
			},
			&cli.BoolFlag{
				Name:    "force-delete-branch",
				Aliases: []string{"D"},
				Usage:   "force-delete branch regardless of merge state",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Args().Len() < 1 {
				return fmt.Errorf("usage: wtg remove [<workspace>] <repo>...") //nolint:staticcheck
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			spaceName, repos, err := resolveSpaceAndRepos(runner, cfg, cmd.Args().Slice())
			if err != nil {
				return err
			}
			return RunSpaceRemove(ctx, cfg, runner, gh, SpaceRemoveArgs{
				Name:         spaceName,
				Repos:        repos,
				DeleteBranch: cmd.Bool("delete-branch"),
				ForceBranch:  cmd.Bool("force-delete-branch"),
			}, os.Stdin, os.Stdout, fsys...)
		},
	}
}

// SpaceRemoveArgs holds the parsed arguments for RunSpaceRemove.
type SpaceRemoveArgs struct {
	Name         string
	Repos        []string // short names of repos to remove (required)
	DeleteBranch bool     // -d: delete branch if fully merged
	ForceBranch  bool     // -D: force-delete branch regardless of merge state
}

// RunSpaceRemove removes one or more repos from a workspace by deleting their
// worktrees and updating the go.work file and state. It mirrors the safety
// checks of RunSpaceDelete: uncommitted changes and unpushed commits prompt for
// confirmation before proceeding. gh may be nil: it is only consulted to
// recognise a branch whose pull request was merged (ADR 0019 D12).
//
// Special handling for always.repos entries: if the removed repo is in
// cfg.Always.Repos and was a real worktree (not already a symlink), a symlink
// is restored in its place rather than leaving the repo absent from the space.
// Removing a repo that is currently a symlink leaves it absent (the user
// explicitly opted out for this space).
func RunSpaceRemove(ctx context.Context, cfg *config.Config, runner git.Runner, gh remote.Runner, args SpaceRemoveArgs, in io.Reader, out io.Writer, fsys ...trace.FS) error {
	state.SetSpacesRoot(cfg.Spaces.RootDir)
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	sp, err := state.Load(args.Name)
	if err != nil {
		return fmt.Errorf("load space %q: %w", args.Name, err)
	}
	if sp.IsLegacy() {
		return fmt.Errorf("space %q uses legacy state; run `wtg state migrate` first", args.Name)
	}

	// Index existing repos by name for fast lookup. Names are matched against
	// the space's repos exactly, by a unique basename, or by a unique partial
	// match (see repoInSet).
	stateNames := make([]string, 0, len(sp.Repos))
	byName := make(map[string]state.RepoEntry, len(sp.Repos))
	for _, r := range sp.Repos {
		stateNames = append(stateNames, r.Name)
		byName[r.Name] = r
	}

	var toRemove []state.RepoEntry
	for _, name := range args.Repos {
		canonical, ok, err := repoInSet(stateNames, name)
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("repo %q is not in space %q", name, args.Name)
		}
		toRemove = append(toRemove, byName[canonical])
	}

	if len(toRemove) == len(sp.Repos) {
		return fmt.Errorf("cannot remove all repos from space %q; use `wtg delete` instead", args.Name)
	}

	// Build the always.repos set for restore-symlink logic, canonicalizing each
	// config entry against the space's repo names (exact, unique basename, or
	// unique partial match — see repoInSet) so e.g. a "docs" entry matches the
	// stored name "org/docs".
	// Entries that do not name a repo in this space are irrelevant and skipped.
	alwaysRepos := make(map[string]bool, len(cfg.Always.Repos))
	for _, name := range cfg.Always.Repos {
		canonical, ok, err := repoInSet(stateNames, name)
		if err != nil {
			return err
		}
		if ok {
			alwaysRepos[canonical] = true
		}
	}

	// Pre-flight: gather warnings about uncommitted or unpushed work in
	// parallel (independent per-repo git status calls — see ADR 0023 D3).
	// Symlink entries are skipped — they point to the shared main clone and
	// their state is not specific to this space.
	type warnResult struct {
		msgs     []string
		mergedPR string // "#<n>" when a merged PR already contains the branch's work
	}
	// Only -d needs the PR lookup: -D deletes regardless (ADR 0019 D12).
	checkPR := args.DeleteBranch && !args.ForceBranch
	warnResults := make([]warnResult, len(toRemove))
	var wg sync.WaitGroup
	for i, r := range toRemove {
		if r.Symlink {
			continue
		}
		wg.Add(1)
		go func(i int, r state.RepoEntry) {
			defer wg.Done()
			st, err := runner.Status(r.WorktreePath)
			if err != nil {
				return // worktree may have been externally deleted; skip
			}
			var msgs []string
			if len(st.Files) > 0 {
				msgs = append(msgs, fmt.Sprintf("%s: has uncommitted changes", r.Name))
			}
			branchMsgs, mergedPR := branchWarnings(ctx, runner, gh, r, sp.Branch, st.Branch, checkPR)
			msgs = append(msgs, branchMsgs...)
			warnResults[i] = warnResult{msgs: msgs, mergedPR: mergedPR}
		}(i, r)
	}
	wg.Wait()

	var warnings []string
	mergedPRs := make(map[string]string, len(warnResults))
	for i, wr := range warnResults {
		if wr.mergedPR != "" {
			mergedPRs[toRemove[i].Name] = wr.mergedPR
		}
		warnings = append(warnings, wr.msgs...)
	}

	needsForce := len(warnings) > 0
	if needsForce {
		for _, w := range warnings {
			_, _ = fmt.Fprintf(out, "  %s %s\n", ui.SymWarn, w)
		}
		if trace.IsDryRun(f) {
			_, _ = fmt.Fprintln(out, "would ask: Remove repos anyway?")
		} else {
			ok, err := confirm(bufio.NewReader(in), out, "Remove repos anyway?")
			if err != nil {
				return err
			}
			if !ok {
				return nil
			}
		}
	}

	// Remove worktrees / unlink symlinks. A SymFail result means the entry is
	// still present, so we must not update go.work or state.
	hadError := false
	tbl := ui.NewTableWriter(out)
	for _, r := range toRemove {
		sym, msg := deleteOne(runner, r, sp.Branch, args.DeleteBranch, args.ForceBranch, needsForce, mergedPRs[r.Name], f)
		tbl.Row(r.Name, sym+" "+msg)
		if sym == ui.SymFail {
			hadError = true
		} else {
			// The worktree is gone; prune the now-empty intermediate
			// directories (e.g. the org/group level of a nested repo name).
			removeEmptyParents(r.WorktreePath, sp.Path, f)
		}
	}
	tbl.Flush()

	if hadError {
		return fmt.Errorf("some repos could not be removed; space %q unchanged", args.Name)
	}

	// Compute the repos that remain after removal, restoring symlinks for any
	// always-repo that was a real worktree.
	removeSet := make(map[string]bool, len(toRemove))
	for _, r := range toRemove {
		removeSet[r.Name] = true
	}
	var keepEntries []state.RepoEntry
	for _, r := range sp.Repos {
		if !removeSet[r.Name] {
			keepEntries = append(keepEntries, r)
		}
	}
	// Restore symlinks for removed worktrees that are in always.repos.
	for _, r := range toRemove {
		if !r.Symlink && alwaysRepos[r.Name] {
			// The worktree's parent dirs were pruned above (or never existed if
			// the worktree was externally deleted); recreate them before
			// symlinking, mirroring symlinkStep in workspace.go.
			if err := f.MkdirAll(filepath.Dir(r.WorktreePath), 0o750); err != nil {
				_, _ = fmt.Fprintf(out, "  %s could not restore symlink for %s: %v\n", ui.SymWarn, r.Name, err)
				continue
			}
			if err := f.Symlink(r.RepoPath, r.WorktreePath); err != nil {
				_, _ = fmt.Fprintf(out, "  %s could not restore symlink for %s: %v\n", ui.SymWarn, r.Name, err)
				continue
			}
			keepEntries = append(keepEntries, state.RepoEntry{
				Name:         r.Name,
				RepoPath:     r.RepoPath,
				WorktreePath: r.WorktreePath,
				Symlink:      true,
			})
		}
	}

	// Update go.work when this space has one. Rewrite it for the remaining
	// repos; if none of them have a go.mod, remove the file entirely.
	// go.work.sum is always removed because its entries are stale once the
	// module set changes — the user can regenerate it with `go work sync`.
	goWorkPath := filepath.Join(sp.Path, "go.work")
	goWorkSumPath := filepath.Join(sp.Path, "go.work.sum")
	remainingGoWorkspace := false
	if sp.GoWorkspace {
		remainingTargets := targetsFromState(&state.Space{Repos: keepEntries})
		hasGoMod, anyGoMod := detectGoMods(remainingTargets)
		if anyGoMod {
			remainingGoWorkspace = true
			goVersion := detectGoVersion(remainingTargets, hasGoMod)
			if err := writeGoWork(goWorkPath, sp.Path, remainingTargets, hasGoMod, goVersion, f); err != nil {
				_, _ = fmt.Fprintf(out, "  %s could not update go.work: %v\n", ui.SymWarn, err)
			}
		} else {
			if err := f.Remove(goWorkPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				_, _ = fmt.Fprintf(out, "  %s could not remove go.work: %v\n", ui.SymWarn, err)
			}
		}
		if err := f.Remove(goWorkSumPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(out, "  %s could not remove go.work.sum: %v\n", ui.SymWarn, err)
		}
	}

	updated := *sp
	updated.Repos = keepEntries
	updated.GoWorkspace = remainingGoWorkspace
	if err := state.Save(&updated, f); err != nil {
		return fmt.Errorf("save state: %w", err)
	}

	if isDry(runner, f) {
		_, _ = fmt.Fprintf(out, "%s would remove from space %q\n", ui.SymPlan, args.Name)
	} else {
		_, _ = fmt.Fprintf(out, "%s removed from space %q\n", ui.SymOK, args.Name)
	}
	_, _ = fmt.Fprintf(out, "Workspace root: %s\n", sp.Path)

	removedNames := make([]string, len(toRemove))
	for i, r := range toRemove {
		removedNames[i] = r.Name
	}
	runSpaceScript(cfg, "remove", &updated, removedNames, out, f)
	return nil
}
