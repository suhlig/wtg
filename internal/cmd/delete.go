package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// DeleteCommand returns the `wtg delete` command.
func DeleteCommand(runner git.Runner, gh remote.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:      "delete",
		Usage:     "delete a workspace and optionally its branches",
		ArgsUsage: "[<workspace>]",
		Description: `Removes all worktrees in the workspace. By default, branches are left
untouched — use --delete-branch (-d) to delete merged branches or
--force-delete-branch (-D) to force-delete regardless of merge state.
A read-only member has no branch of its own, so -d and -D do not apply to it.

Prompts for confirmation if any repo has uncommitted changes or commits that
exist on no remote. Pass --yes to answer the prompt in scripts; without --yes
and without a terminal, delete refuses. A declined prompt exits non-zero, so
"wtg land && wtg delete && ..." stops. -d deletes a branch when no commit
exists only on it; a merged pull request for the branch counts as upstream
too, so a squash- or rebase-merged branch can be deleted with -d.

A repo whose always.secrets copy differs from the main clone (or whose source
no longer exists) is kept, with its branch, and delete exits non-zero; resolve
the difference and run delete again.

The workspace root directory is removed after worktrees are cleaned up.

Before removing worktrees, delete reports any local branch that is neither integrated into its effective base nor on a remote, keeps and records those branches in $XDG_STATE_HOME/wtg/kept-branches.yaml unless --no-record is given, and opens an interactive keep/record prompt (--yes accepts it; without --yes and without a terminal delete refuses). An explicit -D override names the branches it will force-delete before confirmation.

Anything in the workspace root that wtg did not create is a leftover entry.
On a terminal, delete lists leftovers and asks before removing them; without a
terminal it refuses and exits non-zero unless --delete-leftovers is passed.
--yes does not imply --delete-leftovers.

The workspace argument is optional when the current directory is inside a
known workspace — it will be inferred automatically. Pass "." to name the
workspace containing the current directory.`,
		ShellComplete: completeSpaces,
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
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "answer the confirmation prompt with yes (required when stdin is not a terminal)",
			},
			&cli.BoolFlag{
				Name:  "delete-leftovers",
				Usage: "delete leftover entries in the workspace root without asking (never implied by --yes)",
			},
			&cli.BoolFlag{
				Name:  "no-record",
				Usage: "do not record kept branches in the user-local ledger",
			},
			outputFormatFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			spaceName, err := resolveSpaceArg(cmd.Args().First(), cmd.Args().Len() == 0)
			if err != nil {
				return err
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			return RunSpaceDelete(ctx, cfg, runner, gh, SpaceDeleteArgs{
				Name:            spaceName,
				DeleteBranch:    cmd.Bool("delete-branch"),
				ForceBranch:     cmd.Bool("force-delete-branch"),
				Yes:             cmd.Bool("yes"),
				NoTerminal:      !term.IsTerminal(int(os.Stdin.Fd())),
				DeleteLeftovers: cmd.Bool("delete-leftovers"),
				NoRecord:        cmd.Bool("no-record"),
				Format:          cmd.String("format"),
				Progress:        os.Stderr,
			}, os.Stdin, os.Stdout, fsys...)
		},
	}
}

// SpaceDeleteArgs holds the parsed arguments for RunSpaceDelete.
type SpaceDeleteArgs struct {
	Name            string
	DeleteBranch    bool // -d: delete branch if no commit exists only on it
	ForceBranch     bool // -D: force-delete branch regardless of merge state
	Yes             bool // --yes: skip the confirmation prompt
	NoTerminal      bool // stdin is not a terminal: refuse to prompt unless Yes is set
	DeleteLeftovers bool // --delete-leftovers: explicit consent to delete leftover entries
	NoRecord        bool // --no-record: do not write the kept-branch ledger
	Format          string
	// Progress receives human-readable progress and prompts when Format is
	// json; stdout then carries only the JSON document (ADR 0031 D5).
	Progress io.Writer
	// SkipCloseOut suppresses close-out discovery, prompting, and recording;
	// prune performs them once for the whole batch.
	SkipCloseOut bool
}

// RunSpaceDelete removes all worktrees belonging to a space. If -d or -D is
// set, branches are also deleted. Prompts the user when uncommitted changes or
// unpushed commits are detected; only deletes state once all removals succeed.
// gh may be nil: it is only consulted to recognise a branch whose pull request
// was merged (ADR 0019 D12).
func RunSpaceDelete(ctx context.Context, cfg *config.Config, runner git.Runner, gh remote.Runner, args SpaceDeleteArgs, in io.Reader, out io.Writer, fsys ...trace.FS) error {
	if err := validateFormat(args.Format); err != nil {
		return err
	}
	state.SetSpacesRoot(cfg.Spaces.RootDir)
	f := cmdFS(fsys...)
	dry := isDry(runner, f)
	if trace.IsDry(runner) && !trace.IsDryRun(f) {
		f = trace.NewOsFS(trace.NewRecorder(true))
	}
	jsonMode := formatIsJSON(args.Format)
	human := out
	if jsonMode {
		if args.Progress != nil {
			human = args.Progress
		} else {
			human = io.Discard
		}
	}
	br := bufio.NewReader(in)
	sp, err := state.Load(args.Name)
	if err != nil {
		return fmt.Errorf("load space %q: %w", args.Name, err)
	}
	if sp.IsLegacy() {
		_, _ = fmt.Fprintf(human, "  %s space %q uses legacy state; run `wtg state migrate` to move it into the workspace\n",
			ui.SymWarn, args.Name)
	}

	// ADR 0047: classify and list leftovers before anything is removed, and
	// obtain consent (proceed here; removal happens after worktrees and state).
	leftovers := findLeftovers(cfg, sp)
	if len(leftovers) > 0 {
		printLeftovers(human, sp.Path, leftovers)
	}

	// ADR 0046: discover branches that are neither integrated nor on a remote
	// before anything is removed.
	checkPR := args.DeleteBranch && !args.ForceBranch
	var candidates []closeOutCandidate
	if !args.SkipCloseOut {
		candidates = discoverCloseOut(ctx, runner, gh, sp, closeOutOptions{checkPR: checkPR})
		if args.ForceBranch {
			for i := range candidates {
				if candidates[i].Branch == sp.Branch {
					candidates[i].WillDelete = true
				}
			}
			printForceDelete(human, sp)
		}
		printCloseOut(human, candidates)
	}

	// Pre-flight: gather warnings about uncommitted or unpushed work in
	// parallel (independent per-repo git status calls — see ADR 0023 D3).
	// Symlink entries point to the shared main clone; their state is not
	// specific to this space, so they are excluded from pre-flight checks.
	type warnResult struct {
		msgs     []string
		secret   []string // always.secrets files that differ from the main clone
		mergedPR string   // "#<n>" when a merged PR already contains the branch's work
	}
	warnResults := make([]warnResult, len(sp.Repos))
	labels := make(map[string]string, len(sp.Repos))
	for _, r := range sp.Repos {
		labels[r.WorktreePath] = r.Name
	}
	stopSlow := noticeSlow(runners{runner, gh}, labelByPath(labels))
	var wg sync.WaitGroup
	for i, r := range sp.Repos {
		if r.Symlink {
			continue
		}
		wg.Add(1)
		go func(i int, r state.RepoEntry) {
			defer wg.Done()
			st, err := runner.Status(r.WorktreePath)
			if err != nil {
				// A worktree directory that was removed outside wtg cannot be
				// inspected; report it so the confirmation and the removal loop
				// below explain what happened instead of failing abruptly.
				if _, statErr := os.Stat(r.WorktreePath); errors.Is(statErr, fs.ErrNotExist) {
					warnResults[i] = warnResult{msgs: []string{fmt.Sprintf("%s: worktree directory is missing", r.Name)}}
				}
				return
			}
			var msgs []string
			if len(st.Files) > 0 {
				msgs = append(msgs, fmt.Sprintf("%s: has uncommitted changes", r.Name))
			}
			branchMsgs, mergedPR := branchWarnings(ctx, runner, gh, r, sp.Branch, st.Branch, checkPR)
			msgs = append(msgs, branchMsgs...)
			warnResults[i] = warnResult{msgs: msgs, secret: changedSecrets(cfg, r), mergedPR: mergedPR}
		}(i, r)
	}
	wg.Wait()
	stopSlow()

	// A repo with a changed always.secrets copy is kept (ADR 0019 D11, change 5):
	// it is neither removed nor warned about, because nothing will be deleted.
	kept := make(map[string][]string)
	mergedPRs := make(map[string]string)
	var warnings []string
	for i, wr := range warnResults {
		if len(wr.secret) > 0 {
			kept[sp.Repos[i].Name] = wr.secret
			continue
		}
		if wr.mergedPR != "" {
			mergedPRs[sp.Repos[i].Name] = wr.mergedPR
		}
		warnings = append(warnings, wr.msgs...)
	}

	// Leftover consent happens before any removal (ADR 0047 D3).
	leftoverConsent := args.DeleteLeftovers
	if len(leftovers) > 0 {
		switch {
		case dry:
			if args.DeleteLeftovers {
				_, _ = fmt.Fprintf(human, "  %s would delete the leftover entries and remove %s\n", ui.SymPlan, sp.Path)
			} else {
				_, _ = fmt.Fprintf(human, "  %s would ask: %s\n", ui.SymPlan, leftoverPrompt(sp.Path, len(leftovers)))
			}
		case args.DeleteLeftovers:
			// explicit consent
		case args.NoTerminal:
			return leftoverRefusalError(sp.Path, leftovers)
		default:
			ok, err := confirm(br, human, leftoverPrompt(sp.Path, len(leftovers)))
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("aborted: nothing deleted")
			}
			leftoverConsent = true
		}
	}

	needsForce := len(warnings) > 0
	if needsForce {
		for _, w := range warnings {
			_, _ = fmt.Fprintf(human, "  %s %s\n", ui.SymWarn, w)
		}
		switch {
		case dry:
			_, _ = fmt.Fprintln(human, "would ask: Delete workspace anyway?")
		case args.Yes:
			// answered on the command line
		case args.NoTerminal:
			return errors.New("not deleting: stdin is not a terminal, so the confirmation prompt cannot be answered; pass --yes to delete anyway")
		default:
			ok, err := confirm(br, human, "Delete workspace anyway?")
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("aborted: nothing deleted")
			}
		}
	}

	// Close-out confirmation: keep and record (the default), or cancel to land
	// or push first (ADR 0046 D5).
	if !args.SkipCloseOut && len(candidates) > 0 {
		switch {
		case dry:
			_, _ = fmt.Fprintf(human, "  %s would ask: %s\n", ui.SymPlan, closeOutPrompt(len(candidates)))
		case args.Yes:
			// accepts the plan
		case args.NoTerminal && !args.NoRecord:
			return errors.New("not deleting: close-out branches need confirmation; pass --yes to keep and record them, or --no-record to skip the ledger")
		default:
			ok, err := confirmDefaultYes(br, human, closeOutPrompt(len(candidates)))
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("aborted: nothing deleted; land or push the branches first")
			}
		}
	}

	// SymFail means the worktree could not be removed — state must be preserved
	// because the worktree still exists. SymWarn means the worktree was removed
	// but branch deletion failed — state cleanup still proceeds since the
	// worktree is gone and the user can delete the branch manually.
	hadError := false
	tblTarget := human
	if jsonMode {
		tblTarget = io.Discard
	}
	tbl := ui.NewTableWriter(tblTarget)
	doc := deleteOutputJSON{
		SchemaVersion: jsonSchemaVersion,
		Workspace:     sp.Name,
		Path:          sp.Path,
		DryRun:        dry,
		Repos:         []deleteRepoJSON{},
		KeptBranches:  []keptBranchJSON{},
		Attention:     []string{},
	}
	doc.Attention = append(doc.Attention, warnings...)
	for _, l := range leftovers {
		doc.Leftovers = append(doc.Leftovers, leftoverJSON{Name: l.Name, Kind: l.Kind, Size: l.Size, Empty: l.Empty})
	}
	var keptEntries []state.RepoEntry
	for _, r := range sp.Repos {
		if files, isKept := kept[r.Name]; isKept {
			keptEntries = append(keptEntries, r)
			for _, rel := range files {
				msg := fmt.Sprintf("%s kept: %s differs from the main clone", ui.SymFail, rel)
				tbl.Row(r.Name, ui.Fail.Render(msg))
				doc.Repos = append(doc.Repos, deleteRepoJSON{Name: r.Name, Outcome: "kept", Message: msg})
			}
			continue
		}
		sym, msg := deleteOne(runner, r, sp.Branch, args.DeleteBranch, args.ForceBranch, needsForce, mergedPRs[r.Name], f)
		tbl.Row(r.Name, sym+" "+msg)
		doc.Repos = append(doc.Repos, deleteRepoJSON{Name: r.Name, Outcome: deleteSymOutcome(sym), Message: msg})
		if sym == ui.SymFail {
			hadError = true
			doc.Attention = append(doc.Attention, fmt.Sprintf("%s: %s", r.Name, msg))
		} else {
			// The worktree is gone; prune the now-empty intermediate
			// directories (e.g. the org/group level of a nested repo name) so
			// the space root can be removed below.
			removeEmptyParents(r.WorktreePath, sp.Path, f)
		}
	}
	tbl.Flush()
	if hadError {
		err := fmt.Errorf("some worktrees could not be removed; space %q not deleted from state", args.Name)
		if jsonMode {
			_ = writeJSON(out, doc)
		}
		return err
	}
	if len(keptEntries) > 0 {
		err := keepSpace(sp, keptEntries, args.Name, human, f)
		doc.Attention = append(doc.Attention, err.Error())
		if jsonMode {
			_ = writeJSON(out, doc)
		}
		return err
	}
	if dry {
		_, _ = fmt.Fprintf(human, "Would delete workspace root: %s\n", sp.Path)
	} else {
		_, _ = fmt.Fprintf(human, "Deleting workspace root: %s\n", sp.Path)
	}

	// Warn if the user's working directory is inside the space root; the shell
	// will be left in a broken state after the directory is removed.
	if cwd, err := os.Getwd(); err == nil {
		if cwd == sp.Path || strings.HasPrefix(cwd, sp.Path+string(filepath.Separator)) {
			_, _ = fmt.Fprintf(human, "  %s your working directory is inside the space; cd elsewhere after deletion\n", ui.SymWarn)
		}
	}

	// Remove the go.work files that wtg owns in the space root. Failure here is
	// reported but does not abort the delete — the state and worktrees are already
	// gone.
	for _, name := range []string{"go.work", "go.work.sum"} {
		p := filepath.Join(sp.Path, name)
		if err := f.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(human, "  %s could not remove %s: %v\n", ui.SymWarn, name, err)
		}
	}

	// Remove any always.files copies that were seeded into the space root.
	for _, fPath := range cfg.Always.Files {
		dst := filepath.Join(sp.Path, filepath.Base(fPath))
		if err := f.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(human, "  %s could not remove %s: %v\n", ui.SymWarn, filepath.Base(fPath), err)
		}
	}

	// Remove the consented leftover entries before the state so a failure here
	// keeps the workspace registered and resumable (ADR 0047 D4).
	if leftoverConsent && len(leftovers) > 0 {
		if err := removeLeftoverEntries(leftovers, f); err != nil {
			doc.Attention = append(doc.Attention, err.Error())
			if jsonMode {
				_ = writeJSON(out, doc)
			}
			return err
		}
	}

	// Remove the workspace's own state file (and .wtg if empty) before the
	// root, so the root can be removed cleanly (ADR 0045 D1).
	if err := state.Delete(args.Name, f); err != nil {
		if jsonMode {
			_ = writeJSON(out, doc)
		}
		return err
	}

	// Remove the space root directory (ADR 0047 D7: never report success while
	// the root remains). When the removal fails, restore the state so a rerun
	// can finish the deletion instead of finding "space not found".
	if err := f.Remove(sp.Path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		var rootErr error
		if restoreErr := state.Save(sp, f); restoreErr != nil {
			rootErr = fmt.Errorf("could not remove workspace root %s: %v; restoring the workspace state also failed: %v; remove remaining entries manually", sp.Path, err, restoreErr)
		} else {
			rootErr = fmt.Errorf("could not remove workspace root %s: %v; remove remaining entries manually or pass --delete-leftovers", sp.Path, err)
		}
		doc.Attention = append(doc.Attention, rootErr.Error())
		if jsonMode {
			_ = writeJSON(out, doc)
		}
		return rootErr
	}

	// Record branches that remain and are still close-out candidates
	// (ADR 0046 D3/D5/D7).
	if !args.SkipCloseOut && len(candidates) > 0 {
		var remaining []closeOutCandidate
		for _, c := range candidates {
			if c.WillDelete {
				continue
			}
			remaining = append(remaining, c)
		}
		ledgerRes := recordKeptCandidates(remaining, args.NoRecord, dry, f, human)
		doc.Ledger = &ledgerRes
		for _, c := range remaining {
			doc.KeptBranches = append(doc.KeptBranches, candidateJSON(c))
		}
	}

	runSpaceScript(cfg, "delete", sp, repoNames(sp), human, f)
	if jsonMode {
		return writeJSON(out, doc)
	}
	return nil
}

func deleteSymOutcome(sym string) string {
	switch sym {
	case ui.SymOK:
		return "removed"
	case ui.SymPlan:
		return "planned"
	case ui.SymWarn:
		return "attention"
	case ui.SymFail:
		return "failed"
	default:
		return "removed"
	}
}

type deleteRepoJSON struct {
	Name    string `json:"name"`
	Outcome string `json:"outcome"`
	Message string `json:"message"`
}

type leftoverJSON struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Size  int64  `json:"size"`
	Empty bool   `json:"empty"`
}

type deleteOutputJSON struct {
	SchemaVersion int              `json:"schema_version"`
	Workspace     string           `json:"workspace"`
	Path          string           `json:"path"`
	DryRun        bool             `json:"dry_run"`
	Repos         []deleteRepoJSON `json:"repos"`
	KeptBranches  []keptBranchJSON `json:"kept_branches"`
	Ledger        *ledgerResult    `json:"ledger,omitempty"`
	Leftovers     []leftoverJSON   `json:"leftovers,omitempty"`
	Attention     []string         `json:"attention"`
}

// branchWarnings reports commits that exist on no remote for the workspace
// branch and for whatever else is checked out in the worktree (ADR 0019 D11,
// change 2). Unlike "ahead of upstream", this is zero once a commit is on any
// remote, and non-zero for a branch that was never pushed.
//
// When checkPR is set and the workspace branch has such commits, a merged pull
// request excuses them: GitHub's squash and rebase merges leave no ancestry to
// find, and "#<n>" is returned for deleteOne to report (ADR 0019 D12).
//
// A read-only member has no branch of ours: refs/heads/<space branch> does not
// exist there, and its detached HEAD is a commit that lives elsewhere. The check
// is therefore skipped, not merely allowed to report zero (ADR 0024 D7).
func branchWarnings(ctx context.Context, runner git.Runner, gh remote.Runner, r state.RepoEntry, spaceBranch, checkedOut string, checkPR bool) (msgs []string, mergedPR string) {
	if r.ReadOnly {
		return nil, ""
	}
	if n, err := runner.CommitsOnNoRemote(r.WorktreePath, "refs/heads/"+spaceBranch); err == nil && n > 0 {
		if checkPR {
			mergedPR = mergedPRForBranch(ctx, runner, gh, r, spaceBranch)
		}
		if mergedPR == "" {
			msgs = append(msgs, fmt.Sprintf("%s: has %d unpushed commit(s)", r.Name, n))
		}
	}
	if checkedOut != "" && checkedOut != spaceBranch {
		if n, err := runner.CommitsOnNoRemote(r.WorktreePath, "refs/heads/"+checkedOut); err == nil && n > 0 {
			msgs = append(msgs, fmt.Sprintf("%s: has %d unpushed commit(s) on %s", r.Name, n, checkedOut))
		}
	}
	return msgs, mergedPR
}

// mergedPRForBranch returns "#<n>" when branch's pull request was merged and
// that merge contains the branch's current tip, or "" otherwise: no PR, a
// non-GitHub remote, gh unavailable, a failed lookup, or a tip the merge does
// not include (commits made after the merge). Every one of those keeps the
// branch: the lookup must never make delete less safe.
func mergedPRForBranch(ctx context.Context, runner git.Runner, gh remote.Runner, r state.RepoEntry, branch string) string {
	if gh == nil {
		return ""
	}
	remoteURL, err := runner.RemoteURL(r.RepoPath, "origin")
	if err != nil {
		return ""
	}
	ownerRepo, host, ok := remote.ParseGitHubRemote(remoteURL)
	if !ok {
		return ""
	}
	pr, found, err := gh.FindPRState(ctx, host, ownerRepo, branch)
	if err != nil || !found || pr.State != "MERGED" || pr.HeadRefOid == "" {
		return ""
	}
	// The PR's head commit must be the branch tip. A commit made after the
	// merge is not in it, and deleting the branch would lose that commit.
	tip, err := runner.ResolveRef(r.RepoPath, "refs/heads/"+branch)
	if err != nil || tip != pr.HeadRefOid {
		return ""
	}
	return fmt.Sprintf("#%d", pr.Number)
}

// changedSecrets returns the always.secrets paths in r's worktree whose
// contents differ from the same path in the main clone, or whose source no
// longer exists (the worktree then holds the only copy). A copy missing from
// the worktree is not a change. Symlinked repos have no copies of their own.
func changedSecrets(cfg *config.Config, r state.RepoEntry) []string {
	if cfg == nil || r.Symlink {
		return nil
	}
	var changed []string
	for _, rel := range cfg.Always.Secrets {
		if validateSecretPath(rel) != nil {
			continue
		}
		cleaned := filepath.Clean(rel)
		copyData, err := os.ReadFile(filepath.Join(r.WorktreePath, cleaned)) // #nosec G304 -- path validated by validateSecretPath
		if err != nil {
			continue // nothing would be lost
		}
		srcData, err := os.ReadFile(filepath.Join(r.RepoPath, cleaned)) // #nosec G304 -- path validated by validateSecretPath
		if err != nil || !bytes.Equal(copyData, srcData) {
			changed = append(changed, cleaned)
		}
	}
	return changed
}

// keepSpace records that only the kept repos remain in the space, repairs
// go.work for them, and returns the error that makes a "wtg delete && ..."
// chain stop. Running delete again resumes with exactly these repos.
func keepSpace(sp *state.Space, keep []state.RepoEntry, name string, out io.Writer, f trace.FS) error {
	remaining := targetsFromState(&state.Space{Repos: keep})
	goWorkspace := false
	if sp.GoWorkspace {
		goWorkPath := filepath.Join(sp.Path, "go.work")
		hasGoMod, anyGoMod := detectGoMods(remaining)
		if anyGoMod {
			goWorkspace = true
			if err := writeGoWork(goWorkPath, sp.Path, remaining, hasGoMod, detectGoVersion(remaining, hasGoMod), f); err != nil {
				_, _ = fmt.Fprintf(out, "  %s could not update go.work: %v\n", ui.SymWarn, err)
			}
		} else if err := f.Remove(goWorkPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(out, "  %s could not remove go.work: %v\n", ui.SymWarn, err)
		}
		if err := f.Remove(filepath.Join(sp.Path, "go.work.sum")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(out, "  %s could not remove go.work.sum: %v\n", ui.SymWarn, err)
		}
	}
	updated := *sp
	updated.Repos = keep
	updated.GoWorkspace = goWorkspace
	if err := state.Save(&updated, f); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	names := make([]string, len(keep))
	for i, r := range keep {
		names[i] = r.Name
	}
	return fmt.Errorf("space %q kept for: %s; copy the changed always.secrets files back (or discard them) and run delete again", name, strings.Join(names, ", "))
}
