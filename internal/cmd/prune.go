package cmd

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"
	"golang.org/x/term"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// PruneCommand returns the `wtg prune` command (ADR 0034).
func PruneCommand(runner git.Runner, gh remote.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:      "prune",
		Usage:     "remove workspaces whose work is already integrated into their base",
		ArgsUsage: "[<workspace>...] --all",
		Description: `Finds workspaces whose branch members are integrated into their effective base
branch (locally, or with --check-pr via a merged pull request), whose worktrees
have no uncommitted changes, and whose branches have no commits that exist only
locally. Integrated workspaces younger than --min-age are skipped.

Name one or more workspaces, or pass --all to consider every known workspace.
A candidate is removed like "wtg delete": worktrees and the workspace state
are removed; branches are kept unless --delete-branch is given
(--no-delete-branch is the default). --offline forbids all network checks;
--yes answers the same confirmation prompts delete would ask. Removing the
minimum-age guard (--min-age below 24h or --any-age) needs --any-age; --yes
never implies it.

Before removing anything, prune reports each candidate workspace's local
branches that are neither integrated into their effective base nor on a
remote, records the branches it keeps in the kept-branch ledger (suppressed
by --no-record), and lists leftover entries in each workspace root. On a
terminal it asks once for the whole batch; without one, a workspace with
leftovers needs --delete-leftovers and a workspace with kept branches needs
--yes, otherwise it is kept with a warning and a non-zero exit.`,
		ShellComplete: completeSpaces,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:  "all",
				Usage: "consider every known workspace (required when no workspace is named)",
			},
			&cli.DurationFlag{
				Name:  "min-age",
				Value: defaultPruneMinAge,
				Usage: "skip workspaces created more recently than this (at least 24h unless --any-age)",
			},
			&cli.BoolFlag{
				Name:  "any-age",
				Usage: "prune workspaces of any age (disables the minimum-age guard; never implied by --yes)",
			},
			&cli.BoolFlag{
				Name:  "delete-branch",
				Usage: "also delete each workspace branch (like delete -d)",
			},
			&cli.BoolFlag{
				Name:  "no-delete-branch",
				Usage: "keep workspace branches (the default)",
			},
			&cli.BoolFlag{
				Name:  "check-pr",
				Usage: "ask gh for a merged pull request when local integration checks are inconclusive",
			},
			&cli.BoolFlag{
				Name:  "offline",
				Usage: "do not query the remote (no gh calls)",
			},
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "answer confirmation prompts with yes (required when stdin is not a terminal)",
			},
			&cli.BoolFlag{
				Name:  "delete-leftovers",
				Usage: "delete leftover entries in pruned workspace roots without asking (never implied by --yes)",
			},
			&cli.BoolFlag{
				Name:  "no-record",
				Usage: "do not record kept branches in the user-local ledger",
			},
			outputFormatFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			if cmd.Bool("delete-branch") && cmd.Bool("no-delete-branch") {
				return fmt.Errorf("--delete-branch and --no-delete-branch cannot be combined")
			}
			minAge := cmd.Duration("min-age")
			if cmd.Bool("any-age") && !cmd.IsSet("min-age") {
				minAge = 0
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			state.SetSpacesRoot(cfg.Spaces.RootDir)
			return RunSpacePrune(ctx, cfg, runner, gh, SpacePruneArgs{
				Names:           cmd.Args().Slice(),
				All:             cmd.Bool("all"),
				MinAge:          minAge,
				AnyAge:          cmd.Bool("any-age"),
				DeleteBranch:    cmd.Bool("delete-branch"),
				CheckPR:         cmd.Bool("check-pr"),
				Offline:         cmd.Bool("offline"),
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

// defaultPruneMinAge is the minimum age of a workspace unless --any-age says
// otherwise (ADR 0034 D3).
const defaultPruneMinAge = 24 * time.Hour

// SpacePruneArgs holds parsed arguments for RunSpacePrune.
type SpacePruneArgs struct {
	Names           []string
	All             bool
	MinAge          time.Duration
	AnyAge          bool
	DeleteBranch    bool
	CheckPR         bool
	Offline         bool
	Yes             bool
	NoTerminal      bool
	DeleteLeftovers bool
	NoRecord        bool
	Format          string
	Progress        io.Writer
}

type pruneOutcome struct {
	name       string
	space      *state.Space
	candidate  bool
	reason     string   // kept or integration reason
	warning    bool     // kept because of a warning (non-zero exit)
	integrated []string // per-repo integration detail for candidate rows
	row        opResult
	kept       []closeOutCandidate
	leftovers  []leftoverEntry
	pruned     bool
	ledger     *ledgerResult
}

type pruneTarget struct {
	name    string
	space   *state.Space
	missing state.MissingReason
}

// RunSpacePrune finds integrated workspaces and optionally removes them.
func RunSpacePrune(ctx context.Context, cfg *config.Config, runner git.Runner, gh remote.Runner, args SpacePruneArgs, in io.Reader, out io.Writer, fsys ...trace.FS) error {
	if err := validateFormat(args.Format); err != nil {
		return err
	}
	if len(args.Names) == 0 && !args.All {
		return fmt.Errorf("name one or more workspaces, or pass --all to consider every workspace")
	}
	if len(args.Names) > 0 && args.All {
		return fmt.Errorf("--all cannot be combined with workspace names")
	}
	if args.MinAge < 0 {
		return fmt.Errorf("--min-age must not be negative")
	}
	if args.MinAge < defaultPruneMinAge && !args.AnyAge {
		if args.MinAge == 0 {
			return fmt.Errorf("--min-age 0 disables the age guard; pass --any-age to prune workspaces of any age")
		}
		return fmt.Errorf("--min-age %s is below the %s default; pass --any-age to prune workspaces younger than that", args.MinAge, defaultPruneMinAge)
	}
	targets, err := pruneTargets(args.Names)
	if err != nil {
		return err
	}
	f := cmdFS(fsys...)
	dry := isDry(runner, f)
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

	outcomes := make([]pruneOutcome, len(targets))
	var g errgroup.Group
	for i, t := range targets {
		outcomes[i].name = t.name
		outcomes[i].space = t.space
		if t.space == nil {
			outcomes[i].reason = string(t.missing)
			continue
		}
		g.Go(func() error {
			res := evaluatePrune(ctx, cfg, runner, gh, t.space, args)
			res.name = t.name
			res.space = t.space
			outcomes[i] = res
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to outcomes[i]

	for i := range outcomes {
		o := &outcomes[i]
		if o.candidate && o.space != nil {
			o.leftovers = findLeftovers(cfg, o.space)
		}
	}

	// ADR 0046 D2 / ADR 0047 D2: report candidates and leftovers before
	// anything is removed.
	for i := range outcomes {
		o := &outcomes[i]
		if !o.candidate || o.space == nil {
			continue
		}
		printCloseOut(human, o.kept)
		printLeftovers(human, o.space.Path, o.leftovers)
	}

	if dry {
		for i := range outcomes {
			o := &outcomes[i]
			if !o.candidate || o.space == nil {
				continue
			}
			if len(o.leftovers) > 0 {
				if args.DeleteLeftovers {
					_, _ = fmt.Fprintf(human, "  %s would delete the leftover entries in %s\n", ui.SymPlan, o.space.Path)
				} else {
					_, _ = fmt.Fprintf(human, "  %s would ask: %s\n", ui.SymPlan, leftoverPrompt(o.space.Path, len(o.leftovers)))
				}
			}
			if len(o.kept) > 0 {
				_, _ = fmt.Fprintf(human, "  %s would ask: %s\n", ui.SymPlan, closeOutPrompt(len(o.kept)))
				res := recordKeptCandidates(o.kept, args.NoRecord, true, f, human)
				o.ledger = &res
			}
		}
	} else {
		if args.NoTerminal {
			for i := range outcomes {
				o := &outcomes[i]
				if !o.candidate || o.space == nil {
					continue
				}
				if len(o.leftovers) > 0 && !args.DeleteLeftovers {
					o.candidate = false
					o.warning = true
					o.reason = fmt.Sprintf("leftover entries in workspace root (%s); pass --delete-leftovers to delete them", leftoverNames(o.leftovers))
					continue
				}
				if len(o.kept) > 0 && !args.Yes && !args.NoRecord {
					o.candidate = false
					o.warning = true
					o.reason = fmt.Sprintf("%d kept branch(es) need confirmation; pass --yes to keep and record them", len(o.kept))
				}
			}
		} else {
			totalLeftovers, workspacesWithLeftovers := 0, 0
			totalKept := 0
			for i := range outcomes {
				o := &outcomes[i]
				if !o.candidate || o.space == nil {
					continue
				}
				if len(o.leftovers) > 0 && !args.DeleteLeftovers {
					totalLeftovers += len(o.leftovers)
					workspacesWithLeftovers++
				}
				if len(o.kept) > 0 && !args.Yes {
					totalKept += len(o.kept)
				}
			}
			if totalLeftovers > 0 {
				ok, err := confirm(br, human, pruneLeftoverPrompt(totalLeftovers, workspacesWithLeftovers))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("aborted: nothing pruned")
				}
				args.DeleteLeftovers = true
			}
			if totalKept > 0 {
				ok, err := confirmDefaultYes(br, human, closeOutPrompt(totalKept))
				if err != nil {
					return err
				}
				if !ok {
					return errors.New("aborted: nothing pruned; land or push the branches first")
				}
			}
		}
	}

	spaces := make([]*state.Space, 0, len(targets))
	for _, t := range targets {
		if t.space != nil {
			spaces = append(spaces, t.space)
		}
	}
	current := spaceContainingCWD(spaces)
	currentPruned := false
	if !dry {
		currentPruned = runPruneDeletions(ctx, cfg, runner, gh, args, in, outcomes, current, fsys...)
		for i := range outcomes {
			o := &outcomes[i]
			if !o.pruned || len(o.kept) == 0 {
				continue
			}
			res := recordKeptCandidates(o.kept, args.NoRecord, false, f, human)
			o.ledger = &res
		}
	}

	tblTarget := human
	if jsonMode {
		tblTarget = io.Discard
	}
	tbl := ui.NewTableWriter(tblTarget)
	var attention []string
	doc := pruneOutputJSON{
		SchemaVersion: jsonSchemaVersion,
		DryRun:        dry,
		Workspaces:    []pruneWorkspaceJSON{},
		KeptBranches:  []keptBranchJSON{},
		Attention:     []string{},
	}
	for i := range outcomes {
		o := &outcomes[i]
		if o.row.msg == "" {
			o.row = pruneRow(*o, args, dry)
		}
		tbl.Row(o.name, o.row.render())
		if o.warning {
			attention = append(attention, o.name)
			doc.Attention = append(doc.Attention, fmt.Sprintf("%s: %s", o.name, o.reason))
		}
		outcome := "skipped"
		switch {
		case o.warning:
			outcome = "attention"
		case o.candidate && dry:
			outcome = "planned"
		case o.planned():
			outcome = "pruned"
		}
		row := pruneWorkspaceJSON{Name: o.name, Outcome: outcome, Message: o.row.msg, Reason: o.reason}
		if len(o.integrated) > 0 {
			row.Integrated = o.integrated
		}
		doc.Workspaces = append(doc.Workspaces, row)
		if o.ledger != nil {
			doc.Ledger = mergeLedgerResult(doc.Ledger, *o.ledger)
		}
		if o.pruned || dry || o.warning {
			for _, c := range o.kept {
				doc.KeptBranches = append(doc.KeptBranches, candidateJSON(c))
			}
		}
	}
	tbl.Flush()

	if currentPruned {
		_, _ = fmt.Fprintf(human, "%s your working directory is inside workspace %q; cd elsewhere after deletion\n",
			ui.SymWarn, current.Name)
	}
	if jsonMode {
		if err := writeJSON(out, doc); err != nil {
			return err
		}
	}
	if len(attention) > 0 {
		return fmt.Errorf("prune kept %d workspace(s) needing attention: %s", len(attention), strings.Join(attention, ", "))
	}
	return nil
}

func pruneLeftoverPrompt(total, workspaces int) string {
	entry := "entries"
	if total == 1 {
		entry = "entry"
	}
	return fmt.Sprintf("Delete these %d leftover %s in %d workspace(s) and remove their roots?", total, entry, workspaces)
}

func pruneTargets(names []string) ([]pruneTarget, error) {
	if len(names) > 0 {
		targets := make([]pruneTarget, len(names))
		for i, name := range names {
			sp, err := state.Load(name)
			if err != nil {
				return nil, fmt.Errorf("load space %q: %w", name, err)
			}
			targets[i] = pruneTarget{name: name, space: sp}
		}
		return targets, nil
	}
	entries, err := state.ListEntries()
	if err != nil {
		return nil, fmt.Errorf("list spaces: %w", err)
	}
	targets := make([]pruneTarget, len(entries))
	for i, e := range entries {
		targets[i] = pruneTarget{name: e.Name, space: e.Space, missing: e.Missing}
	}
	return targets, nil
}

func pruneRow(o pruneOutcome, args SpacePruneArgs, dry bool) opResult {
	if o.warning {
		return opResult{sym: ui.SymWarn, msg: fmt.Sprintf("kept — %s", o.reason)}
	}
	if o.candidate {
		core := strings.Join(o.integrated, "; ")
		if dry {
			note := "would remove worktrees and state (branches kept)"
			if args.DeleteBranch {
				note = "would remove worktrees, state, and branches"
			}
			return opResult{sym: ui.SymPlan, msg: fmt.Sprintf("would prune — %s; %s", core, note)}
		}
		return opResult{sym: ui.SymOK, msg: fmt.Sprintf("pruned — %s", core)}
	}
	return opResult{sym: ui.SymSkipped, msg: fmt.Sprintf("kept — %s", o.reason)}
}

// evaluatePrune applies the age, integration, and safety checks for one
// workspace (ADR 0034 D1, D2, D3).
func evaluatePrune(ctx context.Context, cfg *config.Config, runner git.Runner, gh remote.Runner, sp *state.Space, args SpacePruneArgs) pruneOutcome {
	out := pruneOutcome{name: sp.Name, space: sp}

	if args.MinAge > 0 && !sp.CreatedAt.IsZero() && time.Since(sp.CreatedAt) < args.MinAge {
		out.reason = fmt.Sprintf("younger than %s", args.MinAge)
		return out
	}

	var members []state.RepoEntry
	for _, r := range sp.Repos {
		if r.Symlink || r.ReadOnly {
			continue
		}
		members = append(members, r)
	}
	if len(members) == 0 {
		out.reason = "no branch members"
		return out
	}

	var integrated []string
	var warnings []string
	var notIntegrated []string
	for _, r := range members {
		base := r.Base
		if base == "" {
			var err error
			base, err = runner.DefaultBranch(r.WorktreePath)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("%s: cannot determine base: %v", r.Name, err))
				continue
			}
		}
		baseRef := "origin/" + base
		if _, err := runner.ResolveRef(r.WorktreePath, baseRef); err != nil {
			if _, localErr := runner.ResolveRef(r.WorktreePath, base); localErr != nil {
				warnings = append(warnings, fmt.Sprintf("%s: base %q does not resolve: %v", r.Name, base, localErr))
				continue
			}
			baseRef = base
		}

		reason, ok, err := runner.CheckIntegrated(r.WorktreePath, baseRef, sp.Branch)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: integration check failed: %v", r.Name, err))
			continue
		}
		if !ok {
			if args.CheckPR && !args.Offline {
				if pr := mergedPRForBranch(ctx, runner, gh, r, sp.Branch); pr != "" {
					integrated = append(integrated, fmt.Sprintf("%s: PR %s merged (base %s)", r.Name, pr, baseRef))
					continue
				}
			}
			notIntegrated = append(notIntegrated, fmt.Sprintf("%s: %s (base %s)", r.Name, reason, baseRef))
			continue
		}
		integrated = append(integrated, fmt.Sprintf("%s: %s (base %s)", r.Name, reason, baseRef))
	}

	if len(warnings) > 0 {
		out.warning = true
		out.reason = strings.Join(warnings, "; ")
		return out
	}
	if len(notIntegrated) > 0 {
		out.reason = strings.Join(notIntegrated, "; ")
		return out
	}
	out.integrated = integrated

	// Safety gates shared with delete: clean worktrees, no unpushed commits,
	// unchanged always.secrets copies.
	for _, r := range members {
		st, err := runner.Status(r.WorktreePath)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: status: %v", r.Name, err))
			continue
		}
		if len(st.Files) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s: has uncommitted changes", r.Name))
		}
		if st.Branch != sp.Branch {
			on := st.Branch
			if on == "" {
				on = "detached HEAD"
			}
			warnings = append(warnings, fmt.Sprintf("%s: on %s, expected %s", r.Name, on, sp.Branch))
		}
		if changed := changedSecrets(cfg, r); len(changed) > 0 {
			warnings = append(warnings, fmt.Sprintf("%s: changed always.secrets: %s", r.Name, strings.Join(changed, ", ")))
		}
		msgs, _ := branchWarnings(ctx, runner, gh, r, sp.Branch, st.Branch, args.CheckPR && !args.Offline)
		warnings = append(warnings, msgs...)
	}
	if len(warnings) > 0 {
		out.warning = true
		out.reason = strings.Join(warnings, "; ")
		return out
	}

	out.candidate = true
	out.kept = discoverCloseOut(ctx, runner, gh, sp, closeOutOptions{
		checkPR: args.CheckPR && !args.Offline,
		offline: args.Offline,
	})
	return out
}

// runPruneDeletions deletes candidate workspaces in parallel; the current
// directory's workspace is deleted last (ADR 0034 D6). It reports whether that
// current workspace was pruned.
func runPruneDeletions(ctx context.Context, cfg *config.Config, runner git.Runner, gh remote.Runner, args SpacePruneArgs, in io.Reader, outcomes []pruneOutcome, current *state.Space, fsys ...trace.FS) bool {
	currentIdx := -1
	var parallel []int
	for i := range outcomes {
		if !outcomes[i].candidate || outcomes[i].space == nil {
			continue
		}
		if current != nil && outcomes[i].name == current.Name {
			currentIdx = i
			continue
		}
		parallel = append(parallel, i)
	}

	deleteOne := func(i int) bool {
		o := &outcomes[i]
		var buf bytes.Buffer
		err := RunSpaceDelete(ctx, cfg, runner, gh, SpaceDeleteArgs{
			Name:            o.name,
			DeleteBranch:    args.DeleteBranch,
			Yes:             args.Yes,
			NoTerminal:      args.NoTerminal,
			DeleteLeftovers: args.DeleteLeftovers,
			NoRecord:        true,
			SkipCloseOut:    true,
		}, in, &buf, fsys...)
		if err != nil {
			o.candidate = false
			o.warning = true
			o.reason = err.Error()
			o.row = opResult{sym: ui.SymWarn, msg: fmt.Sprintf("kept — %s", err.Error())}
			return false
		}
		o.pruned = true
		o.row = opResult{sym: ui.SymOK, msg: fmt.Sprintf("pruned — %s", strings.Join(o.integrated, "; "))}
		return true
	}

	var g errgroup.Group
	for _, i := range parallel {
		g.Go(func() error { deleteOne(i); return nil })
	}
	_ = g.Wait()

	prunedCurrent := false
	if currentIdx >= 0 {
		prunedCurrent = deleteOne(currentIdx)
	}
	return prunedCurrent
}

func (o pruneOutcome) planned() bool { return o.pruned }

type pruneWorkspaceJSON struct {
	Name       string   `json:"name"`
	Outcome    string   `json:"outcome"`
	Message    string   `json:"message"`
	Reason     string   `json:"reason,omitempty"`
	Integrated []string `json:"integrated,omitempty"`
}

type pruneOutputJSON struct {
	SchemaVersion int                  `json:"schema_version"`
	DryRun        bool                 `json:"dry_run"`
	Workspaces    []pruneWorkspaceJSON `json:"workspaces"`
	KeptBranches  []keptBranchJSON     `json:"kept_branches"`
	Ledger        *ledgerResult        `json:"ledger,omitempty"`
	Attention     []string             `json:"attention"`
}

func mergeLedgerResult(cur *ledgerResult, add ledgerResult) *ledgerResult {
	if cur == nil {
		r := add
		return &r
	}
	cur.Recorded += add.Recorded
	cur.Skipped = cur.Skipped || add.Skipped
	if cur.Path == "" {
		cur.Path = add.Path
	}
	if add.Error != "" {
		if cur.Error != "" {
			cur.Error += "; "
		}
		cur.Error += add.Error
	}
	return cur
}
