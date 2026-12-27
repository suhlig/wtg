package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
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

// LandCommand returns the `wtg land` command.
// See docs/adr/0019-workspace-land.md.
func LandCommand(runner git.Runner, gh remote.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:      "land",
		Usage:     "publish each repo's branch as a merge or pull request",
		ArgsUsage: "[<workspace>]",
		Description: `For every repo in the workspace that has commits beyond origin/<base>,
either fast-forwards the remote base branch (strategy "merge") or
pushes the branch and creates a pull request (strategy "pr"). The base is the
branch recorded at new/add time (--base origin/<branch>), else the repo's
default branch.

Strategy is read from git config wtg.landStrategy (per-clone or via an
includeIf rule in ~/.gitconfig) and may be "merge", "pr", or "auto". The
command-line flag overrides it. When no setting is found, "pr" is used.
"auto" uses "merge" for non-GitHub hosts and, for GitHub, asks gh which
user is authenticated: "merge" when the remote owner is that user, "pr"
otherwise or when the check is inconclusive.

After all PRs are created, each one is updated with a sibling block
listing the other PRs in the workspace (use --no-link to suppress).

--delete runs wtg delete on the workspace when nothing needs attention,
leaving every branch in place. git config wtg.landDelete true makes that the
default when every branch-carrying repo's clone resolves it true; --no-delete
keeps the workspace instead. --delete-remote-branch removes origin/<branch>
after a merge-landing, where the commits are on the base branch already.
--delete-leftovers applies to that delete and requires effective deletion
(--delete or wtg.landDelete); it consents to removing leftover entries in
the workspace root.

The workspace argument is optional when run from inside a workspace.`,
		ShellComplete: completeSpaces,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "strategy",
				Usage: `override land strategy for all repos ("merge" or "pr")`,
			},
			&cli.BoolFlag{
				Name:  "draft",
				Usage: "create pull requests as drafts (pr strategy only)",
			},
			&cli.BoolFlag{
				Name:  "no-link",
				Usage: "skip linking sibling pull requests",
			},
			&cli.BoolFlag{
				Name:  "delete",
				Usage: "delete the workspace once every repo landed (branches are kept)",
			},
			&cli.BoolFlag{
				Name:  "no-delete",
				Usage: "keep the workspace even when wtg.landDelete is set",
			},
			&cli.BoolFlag{
				Name:  "delete-remote-branch",
				Usage: "after a merge-landing, delete origin/<branch> (merge strategy only)",
			},
			&cli.BoolFlag{
				Name:  "delete-leftovers",
				Usage: "with --delete, delete leftover entries in the workspace root without asking (never implied by --yes)",
			},
			outputFormatFlag(),
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			deleteFlag := cmd.Bool("delete")
			noDeleteFlag := cmd.Bool("no-delete")
			if deleteFlag && noDeleteFlag {
				return fmt.Errorf("--delete and --no-delete cannot be combined")
			}
			spaceName, err := resolveSpaceArg(cmd.Args().First(), cmd.Args().Len() == 0)
			if err != nil {
				return err
			}
			sp, err := state.Load(spaceName)
			if err != nil {
				return fmt.Errorf("load space %q: %w", spaceName, err)
			}
			effectiveDelete, deleteNote, err := resolveLandDelete(runner, sp, deleteFlag, noDeleteFlag)
			if err != nil {
				return err
			}
			if cmd.Bool("delete-leftovers") && !effectiveDelete {
				return fmt.Errorf("--delete-leftovers requires workspace deletion (--delete or wtg.landDelete)")
			}
			err = RunSpaceLand(ctx, runner, gh, SpaceLandArgs{
				Name:               spaceName,
				Strategy:           cmd.String("strategy"),
				Draft:              cmd.Bool("draft"),
				NoLink:             cmd.Bool("no-link"),
				DeleteRemoteBranch: cmd.Bool("delete-remote-branch"),
				Delete:             effectiveDelete,
				Format:             cmd.String("format"),
			}, os.Stdout)
			if err != nil || !effectiveDelete {
				if err == nil && deleteNote != "" {
					var noteOut io.Writer = os.Stdout
					if formatIsJSON(cmd.String("format")) {
						noteOut = os.Stderr // keep stdout pure JSON
					}
					_, _ = fmt.Fprintln(noteOut, deleteNote)
				}
				return err
			}
			cfg, err := config.Load(cmd.Root().String("config"))
			if err != nil {
				return err
			}
			return RunSpaceDelete(ctx, cfg, runner, gh, SpaceDeleteArgs{
				Name:            spaceName,
				NoTerminal:      !term.IsTerminal(int(os.Stdin.Fd())),
				DeleteLeftovers: cmd.Bool("delete-leftovers"),
			}, os.Stdin, os.Stdout, fsys...)
		},
	}
}

// SpaceLandArgs holds parsed arguments for RunSpaceLand.
type SpaceLandArgs struct {
	Name               string
	Strategy           string // "merge", "pr", or "" (read from git config)
	Draft              bool
	NoLink             bool
	DeleteRemoteBranch bool   // --delete-remote-branch: remove origin/<branch> after a merge
	Delete             bool   // the workspace will be removed after a clean run
	Format             string // table or json
}

type landRepoJSON struct {
	Name     string `json:"name"`
	Outcome  string `json:"outcome"`
	Message  string `json:"message"`
	PRNumber int    `json:"pr_number,omitempty"`
	PRURL    string `json:"pr_url,omitempty"`
}

type landOutputJSON struct {
	SchemaVersion int            `json:"schema_version"`
	Workspace     string         `json:"workspace"`
	Branch        string         `json:"branch"`
	DryRun        bool           `json:"dry_run"`
	Repos         []landRepoJSON `json:"repos"`
	Attention     []string       `json:"attention"`
}

// landResult is the outcome of landing one repo.
type landResult struct {
	opResult
	pr remote.PR // filled for "pr" strategy when a PR was found/created
}

// RunSpaceLand publishes each repo's branch. See docs/adr/0019-workspace-land.md.
func RunSpaceLand(ctx context.Context, runner git.Runner, gh remote.Runner, args SpaceLandArgs, out io.Writer) error {
	if err := validateFormat(args.Format); err != nil {
		return err
	}
	if args.Strategy != "" && args.Strategy != "merge" && args.Strategy != "pr" {
		return fmt.Errorf("unknown --strategy %q: must be \"merge\" or \"pr\"", args.Strategy)
	}

	sp, err := state.Load(args.Name)
	if err != nil {
		return fmt.Errorf("load space %q: %w", args.Name, err)
	}

	strategies, notes, err := resolveLandStrategies(ctx, runner, gh, sp, args.Strategy)
	if err != nil {
		return err
	}

	// Pre-flight: when any repo needs the "pr" strategy, ensure gh is available
	// and authenticated on the relevant hosts.
	if err := landPreflightGH(ctx, runner, gh, sp, strategies); err != nil {
		return err
	}

	results := make([]landResult, len(sp.Repos))

	labels := make(map[string]string, len(sp.Repos))
	for _, r := range sp.Repos {
		labels[r.WorktreePath] = r.Name
	}
	defer noticeSlow(runners{runner, gh}, labelByPath(labels))() // also covers sibling linking below

	var wg sync.WaitGroup
	for i, r := range sp.Repos {
		wg.Add(1)
		go func(i int, r state.RepoEntry) {
			defer wg.Done()
			results[i] = landOne(ctx, runner, gh, sp, r, strategies[i], args)
		}(i, r)
	}
	wg.Wait()

	var attentionNames []string
	var attentionReasons []string
	for i, res := range results {
		if res.name == "" {
			continue
		}
		// A read-only member is skipped on purpose, not because it needs
		// attention, so it does not fail the command (ADR 0024 D7).
		if sp.Repos[i].ReadOnly {
			continue
		}
		if res.sym == ui.SymFail || res.sym == ui.SymWarn {
			attentionNames = append(attentionNames, res.name)
			attentionReasons = append(attentionReasons, fmt.Sprintf("%s: %s", res.name, res.msg))
		}
	}

	link := func(w io.Writer) {
		if args.NoLink {
			return
		}
		if err := linkSiblings(ctx, gh, sp.Branch, results, w); err != nil {
			attentionNames = append(attentionNames, "sibling linking")
			attentionReasons = append(attentionReasons, "sibling linking: "+err.Error())
		}
	}

	if formatIsJSON(args.Format) {
		// Sibling linking is an effect, not result data: keep stdout pure JSON.
		link(io.Discard)
		repos := make([]landRepoJSON, 0, len(results))
		for i, res := range results {
			if res.name == "" {
				continue
			}
			outcome := "failed"
			switch res.sym {
			case ui.SymOK:
				outcome = "ok"
			case ui.SymPlan:
				outcome = "planned"
			case ui.SymSkipped:
				outcome = "skipped"
			case ui.SymWarn:
				outcome = "attention"
				if sp.Repos[i].ReadOnly || sp.Repos[i].Symlink {
					outcome = "skipped"
				}
			}
			repo := landRepoJSON{Name: res.name, Outcome: outcome, Message: res.msg}
			if res.pr.Number != 0 {
				repo.PRNumber = res.pr.Number
				repo.PRURL = res.pr.URL
			}
			repos = append(repos, repo)
		}
		doc := landOutputJSON{
			SchemaVersion: jsonSchemaVersion,
			Workspace:     sp.Name,
			Branch:        sp.Branch,
			DryRun:        trace.IsDry(runner),
			Repos:         repos,
			Attention:     append([]string{}, attentionReasons...),
		}
		if err := writeJSON(out, doc); err != nil {
			return err
		}
	} else {
		tbl := ui.NewTableWriter(out)
		for _, res := range results {
			if res.name == "" {
				continue
			}
			tbl.Row(res.name, res.render())
		}
		tbl.Flush()
		link(out)
		for _, n := range notes {
			_, _ = fmt.Fprintf(out, "%s %s\n", ui.SymWarn, n)
		}
		if len(attentionNames) == 0 {
			printLandNextSteps(out, results, sp, args.Delete)
		}
	}

	if len(attentionNames) > 0 {
		return fmt.Errorf("land needs attention in: %s", strings.Join(attentionNames, ", "))
	}
	return nil
}

// resolveLandDelete reports whether land should remove the workspace after a
// clean run. Precedence: --delete, --no-delete, then git config wtg.landDelete.
// The config default needs every branch-carrying repo (symlink and read-only
// members excluded) to resolve it true; a mixed workspace keeps the workspace
// and returns a note naming the repos that did not opt in.
func resolveLandDelete(runner git.Runner, sp *state.Space, deleteFlag, noDeleteFlag bool) (bool, string, error) {
	if deleteFlag {
		return true, "", nil
	}
	if noDeleteFlag {
		return false, "", nil
	}
	voters := 0
	anyTrue := false
	var notOpted []string
	for _, r := range sp.Repos {
		if r.Symlink || r.ReadOnly {
			continue
		}
		voters++
		val, found, err := runner.ConfigGetBool(r.RepoPath, "wtg.landDelete")
		if err != nil {
			return false, "", fmt.Errorf("read wtg.landDelete for %s: %w", r.Name, err)
		}
		if found && val {
			anyTrue = true
		} else {
			notOpted = append(notOpted, r.Name)
		}
	}
	if voters == 0 || !anyTrue {
		return false, "", nil
	}
	if len(notOpted) == 0 {
		return true, "", nil
	}
	return false, fmt.Sprintf("wtg.landDelete is not enabled for %s; workspace kept (pass --delete to remove it)", strings.Join(notOpted, ", ")), nil
}

// printLandNextSteps prints the end-of-life guidance after a human land run:
// what to do with the workspace and how its branches are collected. It is
// omitted when the run needs attention or when the output is JSON. A
// delete-scheduled run words the hint for the deletion that follows.
func printLandNextSteps(out io.Writer, results []landResult, sp *state.Space, deleteScheduled bool) {
	branchMembers, nothingToLand, landed := 0, 0, 0
	mergeUsed, prUsed := false, false
	for i, res := range results {
		if i >= len(sp.Repos) || res.name == "" {
			continue
		}
		if sp.Repos[i].Symlink || sp.Repos[i].ReadOnly {
			continue
		}
		branchMembers++
		switch res.sym {
		case ui.SymOK:
			landed++
			if strings.HasPrefix(res.msg, "landed (merge)") {
				mergeUsed = true
			} else {
				prUsed = true
			}
		case ui.SymPlan:
			landed++
			if strings.Contains(res.msg, "to origin/") && !strings.Contains(res.msg, "open PR") {
				mergeUsed = true
			} else {
				prUsed = true
			}
		case ui.SymSkipped:
			if res.msg == "nothing to land" {
				nothingToLand++
			}
		}
	}
	if branchMembers > 0 && nothingToLand == branchMembers {
		if deleteScheduled {
			_, _ = fmt.Fprintln(out, "nothing to land; the workspace will be removed")
		} else {
			_, _ = fmt.Fprintln(out, "nothing to land; the branch is integrated — the workspace can be removed with --delete, and branches are collected by `wtg prune --check-pr --delete-branch`")
		}
		return
	}
	if landed == 0 {
		return
	}
	if deleteScheduled {
		if mergeUsed {
			_, _ = fmt.Fprintln(out, "next: collect the landed branch with `wtg prune --delete-branch`")
		}
		if prUsed {
			_, _ = fmt.Fprintln(out, "next: the branch survives until the PR merges; collect it with `wtg prune --check-pr --delete-branch`")
		}
		return
	}
	if mergeUsed {
		_, _ = fmt.Fprintln(out, "next: remove the workspace with --delete (or set git config wtg.landDelete true); collect the branch with `wtg prune --delete-branch`")
	}
	if prUsed {
		_, _ = fmt.Fprintln(out, "next: the workspace can be removed with --delete while the branch survives until the PR merges; then `wtg prune --check-pr --delete-branch` collects both")
	}
}

// hasOriginRemote reports whether the remote list contains origin.
func hasOriginRemote(remotes []string) bool {
	for _, name := range remotes {
		if name == "origin" {
			return true
		}
	}
	return false
}

// landPreflightGH checks gh availability and authentication for repos that
// need the "pr" strategy. It runs the checks once per distinct host.
func landPreflightGH(ctx context.Context, runner git.Runner, gh remote.Runner, sp *state.Space, strategies []string) error {
	var needsPR bool
	for i, r := range sp.Repos {
		if r.Symlink || r.ReadOnly || strategies[i] != "pr" {
			continue
		}
		// A repo without origin is reported by landOne before any gh use; it
		// must not make the whole workspace depend on gh.
		if remotes, remErr := runner.Remotes(r.WorktreePath); remErr == nil && !hasOriginRemote(remotes) {
			continue
		}
		needsPR = true
		break
	}
	if !needsPR {
		return nil
	}
	if err := gh.Available(); err != nil {
		return err
	}
	// Collect distinct GitHub hosts from remote URLs.
	hosts := make(map[string]bool)
	for i, r := range sp.Repos {
		if r.Symlink || r.ReadOnly || strategies[i] != "pr" {
			continue
		}
		remoteURL, err := runner.RemoteURL(r.WorktreePath, "origin")
		if err != nil {
			continue
		}
		_, host, _ := remote.ParseGitHubRemote(remoteURL)
		if host != "" {
			hosts[host] = true
		}
	}
	for host := range hosts {
		if err := gh.AuthStatus(ctx, host); err != nil {
			return err
		}
	}
	return nil
}

// hostLogin caches the result of asking gh who is authenticated for one host.
type hostLogin struct {
	login string
	err   error
}

// resolveLandStrategies resolves the effective strategy for every repo once, so
// preflight and landing agree and gh is not asked repeatedly. values are
// "merge" or "pr"; notes names inconclusive auto checks that fell back to pr.
func resolveLandStrategies(ctx context.Context, runner git.Runner, gh remote.Runner, sp *state.Space, override string) ([]string, []string, error) {
	strategies := make([]string, len(sp.Repos))
	var notes []string
	logins := make(map[string]hostLogin)
	for i, r := range sp.Repos {
		if r.Symlink || r.ReadOnly {
			continue
		}
		val := override
		if val == "" {
			v, found, err := runner.ConfigGet(r.RepoPath, "wtg.landStrategy")
			if err != nil {
				return nil, nil, fmt.Errorf("read wtg.landStrategy for %s: %w", r.Name, err)
			}
			if found {
				val = v
			} else {
				val = "pr"
			}
		}
		switch val {
		case "merge", "pr":
			strategies[i] = val
		case "auto":
			s, note := resolveAutoStrategy(ctx, runner, gh, r, logins)
			strategies[i] = s
			if note != "" {
				notes = append(notes, fmt.Sprintf("%s: %s", r.Name, note))
			}
		default:
			return nil, nil, fmt.Errorf("unknown wtg.landStrategy %q for %s: use \"merge\", \"pr\", or \"auto\"", val, r.Name)
		}
	}
	return strategies, notes, nil
}

// resolveAutoStrategy resolves wtg.landStrategy=auto for one repo. Non-GitHub
// hosts use merge (the pr strategy needs GitHub); GitHub asks gh once per host
// who is authenticated and uses merge only when that user owns the repository.
// Every inconclusive check falls back to pr and returns a note.
func resolveAutoStrategy(ctx context.Context, runner git.Runner, gh remote.Runner, r state.RepoEntry, logins map[string]hostLogin) (string, string) {
	remoteURL, err := runner.RemoteURL(r.WorktreePath, "origin")
	if err != nil {
		if remotes, remErr := runner.Remotes(r.WorktreePath); remErr == nil && !hasOriginRemote(remotes) {
			return "merge", "" // landOne reports the missing remote and skips this repo
		}
		return "pr", fmt.Sprintf("wtg.landStrategy=auto: no origin remote (%v); using pr", err)
	}
	ownerRepo, host, ok := remote.ParseGitHubRemote(remoteURL)
	if !ok {
		if host != "" {
			return "merge", ""
		}
		return "pr", "wtg.landStrategy=auto: cannot parse the origin remote; using pr"
	}
	owner, _, _ := strings.Cut(ownerRepo, "/")
	cached, seen := logins[host]
	if !seen {
		if availErr := gh.Available(); availErr != nil {
			cached = hostLogin{err: availErr}
		} else if login, loginErr := gh.ViewerLogin(ctx, host); loginErr != nil {
			cached = hostLogin{err: loginErr}
		} else {
			cached = hostLogin{login: login}
		}
		logins[host] = cached
	}
	if cached.err != nil {
		return "pr", fmt.Sprintf("wtg.landStrategy=auto: cannot determine the GitHub user for %s (%v); using pr", host, cached.err)
	}
	if strings.EqualFold(cached.login, owner) {
		return "merge", ""
	}
	return "pr", ""
}

// landOne performs the land operation for one repo.
func landOne(ctx context.Context, runner git.Runner, gh remote.Runner, sp *state.Space, r state.RepoEntry, strategy string, args SpaceLandArgs) landResult {
	fail := func(format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymFail, fmt.Sprintf(format, a...)}}
	}
	warn := func(format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymWarn, fmt.Sprintf(format, a...)}}
	}

	if r.Symlink {
		return warn("skipped — symlink (always.repos)")
	}
	if r.ReadOnly {
		return warn(readOnlySkipMsg)
	}

	// A repo with no remote cannot be published: report the reason before any
	// git plumbing runs (instead of failing on origin/<base>), and keep the
	// other repos in the workspace landing.
	remotes, err := runner.Remotes(r.WorktreePath)
	if err != nil {
		return fail("listing remotes: %v", err)
	}
	if len(remotes) == 0 {
		return warn("skipped — no remote configured; wtg land cannot publish it")
	}
	if !hasOriginRemote(remotes) {
		return warn("skipped — no origin remote configured; wtg land cannot publish it")
	}

	// Check worktree is on the expected branch.
	st, err := runner.Status(r.WorktreePath)
	if err != nil {
		return fail("status: %v", err)
	}
	if st.Branch != sp.Branch {
		on := st.Branch
		if on == "" {
			on = "detached HEAD"
		}
		return warn("skipped — on %s, expected %s", on, sp.Branch)
	}
	if len(st.Files) > 0 {
		// Warn about uncommitted changes, but continue landing commits.
		_ = st // the warning is appended to the result below
	}

	// Determine the base branch: the branch recorded at new/add time, else the
	// repo's default branch (ADR 0018 D1, ADR 0019 D4).
	baseBranch := r.Base
	if baseBranch == "" {
		baseBranch, err = runner.DefaultBranch(r.WorktreePath)
		if err != nil {
			return fail("%v", err)
		}
	}
	base := "origin/" + baseBranch

	// Count commits to land.
	ahead, err := runner.CommitsAhead(r.WorktreePath, base, sp.Branch)
	if err != nil {
		return fail("counting commits: %v", err)
	}
	if ahead == 0 {
		return landResult{opResult: opResult{r.Name, ui.SymSkipped, "nothing to land"}}
	}

	uncommittedWarn := ""
	if len(st.Files) > 0 {
		uncommittedWarn = " ⚠ uncommitted changes not landed"
	}

	switch strategy {
	case "merge":
		return landMerge(runner, r, sp.Branch, baseBranch, uncommittedWarn, args.DeleteRemoteBranch)
	case "pr":
		return landPR(ctx, runner, gh, r, sp.Branch, baseBranch, args.Draft, uncommittedWarn)
	default:
		return fail("unknown strategy %q", strategy)
	}
}

// landMerge performs the "merge" strategy: fast-forward the remote base branch.
func landMerge(runner git.Runner, r state.RepoEntry, branch, baseBranch, uncommittedWarn string, deleteRemote bool) landResult {
	fail := func(format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymFail, fmt.Sprintf(format, a...)}}
	}
	warn := func(format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymWarn, fmt.Sprintf(format, a...)}}
	}

	if err := runner.PushTo(r.WorktreePath, branch, baseBranch); err != nil {
		msg := err.Error()
		if strings.Contains(msg, "non-fast-forward") || strings.Contains(msg, "rejected") {
			return fail("not a fast-forward — run `wtg rebase`, then retry")
		}
		return fail("push failed: %v", msg)
	}

	// Best-effort fast-forward of the main clone's local base branch.
	// Failure here does not fail the land — `wtg repo sync` handles it.
	_ = runner.FastForward(r.RepoPath, baseBranch)

	if trace.IsDry(runner) {
		msg := fmt.Sprintf("would push %s to origin/%s", branch, baseBranch)
		if deleteRemote {
			msg += fmt.Sprintf(" and delete origin/%s", branch)
		}
		return landResult{opResult: opResult{r.Name, ui.SymPlan, msg + uncommittedWarn}}
	}

	msg := "landed (merge)" + uncommittedWarn
	if deleteRemote {
		// The commits are on the base branch now, so origin/<branch> is
		// redundant; it may also never have been pushed.
		exists, err := runner.RemoteBranchExists(r.WorktreePath, branch)
		switch {
		case err != nil:
			return warn("landed (merge), origin/%s not deleted: %v", branch, err)
		case exists:
			if err := runner.PushDeleteRemote(r.WorktreePath, branch); err != nil {
				return warn("landed (merge), origin/%s not deleted: %v", branch, err)
			}
			msg = fmt.Sprintf("landed (merge), origin/%s deleted%s", branch, uncommittedWarn)
		}
	}
	return landResult{opResult: opResult{r.Name, ui.SymOK, msg}}
}

// landPR performs the "pr" strategy: push and find-or-create a PR.
func landPR(ctx context.Context, runner git.Runner, gh remote.Runner, r state.RepoEntry, branch, baseBranch string, draft bool, uncommittedWarn string) landResult {
	fail := func(format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymFail, fmt.Sprintf(format, a...)}}
	}
	warn := func(pr remote.PR, format string, a ...any) landResult {
		return landResult{opResult: opResult{r.Name, ui.SymWarn, fmt.Sprintf(format, a...)}, pr: pr}
	}

	// Determine host and slug.
	remoteURL, err := runner.RemoteURL(r.WorktreePath, "origin")
	if err != nil {
		return fail("no origin remote: %v", err)
	}
	ownerRepo, host, ok := remote.ParseGitHubRemote(remoteURL)
	if !ok {
		if err := runner.Push(r.WorktreePath, branch); err != nil {
			return fail("pushed but pr strategy needs a GitHub remote (push also failed: %v)", err)
		}
		return fail("pr strategy needs a GitHub remote (branch pushed)")
	}

	// Look for an existing PR first (idempotent).
	existingPR, found, err := gh.FindPR(ctx, host, ownerRepo, branch)
	if err != nil {
		return fail("looking for existing PR: %v", err)
	}
	if found {
		msg := fmt.Sprintf("existing PR %s%s", existingPR.URL, uncommittedWarn)
		return landResult{opResult: opResult{r.Name, ui.SymOK, msg}, pr: existingPR}
	}

	// Push the branch.
	if err := runner.Push(r.WorktreePath, branch); err != nil {
		msg := err.Error()
		if hint := divergedHint(runner, r.WorktreePath, branch); hint != "" {
			msg += "\n" + hint
		}
		return fail("push failed: %v", msg)
	}

	// Create the PR.
	pr, err := gh.CreatePR(ctx, host, ownerRepo, branch, baseBranch, draft)
	if err != nil {
		return warn(remote.PR{}, "pushed, PR not created: %v", err)
	}

	if trace.IsDry(runner) {
		msg := fmt.Sprintf("would push %s and open PR%s", branch, uncommittedWarn)
		return landResult{opResult: opResult{r.Name, ui.SymPlan, msg}, pr: pr}
	}
	msg := fmt.Sprintf("PR %s%s", pr.URL, uncommittedWarn)
	return landResult{opResult: opResult{r.Name, ui.SymOK, msg}, pr: pr}
}

// linkSiblings edits each PR's body to include the sibling block (D7).
func linkSiblings(ctx context.Context, gh remote.Runner, spaceName string, results []landResult, out io.Writer) error {
	// Collect all PRs that were created or found.
	type prEntry struct {
		host      string
		ownerRepo string
		pr        remote.PR
	}
	var prs []prEntry
	for _, res := range results {
		if res.pr.Number == 0 {
			continue
		}
		// We need the host and ownerRepo — rebuild from the result name.
		// The result name is the short name, e.g. "github.com/owner/repo".
		// Extract host and ownerRepo from it.
		parts := strings.SplitN(res.name, "/", 2)
		if len(parts) != 2 {
			continue
		}
		prs = append(prs, prEntry{host: parts[0], ownerRepo: parts[1], pr: res.pr})
	}

	if len(prs) < 2 {
		return nil // nothing to link
	}

	// ADR 0021 D3: a dry run does not write PR bodies; it says what it would do.
	if trace.IsDry(gh) {
		_, _ = fmt.Fprintf(out, "%s would link %d sibling PRs\n", ui.SymPlan, len(prs))
		return nil
	}

	// For each PR, build the sibling references (all others).
	var linkErr error
	for _, entry := range prs {
		var siblings []string
		for _, other := range prs {
			if other.ownerRepo == entry.ownerRepo || other.host != entry.host {
				continue
			}
			siblings = append(siblings, fmt.Sprintf("%s#%d", other.ownerRepo, other.pr.Number))
		}
		if len(siblings) == 0 {
			continue
		}

		currentBody, err := gh.PRBody(ctx, entry.host, entry.ownerRepo, entry.pr.Number)
		if err != nil {
			_, _ = fmt.Fprintf(out, "  %s %s: PR linked, siblings not linked: %v\n", ui.SymWarn, entry.ownerRepo, err)
			linkErr = err
			continue
		}

		newBody := withSiblingBlock(currentBody, spaceName, siblings)
		if newBody == currentBody {
			continue
		}
		if err := gh.SetPRBody(ctx, entry.host, entry.ownerRepo, entry.pr.Number, newBody); err != nil {
			_, _ = fmt.Fprintf(out, "  %s %s: PR created, siblings not linked: %v\n", ui.SymWarn, entry.ownerRepo, err)
			linkErr = err
		}
	}
	return linkErr
}

const (
	siblingBlockStart = "<!-- wtg:siblings:start -->"
	siblingBlockEnd   = "<!-- wtg:siblings:end -->"
)

// withSiblingBlock inserts or replaces the sibling block in body.
// It is idempotent: applying it twice yields the same result.
func withSiblingBlock(body, spaceName string, siblings []string) string {
	var lines []string
	lines = append(lines, siblingBlockStart)
	lines = append(lines, fmt.Sprintf("**Part of workspace `%s`.** These pull requests belong together:", spaceName))
	lines = append(lines, "")
	for _, s := range siblings {
		lines = append(lines, "- "+s)
	}
	lines = append(lines, siblingBlockEnd)
	block := strings.Join(lines, "\n")

	startIdx := strings.Index(body, siblingBlockStart)
	endIdx := strings.Index(body, siblingBlockEnd)
	if startIdx >= 0 && endIdx > startIdx {
		// Replace existing block.
		before := body[:startIdx]
		after := body[endIdx+len(siblingBlockEnd):]
		return strings.TrimRight(before, "\n") + "\n\n" + block + strings.TrimLeft(after, "\n")
	}

	// Append.
	if body == "" {
		return block
	}
	return strings.TrimRight(body, "\n") + "\n\n" + block
}
