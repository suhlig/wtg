package cmd

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/urfave/cli/v3"
	"golang.org/x/sync/errgroup"
	"golang.org/x/term"

	"github.com/suhlig/wtg/internal/config"
	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/remote"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// termWidthFn returns the current terminal column count, or 0 if unknown.
// It is a variable so tests can override it to simulate narrow terminals.
var termWidthFn = func() int {
	w, _, _ := term.GetSize(int(os.Stdout.Fd()))
	return w
}

// opResult holds the outcome of one parallel operation for display in a table.
type opResult struct {
	name string
	sym  string
	msg  string
}

// render returns a styled "symbol message" string for use in table output.
func (r opResult) render() string {
	switch r.sym {
	case ui.SymOK, ui.SymUp:
		return ui.OK.Render(r.sym) + " " + r.msg
	case ui.SymWarn:
		return ui.Warn.Render(r.sym) + " " + ui.Muted.Render(r.msg)
	case ui.SymFail:
		return ui.Fail.Render(r.sym + " " + r.msg)
	default:
		return r.sym + " " + r.msg
	}
}

// renderSym returns just the styled symbol character for use in progress output.
func (r opResult) renderSym() string {
	switch r.sym {
	case ui.SymOK, ui.SymUp:
		return ui.OK.Render(r.sym)
	case ui.SymWarn:
		return ui.Warn.Render(r.sym)
	case ui.SymFail:
		return ui.Fail.Render(r.sym)
	default:
		return r.sym
	}
}

// RepoCommand returns the `wtg repo` command with its subcommands.
func RepoCommand(runner git.Runner, gh remote.Runner, fsys ...trace.FS) *cli.Command {
	return &cli.Command{
		Name:  "repo",
		Usage: "manage repositories",
		Description: `Operates on the main repo clones (not workspace worktrees). Use these
commands to inspect and update the clones that wtg discovers under
discovery.root_dir.`,
		Commands: []*cli.Command{
			{
				Name:      "status",
				Usage:     "show status of main repo clones",
				ArgsUsage: "[<repo>...]",
				Description: `Shows branch, dirty status, and ahead/behind counts for each discovered
repo clone. Without arguments, all repos are shown. Pass repo names to
filter the output. Use --long (-l) to also show each repo's remote URL
and local path. A repo argument of "." means the repo containing the
current directory.`,
				ShellComplete: completeRepos,
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:    "long",
						Aliases: []string{"l"},
						Usage:   "also show remote URL and local path",
					},
					outputFormatFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cfg, err := config.Load(cmd.String("config"))
					if err != nil {
						return err
					}
					return RunRepoStatusFormat(cfg, runner, cmd.Args().Slice(), cmd.Bool("long"), cmd.String("format"), os.Stdout)
				},
			},
			{
				Name:      "fetch",
				Usage:     "fetch from origin for all repos (no fast-forward)",
				ArgsUsage: "[<repo>...]",
				Description: `Downloads new commits from origin for each repo without updating any
local branches (equivalent to git fetch origin). Runs in parallel.
A repo argument of "." means the repo containing the current directory.`,
				ShellComplete: completeRepos,
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cfg, err := config.Load(cmd.String("config"))
					if err != nil {
						return err
					}
					return RunFetch(cfg, runner, cmd.Args().Slice(), os.Stdout)
				},
			},
			{
				Name:      "sync",
				Usage:     "fetch and fast-forward repos to origin's default branch",
				ArgsUsage: "[<repo>...]",
				Description: `Fetches origin and fast-forwards each repo's default branch (main, master,
etc.) if it has no uncommitted changes. Repos with uncommitted changes or a
diverged branch are skipped with a warning. Runs in parallel.
Use --progress to watch per-repo progress; ~ means a fetch is in flight.
A repo argument of "." means the repo containing the current directory.`,
				ShellComplete: completeRepos,
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:  "progress",
						Usage: "show live per-repo progress indicators",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cfg, err := config.Load(cmd.String("config"))
					if err != nil {
						return err
					}
					return RunSync(cfg, runner, cmd.Args().Slice(), cmd.Bool("progress"), os.Stdout)
				},
			},
			{
				Name:      "default-branch",
				Usage:     "show, set, or refresh repos' default branch",
				ArgsUsage: "[<repo>...]",
				Description: `Resolves each repo's default branch and prints its value and source
(override, remote, or local). Without repo arguments it uses the repo
containing the current directory.

The value is cached in the repo clone's git config as wtg.defaultBranch,
which is also a user override: wtg repo default-branch --set <branch>
writes it, and --clear removes it and re-detects. An origin/HEAD that
points elsewhere is reported, never overwritten automatically.`,
				ShellComplete: completeRepos,
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "set",
						Usage: "override this clone's default branch (git config wtg.defaultBranch)",
					},
					&cli.BoolFlag{
						Name:  "clear",
						Usage: "remove the stored value and re-detect",
					},
					&cli.BoolFlag{
						Name:  "refresh",
						Usage: "re-detect instead of using the stored value",
					},
					&cli.BoolFlag{
						Name:  "offline",
						Usage: "do not query the remote; use the cached origin/HEAD and local branches only",
					},
					outputFormatFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					cfg, err := config.Load(cmd.String("config"))
					if err != nil {
						return err
					}
					opts := RepoDefaultBranchOptions{
						Set:     cmd.String("set"),
						Clear:   cmd.Bool("clear"),
						Refresh: cmd.Bool("refresh"),
						Offline: cmd.Bool("offline"),
						Format:  cmd.String("format"),
					}
					if opts.Set != "" && opts.Clear {
						return fmt.Errorf("--set and --clear cannot be combined")
					}
					if opts.Set != "" && opts.Refresh {
						return fmt.Errorf("--set and --refresh cannot be combined")
					}
					if opts.Clear && opts.Refresh {
						return fmt.Errorf("--clear and --refresh cannot be combined")
					}
					args := cmd.Args().Slice()
					if len(args) == 0 {
						args = []string{"."}
					}
					return RunRepoDefaultBranch(cfg, runner, args, opts, os.Stdout)
				},
			},
			ArchiveCommand(runner, gh, fsys...),
			UnarchiveCommand(gh, fsys...),
		},
	}
}

// discoverRepoPaths recursively scans root up to maxDepth levels deep and
// returns the absolute paths of all directories containing a .git entry.
// Directories that are themselves git repos are not recursed into.
// Hidden directories (name starting with ".") are skipped.
func discoverRepoPaths(root string, maxDepth int) ([]string, error) {
	return scanDir(root, maxDepth, 0)
}

// discoverAllRepoPaths scans each root in roots and returns the combined,
// deduplicated list of absolute repo paths (sorted by root order, then path).
func discoverAllRepoPaths(roots []string, maxDepth int) ([]string, error) {
	seen := make(map[string]bool)
	var all []string
	for _, root := range roots {
		paths, err := discoverRepoPaths(root, maxDepth)
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", root, err)
		}
		for _, p := range paths {
			if !seen[p] {
				seen[p] = true
				all = append(all, p)
			}
		}
	}
	return all, nil
}

// repoName returns the short display name for a repo at absPath, computed as
// its path relative to whichever root in roots is a prefix of it. Falls back
// to absPath if no root matches. A repo sitting exactly at a root dir would
// produce "." from filepath.Rel; in that case the root's own base name is used.
func repoName(roots []string, absPath string) string {
	for _, root := range roots {
		rel, err := filepath.Rel(root, absPath)
		if err == nil && !strings.HasPrefix(rel, "..") {
			if rel == "." {
				return filepath.Base(root)
			}
			return filepath.ToSlash(rel)
		}
	}
	return absPath
}

func scanDir(dir string, maxDepth, depth int) ([]string, error) {
	if isGitRepo(dir) {
		return []string{dir}, nil
	}
	if depth >= maxDepth {
		return nil, nil
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var paths []string
	for _, e := range entries {
		if !e.IsDir() || e.Name()[0] == '.' {
			continue
		}
		sub, err := scanDir(filepath.Join(dir, e.Name()), maxDepth, depth+1)
		if err != nil {
			return nil, err
		}
		paths = append(paths, sub...)
	}
	return paths, nil
}

func isGitRepo(path string) bool {
	_, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil
}

// RunFetch fetches from origin for each repo without fast-forwarding. If args
// is empty, all discovered repos are fetched. Otherwise args are short names
// (relative to a discovery root dir) to fetch.
func RunFetch(cfg *config.Config, runner git.Runner, args []string, out io.Writer) error {
	paths, err := resolveRepoPaths(cfg, runner, args)
	if err != nil {
		return err
	}

	roots := cfg.DiscoveryRootDirs()
	results := make([]opResult, len(paths))
	defer noticeSlow(runner, repoLabel(roots))()

	var g errgroup.Group
	for i, p := range paths {
		g.Go(func() error {
			name := repoName(roots, p)
			if skip, _ := hasNoRemotes(p, runner); skip {
				return nil
			}
			if err := runner.Fetch(p); err != nil {
				results[i] = opResult{name, ui.SymFail, err.Error()}
			} else if trace.IsDry(runner) {
				results[i] = opResult{name, ui.SymPlan, "would fetch"}
			} else {
				results[i] = opResult{name, ui.SymOK, "fetched"}
			}
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to results[i]

	tbl := ui.NewTableWriter(out)
	for _, r := range results {
		if r.name == "" {
			continue
		}
		tbl.Row(r.name, r.render())
	}
	tbl.Flush()
	return nil
}

// RunSync fetches and fast-forwards each repo's default branch. If args is
// empty, all discovered repos are synced. Otherwise, args are short names
// (relative to a discovery root dir) to sync. When progress is true, a bracketed
// row of placeholder dots is printed upfront — one per repo — and each dot is
// replaced in-place with the result symbol (✓ ↑ ⚠ !) as soon as that repo
// finishes, by reprinting the whole line from column 0 with \r.
func RunSync(cfg *config.Config, runner git.Runner, args []string, progress bool, out io.Writer) error {
	paths, err := resolveRepoPaths(cfg, runner, args)
	if err != nil {
		return err
	}

	roots := cfg.DiscoveryRootDirs()
	results := make([]opResult, len(paths))

	// syms holds the current display symbol for each repo slot.
	syms := make([]string, len(paths))
	for i := range syms {
		syms[i] = "·"
	}

	// inFlight tracks the number of goroutines currently inside syncOne.
	var inFlight atomic.Int32

	// termWidth is the terminal column count, or 0 when unknown (not a tty).
	termWidth := termWidthFn()
	showProgress := progress && ui.Color

	// printProgress rewrites the progress bar from column 0, even when the bar
	// wraps across multiple terminal lines.  When the bar occupies more than one
	// line we first move the cursor back up to the first line with ANSI cursor-up
	// sequences (\x1b[A), then CR to column 0, before reprinting.
	// When termWidth is unknown (0) we fall back to plain \r — same as before.
	// A "(N fetching)" suffix after the closing bracket shows how many network
	// calls are in flight so the user can tell whether sync is still working.
	printProgress := func() {
		n := inFlight.Load()
		suffix := ""
		if n > 0 {
			suffix = fmt.Sprintf(" (%d fetching)", n)
			// Name the straggler, so a stalled sync says which repo it waits on.
			if note := slowBarNote(runner, repoLabel(roots)); note != "" {
				suffix = fmt.Sprintf(" (%d fetching; %s)", n, note)
			}
		}
		var b strings.Builder
		// Total visible columns: len(syms) slots + 2 brackets + len(suffix).
		totalCols := len(syms) + 2 + len(suffix)
		if termWidth > 0 {
			extraLines := totalCols / termWidth
			for range extraLines {
				b.WriteString("\x1b[A") // cursor up one line
			}
		}
		b.WriteRune('\r')
		b.WriteRune('[')
		for _, s := range syms {
			b.WriteString(s)
		}
		b.WriteRune(']')
		b.WriteString(suffix)
		b.WriteString("\x1b[K") // erase to end of line so a shrinking suffix leaves no ghost chars
		_, _ = fmt.Fprint(out, b.String())
	}

	var mu sync.Mutex
	if showProgress && len(paths) > 0 {
		mu.Lock()
		printProgress()
		mu.Unlock()
	}

	// Redraw on a timer too, so the slow note appears and its duration ticks
	// even while every repo is stuck and no result arrives. Without a bar, print
	// a line instead.
	var stopSlow func()
	if showProgress {
		stopSlow = watchSlow(runner, slowInterval, func() {
			mu.Lock()
			printProgress()
			mu.Unlock()
		})
	} else {
		stopSlow = noticeSlow(runner, repoLabel(roots))
	}

	var g errgroup.Group
	for i, p := range paths {
		g.Go(func() error {
			if showProgress {
				inFlight.Add(1)
				mu.Lock()
				syms[i] = ui.SymBusy
				printProgress()
				mu.Unlock()
			}
			name := repoName(roots, p)
			sym, msg := syncOne(p, runner)
			if showProgress {
				inFlight.Add(-1)
			}
			if sym == "" && msg == "" {
				if showProgress {
					mu.Lock()
					syms[i] = ui.SymSkipped // omitted — distinct from pending · or in-flight ~
					printProgress()
					mu.Unlock()
				}
				return nil // repo has no remotes; leave results[i] as zero value
			}
			results[i] = opResult{name, sym, msg}
			if showProgress {
				mu.Lock()
				syms[i] = results[i].renderSym()
				printProgress()
				mu.Unlock()
			}
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to results[i]
	stopSlow()   // before the final newline, or a redraw would land after it

	if showProgress {
		_, _ = fmt.Fprintln(out)
	}

	tbl := ui.NewTableWriter(out)
	for _, r := range results {
		if r.name == "" {
			continue
		}
		tbl.Row(r.name, r.render())
	}
	tbl.Flush()
	return nil
}

// RepoDefaultBranchOptions selects what RunRepoDefaultBranch does.
type RepoDefaultBranchOptions struct {
	Set     string
	Clear   bool
	Refresh bool
	Offline bool
	Format  string
}

type defaultBranchJSON struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	Branch     string `json:"branch,omitempty"`
	Source     string `json:"source"`
	Stored     string `json:"stored,omitempty"`
	Stale      bool   `json:"stale,omitempty"`
	RemoteHead string `json:"remote_head,omitempty"`
	Error      string `json:"error,omitempty"`
}

type defaultBranchOutputJSON struct {
	SchemaVersion int                 `json:"schema_version"`
	Repos         []defaultBranchJSON `json:"repos"`
	Attention     []string            `json:"attention"`
}

type repoDefaultBranchResult struct {
	opResult
	repoPath   string
	branch     string
	source     git.DefaultBranchSource
	stored     string
	stale      bool
	remoteHead string
	errText    string
}

// RunRepoDefaultBranch resolves the default branch of the named repos (or all
// discovered repos when args is empty) and prints one row per repo. With Set
// or Clear it updates the clone's git config first; Refresh ignores the stored
// value and detects again. Offline skips remote queries (ADR 0040).
func RunRepoDefaultBranch(cfg *config.Config, runner git.Runner, args []string, opts RepoDefaultBranchOptions, out io.Writer) error {
	if err := validateFormat(opts.Format); err != nil {
		return err
	}
	paths, err := resolveRepoPaths(cfg, runner, args)
	if err != nil {
		return err
	}

	roots := cfg.DiscoveryRootDirs()
	results := make([]repoDefaultBranchResult, len(paths))
	var g errgroup.Group
	for i, p := range paths {
		g.Go(func() error {
			results[i] = defaultBranchOne(p, runner, opts)
			results[i].name = repoName(roots, p)
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to results[i]

	if formatIsJSON(opts.Format) {
		doc := defaultBranchOutputJSON{
			SchemaVersion: jsonSchemaVersion,
			Repos:         []defaultBranchJSON{},
			Attention:     []string{},
		}
		for _, r := range results {
			j := defaultBranchJSON{
				Name:       r.name,
				Path:       r.repoPath,
				Branch:     r.branch,
				Source:     string(r.source),
				Stored:     r.stored,
				Stale:      r.stale,
				RemoteHead: r.remoteHead,
				Error:      r.errText,
			}
			if j.Source == "" {
				j.Source = string(git.DefaultBranchUnknown)
			}
			doc.Repos = append(doc.Repos, j)
			switch {
			case r.errText != "":
				doc.Attention = append(doc.Attention, fmt.Sprintf("%s: %s", r.name, r.errText))
			case r.stale:
				doc.Attention = append(doc.Attention, fmt.Sprintf("%s: origin/HEAD points to %s", r.name, r.remoteHead))
			}
		}
		return writeJSON(out, doc)
	}

	tbl := ui.NewTableWriter(out)
	for _, r := range results {
		tbl.Row(r.name, r.render())
	}
	tbl.Flush()
	return nil
}

func defaultBranchOne(repoPath string, runner git.Runner, opts RepoDefaultBranchOptions) repoDefaultBranchResult {
	dry := trace.IsDry(runner)
	if opts.Set != "" {
		if dry {
			return repoDefaultBranchResult{
				opResult: opResult{sym: ui.SymPlan, msg: fmt.Sprintf("would set default branch to %s", opts.Set)},
				repoPath: repoPath, branch: opts.Set, source: git.DefaultBranchOverride,
			}
		}
		if err := runner.ConfigSet(repoPath, git.DefaultBranchConfigKey, opts.Set); err != nil {
			return repoDefaultBranchResult{
				opResult: opResult{sym: ui.SymFail, msg: fmt.Sprintf("set default branch: %v", err)},
				repoPath: repoPath, errText: err.Error(),
			}
		}
		return repoDefaultBranchResult{
			opResult: opResult{sym: ui.SymOK, msg: fmt.Sprintf("%s (override)", opts.Set)},
			repoPath: repoPath, branch: opts.Set, source: git.DefaultBranchOverride,
		}
	}
	if opts.Clear {
		if dry {
			return repoDefaultBranchResult{
				opResult: opResult{sym: ui.SymPlan, msg: "would clear the stored default branch and re-detect"},
				repoPath: repoPath,
			}
		}
		if err := runner.ConfigUnset(repoPath, git.DefaultBranchConfigKey); err != nil {
			return repoDefaultBranchResult{
				opResult: opResult{sym: ui.SymFail, msg: fmt.Sprintf("clear default branch: %v", err)},
				repoPath: repoPath, errText: err.Error(),
			}
		}
		// Fall through to re-detect.
	}

	info, err := git.ResolveDefaultBranch(runner, repoPath, git.DefaultBranchOptions{
		Refresh: opts.Refresh || opts.Clear,
		Offline: opts.Offline,
	})
	if err != nil {
		return repoDefaultBranchResult{
			opResult: opResult{sym: ui.SymFail, msg: fmt.Sprintf("unknown — %v", err)},
			repoPath: repoPath, source: git.DefaultBranchUnknown, errText: err.Error(),
		}
	}

	res := repoDefaultBranchResult{
		repoPath: repoPath, branch: info.Branch, source: info.Source,
		stored: info.Stored, stale: info.Stale, remoteHead: info.RemoteHead,
	}
	value := fmt.Sprintf("%s (%s)", info.Branch, info.Source)
	switch {
	case info.Stale:
		res.opResult = opResult{sym: ui.SymWarn, msg: fmt.Sprintf("%s — origin/HEAD points to %s; --refresh updates", value, info.RemoteHead)}
	case info.Changed && info.Source == git.DefaultBranchRemote:
		res.opResult = opResult{sym: ui.SymOK, msg: fmt.Sprintf("%s, was %s", value, info.Stored)}
	case info.Changed && info.Source == git.DefaultBranchLocal:
		res.opResult = opResult{sym: ui.SymOK, msg: fmt.Sprintf("%s; stored %s left unchanged", value, info.Stored)}
	default:
		res.opResult = opResult{sym: ui.SymOK, msg: value}
	}
	return res
}

// repoLabel returns a function that turns the directory git ran in into the
// repo's short name.
func repoLabel(roots []string) func(string) string {
	return func(p string) string { return repoName(roots, p) }
}

// hasNoRemotes reports true when the repo has no configured remotes.
// Errors from Remotes() are treated as "has remotes" so unexpected failures
// still surface through the normal fetch/sync path rather than being swallowed.
func hasNoRemotes(repoPath string, runner git.Runner) (bool, error) {
	remotes, err := runner.Remotes(repoPath)
	if err != nil {
		return false, err
	}
	return len(remotes) == 0, nil
}

// syncOne performs the fetch + fast-forward for a single repo and returns a
// symbol and human-readable message describing the outcome.
func syncOne(repoPath string, runner git.Runner) (string, string) {
	if skip, _ := hasNoRemotes(repoPath, runner); skip {
		return "", "" // sentinel: caller must check for empty name in results
	}

	defaultBranch, err := runner.DefaultBranch(repoPath)
	if err != nil {
		return ui.SymFail, fmt.Sprintf("error: %v", err)
	}

	st, err := runner.Status(repoPath)
	if err != nil {
		return ui.SymFail, fmt.Sprintf("error: %v", err)
	}

	if st.Branch != defaultBranch {
		return ui.SymWarn, fmt.Sprintf("skipped — on branch %s, not %s", st.Branch, defaultBranch)
	}
	modified, _ := classifyFiles(st.Files)
	if modified > 0 {
		return ui.SymWarn, "skipped — working tree has uncommitted changes"
	}

	if err := runner.Fetch(repoPath); err != nil {
		return ui.SymFail, fmt.Sprintf("error fetching: %v", err)
	}

	st, err = runner.Status(repoPath)
	if err != nil {
		return ui.SymFail, fmt.Sprintf("error: %v", err)
	}

	dry := trace.IsDry(runner)
	if st.Behind == 0 {
		if dry {
			// The fetch was skipped, so this is the state as of the last fetch.
			return ui.SymOK, "up to date (as of the last fetch)"
		}
		return ui.SymOK, "up to date"
	}

	if err := runner.FastForward(repoPath, defaultBranch); err != nil {
		return ui.SymFail, fmt.Sprintf("error fast-forwarding: %v", err)
	}

	n := st.Behind
	commits := "commits"
	if n == 1 {
		commits = "commit"
	}
	if dry {
		return ui.SymPlan, fmt.Sprintf("would fetch and fast-forward to origin/%s (%d %s behind as of the last fetch)", defaultBranch, n, commits)
	}
	return ui.SymUp, fmt.Sprintf("fast-forwarded to origin/%s (%d %s)", defaultBranch, n, commits)
}

// resolveRepoPaths returns paths for all repos to operate on. When args is
// empty it discovers all repos under all configured root dirs (sorted);
// otherwise it resolves each named arg against the discovered repos using the
// same matching as the workspace commands — exact short name, unique basename,
// or unique partial segment match (see repoInSet) — so nested repos can be
// addressed by their short name here too. A "." argument first resolves to the
// short name of the repo containing the current directory (ADR 0025). An
// unknown or ambiguous name errors.
func resolveRepoPaths(cfg *config.Config, runner git.Runner, args []string) ([]string, error) {
	roots := cfg.DiscoveryRootDirs()
	allPaths, err := discoverAllRepoPaths(roots, cfg.Discovery.MaxDepth)
	if err != nil {
		return nil, err
	}
	if len(args) == 0 {
		sort.Strings(allPaths)
		return allPaths, nil
	}

	args, err = resolveRepoArgs(runner, cfg, args)
	if err != nil {
		return nil, err
	}

	allNames := make([]string, 0, len(allPaths))
	byName := make(map[string]string, len(allPaths))
	for _, p := range allPaths {
		name := repoName(roots, p)
		allNames = append(allNames, name)
		byName[name] = p
	}
	paths := make([]string, 0, len(args))
	for _, name := range args {
		canonical, ok, err := repoInSet(allNames, name)
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(roots) == 1 {
				return nil, fmt.Errorf("repo %q not found under %s", name, roots[0])
			}
			return nil, fmt.Errorf("repo %q not found under any discovery root dir", name)
		}
		paths = append(paths, byName[canonical])
	}
	return paths, nil
}

// RunRepoStatus prints a status table for all discovered repos (or the named
// subset). Each row shows the repo name, current branch, working-tree state,
// and ahead/behind counts relative to origin. When long is true, the remote
// URL and absolute path are appended in a muted style.
func RunRepoStatus(cfg *config.Config, runner git.Runner, args []string, long bool, out io.Writer) error {
	return RunRepoStatusFormat(cfg, runner, args, long, "table", out)
}

// repoStatusInfo is the shared data structure behind the repo status table and
// its JSON view (ADR 0031 D3).
type repoStatusInfo struct {
	Name          string
	Path          string
	Status        git.RepoStatus
	Err           error
	DefaultBranch string
	RemoteURL     string
}

// mainRepoStatusJSON is one main-clone row in the repo status and combined
// status JSON documents.
type mainRepoStatusJSON struct {
	Name          string `json:"name"`
	Path          string `json:"path"`
	Branch        string `json:"branch"`
	DefaultBranch string `json:"default_branch,omitempty"`
	Clean         *bool  `json:"clean,omitempty"`
	Modified      int    `json:"modified"`
	Untracked     int    `json:"untracked"`
	Ahead         int    `json:"ahead"`
	Behind        int    `json:"behind"`
	Upstream      string `json:"upstream,omitempty"`
	RemoteURL     string `json:"remote_url,omitempty"`
	Error         string `json:"error,omitempty"`
}

type repoStatusOutputJSON struct {
	SchemaVersion int                  `json:"schema_version"`
	Repos         []mainRepoStatusJSON `json:"repos"`
	Attention     []string             `json:"attention"`
}

func (i repoStatusInfo) json() mainRepoStatusJSON {
	j := mainRepoStatusJSON{
		Name:          i.Name,
		Path:          i.Path,
		Branch:        i.Status.Branch,
		DefaultBranch: i.DefaultBranch,
		Ahead:         i.Status.Ahead,
		Behind:        i.Status.Behind,
		Upstream:      i.Status.Upstream,
		RemoteURL:     i.RemoteURL,
	}
	if i.Err != nil {
		j.Error = i.Err.Error()
		return j
	}
	modified, untracked := classifyFiles(i.Status.Files)
	clean := modified == 0 && untracked == 0
	j.Clean = &clean
	j.Modified, j.Untracked = modified, untracked
	return j
}

func (i repoStatusInfo) attention() []string {
	if i.Err != nil {
		return []string{fmt.Sprintf("%s: status failed: %v", i.Name, i.Err)}
	}
	var out []string
	modified, untracked := classifyFiles(i.Status.Files)
	if modified+untracked > 0 {
		out = append(out, fmt.Sprintf("%s: uncommitted changes", i.Name))
	}
	if i.DefaultBranch != "" && i.Status.Branch != i.DefaultBranch {
		on := i.Status.Branch
		if on == "" {
			on = "detached HEAD"
		}
		out = append(out, fmt.Sprintf("%s: on branch %s, expected %s", i.Name, on, i.DefaultBranch))
	}
	return out
}

func (i repoStatusInfo) tableCols(long bool) []string {
	if i.Err != nil {
		return []string{ui.Fail.Render(ui.SymFail + " " + i.Err.Error())}
	}
	cols := []string{
		branchCol(i.Status.Branch, i.DefaultBranch),
		statusCol(i.Status.Files),
		aheadBehindCol(i.Status.Ahead, i.Status.Behind, i.Status.Upstream != ""),
	}
	if long {
		cols = append(cols, ui.Muted.Render(i.RemoteURL), ui.Muted.Render(i.Path))
	}
	return cols
}

// collectRepoStatuses gathers status for each repo in parallel.
func collectRepoStatuses(cfg *config.Config, runner git.Runner, args []string, includeRemote bool) ([]repoStatusInfo, error) {
	paths, err := resolveRepoPaths(cfg, runner, args)
	if err != nil {
		return nil, err
	}
	roots := cfg.DiscoveryRootDirs()
	infos := make([]repoStatusInfo, len(paths))
	var g errgroup.Group
	for i, p := range paths {
		g.Go(func() error {
			info := repoStatusInfo{Name: repoName(roots, p), Path: p}
			st, err := runner.Status(p)
			if err != nil {
				info.Err = err
				infos[i] = info
				return nil
			}
			info.Status = st
			info.DefaultBranch, _ = runner.DefaultBranch(p)
			if includeRemote {
				info.RemoteURL, _ = runner.RemoteURL(p, "origin")
			}
			infos[i] = info
			return nil
		})
	}
	_ = g.Wait() // goroutines always return nil; outcomes are written to infos[i]
	return infos, nil
}

// RunRepoStatusFormat prints repo status as a table or JSON document.
func RunRepoStatusFormat(cfg *config.Config, runner git.Runner, args []string, long bool, format string, out io.Writer) error {
	if err := validateFormat(format); err != nil {
		return err
	}
	infos, err := collectRepoStatuses(cfg, runner, args, long || formatIsJSON(format))
	if err != nil {
		return err
	}
	if formatIsJSON(format) {
		doc := repoStatusOutputJSON{
			SchemaVersion: jsonSchemaVersion,
			Repos:         []mainRepoStatusJSON{},
			Attention:     []string{},
		}
		for _, info := range infos {
			doc.Repos = append(doc.Repos, info.json())
			doc.Attention = append(doc.Attention, info.attention()...)
		}
		return writeJSON(out, doc)
	}

	tbl := ui.NewTableWriter(out)
	for _, info := range infos {
		tbl.Row(append([]string{info.Name}, info.tableCols(long)...)...)
	}
	tbl.Flush()
	return nil
}

// branchCol renders the branch name. Detached HEAD is yellow (unexpected git
// state). A branch that differs from the expected branch is red (likely a
// mistake). The expected branch is the space's branch for worktrees, or the
// repo's default branch for main clones.
func branchCol(branch, defaultBranch string) string {
	if branch == "" {
		return ui.Warn.Render("[(detached)]")
	}
	text := "[" + branch + "]"
	if defaultBranch == "" || branch == defaultBranch {
		return ui.Muted.Render(text)
	}
	return ui.Fail.Render(text)
}

// statusCol renders the working-tree state as a clean/dirty summary.
func statusCol(files []git.FileStatus) string {
	modified, untracked := classifyFiles(files)
	if modified == 0 && untracked == 0 {
		return ui.OK.Render(ui.SymOK + " clean")
	}
	var parts []string
	if modified > 0 {
		parts = append(parts, fmt.Sprintf("%d modified", modified))
	}
	if untracked > 0 {
		parts = append(parts, fmt.Sprintf("%d untracked", untracked))
	}
	return ui.Fail.Render(ui.SymFail + " " + strings.Join(parts, ", "))
}

// aheadBehindCol renders ahead/behind counts.
// No upstream → "(local)" muted. In sync → empty. Otherwise shows the
// non-zero direction(s); diverged (both non-zero) is red, behind-only is yellow.
func aheadBehindCol(ahead, behind int, hasUpstream bool) string {
	if !hasUpstream {
		return ui.Muted.Render("(local)")
	}
	a := fmt.Sprintf("%s%d", ui.SymUp, ahead)
	b := fmt.Sprintf("↓%d", behind)
	switch {
	case ahead > 0 && behind > 0:
		return ui.Fail.Render(a + " " + b)
	case behind > 0:
		return ui.Warn.Render(b)
	case ahead > 0:
		return a
	default:
		return ""
	}
}

// classifyFiles counts modified (any non-untracked change) and untracked files.
func classifyFiles(files []git.FileStatus) (modified, untracked int) {
	for _, f := range files {
		if f.Index == '?' && f.Worktree == '?' {
			untracked++
		} else {
			modified++
		}
	}
	return
}
