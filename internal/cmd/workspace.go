package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/modfile"

	"github.com/suhlig/wtg/internal/git"
	"github.com/suhlig/wtg/internal/saga"
	"github.com/suhlig/wtg/internal/state"
	"github.com/suhlig/wtg/internal/trace"
	"github.com/suhlig/wtg/internal/ui"
)

// repoTarget holds resolved paths for one repo's participation in a space.
type repoTarget struct {
	name         string // short name relative to discovery.root_dir
	repoPath     string // absolute path to the main clone
	worktreePath string // absolute path for the new worktree or symlink
	createBranch bool   // whether to create a new branch (set during pre-flight)
	remoteBase   string // set when branch exists only on remote; used as start point for WorktreeAdd
	freshBase    string // origin/<base> chosen when the local base is behind it
	symlink      bool   // true if this entry should be a symlink to the main clone, not a worktree

	// base is the branch the worktree branch is cut from, recorded in state when
	// it is a remote-tracking branch other than the default (ADR 0018 D1).
	base string

	// Read-only members (ADR 0024): a detached worktree at detachAt, recorded
	// in state as read_only with the user's intent ref.
	readOnly   bool
	ref        string // the ref as the user gave it, or origin/<default branch>
	detachAt   string // the commit ref resolved to, used for the detached checkout
	hasGoMod   bool   // whether the pinned commit has a go.mod (read-only members only)
	isPromoted bool   // true if target is being promoted from read-only to branch worktree
}

// targetsFromState converts existing state repo entries back into repoTargets.
func targetsFromState(sp *state.Space) []*repoTarget {
	targets := make([]*repoTarget, len(sp.Repos))
	for i, r := range sp.Repos {
		targets[i] = &repoTarget{
			name:         r.Name,
			repoPath:     r.RepoPath,
			worktreePath: r.WorktreePath,
			symlink:      r.Symlink,
			base:         r.Base,
			readOnly:     r.ReadOnly,
			ref:          r.Ref,
		}
	}
	return targets
}

// buildTargets resolves the set of repos to include in a space.
//
// Each element of names must be a short name; "." has already been resolved to
// a short name by resolveRepoArgs (ADR 0025 D4).
func buildTargets(roots []string, spacePath string, allPaths, names []string) ([]*repoTarget, error) {
	if len(names) == 0 {
		targets := make([]*repoTarget, 0, len(allPaths))
		for _, p := range allPaths {
			name := repoName(roots, p)
			targets = append(targets, &repoTarget{
				name:         name,
				repoPath:     p,
				worktreePath: filepath.Join(spacePath, filepath.FromSlash(name)),
			})
		}
		return targets, nil
	}

	allNames := make([]string, 0, len(allPaths))
	byName := make(map[string]string, len(allPaths))
	for _, p := range allPaths {
		name := repoName(roots, p)
		allNames = append(allNames, name)
		byName[name] = p
	}
	targets := make([]*repoTarget, 0, len(names))
	for _, input := range names {
		canonical, ok, err := repoInSet(allNames, input)
		if err != nil {
			return nil, err
		}
		if !ok {
			if len(roots) == 1 {
				return nil, fmt.Errorf("repo %q not found under %s", input, roots[0])
			}
			return nil, fmt.Errorf("repo %q not found under any discovery root dir", input)
		}
		targets = append(targets, &repoTarget{
			name:         canonical,
			repoPath:     byName[canonical],
			worktreePath: filepath.Join(spacePath, filepath.FromSlash(canonical)),
		})
	}
	return targets, nil
}

// ambiguousRepoError reports a repo name that matched more than one repo.
type ambiguousRepoError struct {
	input   string
	matches []string
}

func (e *ambiguousRepoError) Error() string {
	return fmt.Sprintf("repo name %q is ambiguous, matches: %s", e.input, strings.Join(e.matches, ", "))
}

// repoNamesIndex returns the discovered repos as canonical slash-separated
// names (relative to rootDir) plus a name → absolute path index.
func repoNamesIndex(rootDir string, allPaths []string) (names []string, byName map[string]string) {
	byName = make(map[string]string, len(allPaths))
	for _, p := range allPaths {
		name, _ := filepath.Rel(rootDir, p)
		name = filepath.ToSlash(name)
		names = append(names, name)
		byName[name] = p
	}
	return names, byName
}

// repoInSet resolves input against a set of slash-separated repo names.
//
// Resolution is staged, most specific first:
//
//  1. an exact full-name match wins outright;
//  2. otherwise a unique exact match on the final path element (the repo
//     basename) is accepted, so repos nested under org/group directories can be
//     addressed by their short name;
//  3. otherwise a unique partial match is accepted: input matches a repo when
//     it is a substring of any of the repo name's slash-separated segments, so
//     `infra` resolves to `github.com/uhlig-it/infrastructure` and `uhlig`
//     resolves to it via the org segment.
//
// Stages 2 and 3 are rejected when they yield more than one candidate: an
// *ambiguousRepoError listing every candidate is returned. Step 2 is checked
// first so that typing a repo's exact short name never becomes ambiguous merely
// because another repo contains it as a substring. No match at all returns
// ok == false with a nil error.
func repoInSet(names []string, input string) (canonical string, ok bool, err error) {
	for _, n := range names {
		if n == input {
			return n, true, nil
		}
	}

	var exactBase []string
	for _, n := range names {
		if path.Base(n) == input {
			exactBase = append(exactBase, n)
		}
	}
	if len(exactBase) == 1 {
		return exactBase[0], true, nil
	}

	// Fall back to substring matching against any path segment. When the exact
	// basename was itself ambiguous, its matches are a subset of these.
	var matches []string
	for _, n := range names {
		if nameHasSegmentContaining(n, input) {
			matches = append(matches, n)
		}
	}
	switch len(matches) {
	case 0:
		return "", false, nil
	case 1:
		return matches[0], true, nil
	default:
		sort.Strings(matches)
		return "", false, &ambiguousRepoError{input: input, matches: matches}
	}
}

// nameHasSegmentContaining reports whether input is a non-empty substring of any
// slash-separated segment of the slash-separated repo name.
func nameHasSegmentContaining(name, input string) bool {
	if input == "" {
		return false
	}
	for seg := range strings.SplitSeq(name, "/") {
		if strings.Contains(seg, input) {
			return true
		}
	}
	return false
}

// resolveRepoName resolves input to its canonical name within names, mapping a
// non-match to a not-found error scoped to the discovery root.
func resolveRepoName(rootDir string, names []string, input string) (string, error) {
	name, ok, err := repoInSet(names, input)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("repo %q not found under %s", input, rootDir)
	}
	return name, nil
}

// removeEmptyParents removes now-empty parent directories of path, walking up
// until (but not including) stop. Directories that still contain files or
// subdirectories are left untouched. This cleans up the intermediate
// directories left behind when a nested (org/group) repo worktree is removed.
func removeEmptyParents(path, stop string, fsys ...trace.FS) {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	stop = filepath.Clean(stop)
	if stop == "" {
		return
	}
	prefix := stop + string(filepath.Separator)
	for dir := filepath.Dir(path); dir != stop && strings.HasPrefix(dir, prefix); dir = filepath.Dir(dir) {
		if err := f.Remove(dir); err != nil {
			return
		}
	}
}

// classifyBranchTargets inspects the branch in each target repo and sets
// t.createBranch accordingly: true if the branch does not yet exist, false if
// it exists but is not checked out elsewhere. Returns an error if the branch is
// already checked out in another worktree, which would cause a git conflict.
func classifyBranchTargets(runner git.Runner, targets []*repoTarget, branch string) error {
	for _, t := range targets {
		exists, err := runner.BranchExists(t.repoPath, branch)
		if err != nil {
			return fmt.Errorf("check branch in %s: %w", t.name, err)
		}
		if exists {
			wts, err := runner.WorktreeList(t.repoPath)
			if err != nil {
				return fmt.Errorf("list worktrees in %s: %w", t.name, err)
			}
			for _, wt := range wts {
				if wt.Branch == branch {
					return fmt.Errorf("branch %q is already checked out in %s (worktree: %s)",
						branch, t.name, wt.Path)
				}
			}
			t.createBranch = false
		} else {
			remoteExists, err := runner.RemoteBranchExists(t.repoPath, branch)
			if err != nil {
				return fmt.Errorf("check remote branch in %s: %w", t.name, err)
			}
			if remoteExists {
				// Branch exists on the remote but not locally — create a local
				// branch from the remote ref so upstream tracking is configured.
				t.createBranch = true
				t.remoteBase = "origin/" + branch
			} else {
				t.createBranch = true
			}
		}
	}
	return nil
}

// preferFreshBase picks origin/<base> as the start point for a new branch when
// the main clone's checked-out base branch is strictly behind it (so the update
// is a fast-forward) and warns when the two have diverged. An explicit --base
// always wins, and existing branches are never moved. This keeps `wtg new` and
// `wtg add` from cutting from a stale local base after a direct-push landing.
func preferFreshBase(runner git.Runner, targets []*repoTarget, explicitBase string, out io.Writer) {
	if explicitBase != "" {
		return
	}
	for _, t := range targets {
		if !t.createBranch || t.readOnly || t.symlink || t.remoteBase != "" {
			continue
		}
		branch, ahead, behind, ok, err := runner.LocalBaseStatus(t.repoPath)
		if err != nil || !ok || behind == 0 {
			continue
		}
		if out == nil {
			out = io.Discard
		}
		if ahead > 0 {
			_, _ = fmt.Fprintf(out, "%s %s: local %s and origin/%s have diverged (%d ahead, %d behind); branching from local %s\n",
				ui.SymWarn, t.name, branch, branch, ahead, behind, branch)
			continue
		}
		t.freshBase = "origin/" + branch
		_, _ = fmt.Fprintf(out, "%s %s: local %s is %d commit(s) behind origin/%s; branching from origin/%s\n",
			ui.SymWarn, t.name, branch, behind, branch, branch)
	}
}

// detectGoMods reports which targets have a go.mod in their checkout.
// Symlink targets are excluded: they point to the shared main clone and are
// not feature-branch worktrees, so including them in go.work would be incorrect.
//
// An existing worktree is checked in preference to the main clone, so a
// read-only member pinned to a commit that predates its go.mod is not listed in
// go.work, and a branch that dropped a go.mod is not kept (ADR 0024 D7). Repos
// whose worktree does not exist yet fall back to the main clone.
func detectGoMods(targets []*repoTarget) (hasGoMod []bool, anyGoMod bool) {
	hasGoMod = make([]bool, len(targets))
	for i, t := range targets {
		if t.symlink {
			continue
		}
		dir := t.repoPath
		if !t.isPromoted {
			if _, err := os.Stat(t.worktreePath); err == nil {
				dir = t.worktreePath
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			hasGoMod[i] = true
			anyGoMod = true
		}
	}
	return
}

// applyPromotedGoMods evaluates go.mod existence for promoted members: the
// go.mod that matters is the one on the target branch or base commit, not in
// the pinned checkout that is about to be replaced (ADR 0024).
func applyPromotedGoMods(runner git.Runner, branch string, targets []*repoTarget, hasGoMod []bool) (anyGoMod bool) {
	for i, t := range targets {
		if t.isPromoted {
			ref := branch
			if t.createBranch {
				ref = t.remoteBase
				if ref == "" {
					ref = t.base
				}
				if ref == "" {
					ref = "HEAD"
				}
			}
			if _, err := runner.ShowFile(t.repoPath, ref, "go.mod"); err == nil {
				hasGoMod[i] = true
			} else if _, err := os.Stat(filepath.Join(t.repoPath, "go.mod")); err == nil {
				hasGoMod[i] = true
			} else {
				hasGoMod[i] = false
			}
		}
		if hasGoMod[i] {
			anyGoMod = true
		}
	}
	return anyGoMod
}

// goWorkFallbackVersion is used when no go.mod declares a go directive.
// go.work files were introduced in Go 1.18; 1.21 is a safe modern baseline.
const goWorkFallbackVersion = "1.21"

// detectGoVersion returns the maximum go directive version found across all
// targets that have a go.mod, falling back to goWorkFallbackVersion.
func detectGoVersion(targets []*repoTarget, hasGoMod []bool) string {
	best := ""
	for i, t := range targets {
		if !hasGoMod[i] {
			continue
		}
		data, err := os.ReadFile(filepath.Join(t.repoPath, "go.mod"))
		if err != nil {
			continue
		}
		f, err := modfile.Parse("go.mod", data, nil)
		if err != nil || f.Go == nil {
			continue
		}
		if best == "" || cmpGoVersion(f.Go.Version, best) > 0 {
			best = f.Go.Version
		}
	}
	if best == "" {
		return goWorkFallbackVersion
	}
	return best
}

// cmpGoVersion compares two go directive version strings (e.g. "1.21", "1.22.1").
// Returns a positive value if a > b, negative if a < b, zero if equal.
func cmpGoVersion(a, b string) int {
	aParts := strings.SplitN(a, ".", 3)
	bParts := strings.SplitN(b, ".", 3)
	for len(aParts) < 3 {
		aParts = append(aParts, "0")
	}
	for len(bParts) < 3 {
		bParts = append(bParts, "0")
	}
	for i := range 3 {
		an, _ := strconv.Atoi(aParts[i])
		bn, _ := strconv.Atoi(bParts[i])
		if an != bn {
			return an - bn
		}
	}
	return 0
}

// worktreeStep returns a saga.Step that creates a linked worktree and undoes it
// on rollback (also deleting the branch if it was newly created).
func worktreeStep(runner git.Runner, t *repoTarget, branch, base string, fsys ...trace.FS) saga.Step {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	return saga.Step{
		Name: fmt.Sprintf("create worktree %s", t.name),
		Do: func(ctx context.Context) error {
			parentDir := filepath.Dir(t.worktreePath)
			if err := f.MkdirAll(parentDir, 0o750); err != nil {
				return fmt.Errorf("create parent dir: %w", err)
			}
			effectiveBase := base
			if t.remoteBase != "" {
				effectiveBase = t.remoteBase
			} else if t.freshBase != "" {
				effectiveBase = t.freshBase
			}
			if err := runner.WorktreeAdd(t.repoPath, t.worktreePath, branch, effectiveBase, t.createBranch); err != nil {
				// Clean up the dir we just created; ignore error (may not be empty
				// if another worktree in the same space already populated it).
				_ = f.Remove(parentDir)
				return err
			}
			return nil
		},
		Undo: func(ctx context.Context) error {
			removeErr := runner.WorktreeRemove(t.repoPath, t.worktreePath, true)
			// Clean up the parent dir created by MkdirAll; f.Remove is a no-op
			// if the dir is non-empty or does not exist.
			_ = f.Remove(filepath.Dir(t.worktreePath))
			if removeErr != nil {
				return removeErr
			}
			if t.createBranch {
				return runner.BranchDelete(t.repoPath, branch, true)
			}
			return nil
		},
	}
}

// symlinkStep returns a saga.Step that creates a symlink from worktreePath to
// repoPath and removes it on rollback.
func symlinkStep(t *repoTarget, fsys ...trace.FS) saga.Step {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	return saga.Step{
		Name: fmt.Sprintf("create symlink %s", t.name),
		Do: func(ctx context.Context) error {
			parentDir := filepath.Dir(t.worktreePath)
			if err := f.MkdirAll(parentDir, 0o750); err != nil {
				return fmt.Errorf("create parent dir: %w", err)
			}
			return f.Symlink(t.repoPath, t.worktreePath)
		},
		Undo: func(ctx context.Context) error {
			if err := f.Remove(t.worktreePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			_ = f.Remove(filepath.Dir(t.worktreePath))
			return nil
		},
	}
}

// copyFileStep returns a saga.Step that copies src into dstDir and removes the
// copy on rollback.
func copyFileStep(src, dstDir string, fsys ...trace.FS) saga.Step {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	dst := filepath.Join(dstDir, filepath.Base(src))
	return saga.Step{
		Name: fmt.Sprintf("copy %s", filepath.Base(src)),
		Do: func(ctx context.Context) error {
			data, err := os.ReadFile(src) // #nosec G304 -- src is a user-provided path
			if err != nil {
				return fmt.Errorf("read %s: %w", src, err)
			}
			return f.WriteFile(dst, data, 0o600) // #nosec G703 -- dst is a user-provided path
		},
		Undo: func(ctx context.Context) error {
			if err := f.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		},
	}
}

// goWorkStep returns a saga.Step that writes a go.work and restores the prior
// content (or removes the file) on rollback.
func goWorkStep(goWorkPath, spacePath string, targets []*repoTarget, hasGoMod []bool, goVersion string, fsys ...trace.FS) saga.Step {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	// Capture existing content before the saga runs so undo can restore it.
	oldContent, _ := os.ReadFile(goWorkPath) // #nosec G304,G306,G703 -- path derived from workspace root; go.work needs 0644
	return saga.Step{
		Name: "write go.work",
		Do: func(ctx context.Context) error {
			return writeGoWork(goWorkPath, spacePath, targets, hasGoMod, goVersion, f)
		},
		Undo: func(ctx context.Context) error {
			if oldContent != nil {
				return f.WriteFile(goWorkPath, oldContent, 0o644) // #nosec G304,G306,G703 -- path derived from workspace root; go.work needs 0644
			}
			if err := f.Remove(goWorkPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			return nil
		},
	}
}

// writeGoWork writes a go.work file at goWorkPath with a use directive for
// each repo that has a go.mod. hasGoMod[i] corresponds to targets[i].
// goVersion is written as the go directive (e.g. "1.24").
//
// When goWorkPath already holds a parseable go.work, it is edited rather than
// rewritten (ADR 0008): only the use directives are reconciled with the
// members, and everything else (comments, replace, toolchain, godebug) is
// kept. The go directive is raised to goVersion when it is lower, never
// lowered.
func writeGoWork(goWorkPath, spacePath string, targets []*repoTarget, hasGoMod []bool, goVersion string, fsys ...trace.FS) error {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	var usePaths []string
	for i, t := range targets {
		if !hasGoMod[i] {
			continue
		}
		rel, err := filepath.Rel(spacePath, t.worktreePath)
		if err != nil {
			return fmt.Errorf("compute relative path for %s: %w", t.name, err)
		}
		usePaths = append(usePaths, "./"+filepath.ToSlash(rel))
	}
	if len(usePaths) == 0 {
		return nil
	}

	if existing, err := os.ReadFile(goWorkPath); err == nil { // #nosec G304 -- path derived from workspace root
		if data, ok := editGoWork(goWorkPath, existing, usePaths, goVersion); ok {
			return f.WriteFile(goWorkPath, data, 0o644) // #nosec G304,G306,G703 -- path derived from workspace root; go.work needs 0644
		}
	}

	var b strings.Builder
	b.WriteString("go " + goVersion + "\n\nuse (\n")
	for _, p := range usePaths {
		b.WriteString("\t" + p + "\n")
	}
	b.WriteString(")\n")

	return f.WriteFile(goWorkPath, []byte(b.String()), 0o644) // #nosec G304,G306,G703 -- path derived from workspace root; go.work needs 0644
}

// editGoWork returns existing with its use directives reconciled to usePaths
// and its go directive raised to goVersion if lower. It reports false when
// existing cannot be parsed, so the caller can fall back to a fresh file.
func editGoWork(name string, existing []byte, usePaths []string, goVersion string) ([]byte, bool) {
	wf, err := modfile.ParseWork(name, existing, nil)
	if err != nil {
		return nil, false
	}
	want := make(map[string]bool, len(usePaths))
	for _, p := range usePaths {
		want[p] = true
	}
	have := make(map[string]bool, len(wf.Use))
	var stale []string
	for _, u := range wf.Use {
		if want[u.Path] {
			have[u.Path] = true
		} else {
			stale = append(stale, u.Path)
		}
	}
	for _, p := range stale {
		if err := wf.DropUse(p); err != nil {
			return nil, false
		}
	}
	for _, p := range usePaths {
		if !have[p] {
			wf.AddNewUse(p, "")
		}
	}
	if wf.Go == nil || cmpGoVersion(goVersion, wf.Go.Version) > 0 {
		if err := wf.AddGoStmt(goVersion); err != nil {
			return nil, false
		}
	}
	wf.Cleanup()
	return modfile.Format(wf.Syntax), true
}

// buildSpaceState constructs the state.Space value to persist.
func buildSpaceState(name, spacePath, branch string, goWorkspace bool, targets []*repoTarget) *state.Space {
	sp := &state.Space{
		Name:        name,
		Path:        spacePath,
		Branch:      branch,
		CreatedAt:   time.Now(),
		GoWorkspace: goWorkspace,
	}
	for _, t := range targets {
		sp.Repos = append(sp.Repos, state.RepoEntry{
			Name:         t.name,
			RepoPath:     t.repoPath,
			WorktreePath: t.worktreePath,
			Symlink:      t.symlink,
			Base:         t.base,
			ReadOnly:     t.readOnly,
			Ref:          t.ref,
		})
	}
	return sp
}

// recordBaseBranches sets targets' recorded base branch when base names a
// remote-tracking branch of origin (ADR 0018 D1). --base accepts any
// commit-ish, so a tag, commit or local branch is a valid start point but is
// not recorded: only a branch can be rebased onto and landed into later.
func recordBaseBranches(runner git.Runner, targets []*repoTarget, base string) {
	name, ok := strings.CutPrefix(base, "origin/")
	if !ok || name == "" || name == "HEAD" {
		return
	}
	for _, t := range targets {
		if t.readOnly || t.symlink {
			continue
		}
		if _, err := runner.ResolveRef(t.repoPath, "refs/remotes/origin/"+name); err != nil {
			continue // this repo has no such branch; keep the default
		}
		t.base = name
	}
}

// deleteOne removes the worktree (or symlink) for one repo and optionally
// deletes its branch. Symlink entries are unlinked directly; branch deletion
// flags are ignored for them since symlinks have no branch context in the space.
// Read-only entries are detached worktrees with no workspace branch, so they are
// removed and reported right after the detach, exactly like symlink entries
// (ADR 0024 D7): looking up refs/heads/<space branch> would either warn falsely
// or, worse, delete a same-named branch the user did not ask to delete.
// force causes WorktreeRemove to bypass git's dirty-check (used when the user
// has already confirmed they want to proceed despite uncommitted changes).
// landedPR is "#<n>" when a merged pull request already contains this branch's
// work; the branch is then deleted by -d even though its commits are on no
// remote, because squash and rebase merges are not ancestry (ADR 0019 D12).
func deleteOne(runner git.Runner, r state.RepoEntry, branch string, deleteBranch, forceBranch, force bool, landedPR string, fsys ...trace.FS) (sym, msg string) {
	var f trace.FS = trace.NewOsFS(nil)
	if len(fsys) > 0 && fsys[0] != nil {
		f = fsys[0]
	}
	dry := isDry(runner, f)
	// done returns the success symbol and message, in plan wording under --dry-run.
	done := func(msg, planMsg string) (string, string) {
		if dry {
			return ui.SymPlan, planMsg
		}
		return ui.SymOK, msg
	}
	if r.Symlink {
		if err := f.Remove(r.WorktreePath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return ui.SymFail, fmt.Sprintf("remove symlink: %v", err)
		}
		return done("symlink removed", "would remove symlink")
	}
	// A worktree directory that was removed outside wtg cannot be removed by
	// git. When the path is gone, prune the stale worktree metadata and treat
	// the worktree as already removed; any other failure keeps the state.
	removedMsg, removedPlan := "worktree removed", "would remove worktree"
	if err := runner.WorktreeRemove(r.RepoPath, r.WorktreePath, force); err != nil {
		if _, statErr := os.Stat(r.WorktreePath); !errors.Is(statErr, fs.ErrNotExist) {
			return ui.SymFail, fmt.Sprintf("remove worktree: %v", err)
		}
		if err := runner.WorktreePrune(r.RepoPath); err != nil {
			return ui.SymFail, fmt.Sprintf("prune worktree metadata: %v", err)
		}
		removedMsg, removedPlan = "worktree already gone (metadata pruned)", "would prune worktree metadata"
	}
	if r.ReadOnly || (!deleteBranch && !forceBranch) {
		return done(removedMsg, removedPlan)
	}
	// -d means "no commit exists only on this branch" (ADR 0019 D11, Q1). git
	// branch -d judges against the upstream, which is stale after a merge-landing
	// and absent for a never-pushed branch, so the check is made here and the
	// branch is then deleted with -D.
	forceDelete := forceBranch
	localNote := ""
	if !forceBranch {
		n, err := runner.CommitsOnNoRemote(r.RepoPath, "refs/heads/"+branch)
		if err != nil {
			return ui.SymWarn, fmt.Sprintf("worktree removed, branch not deleted: cannot check for unpushed commits: %v", err)
		}
		// A merged PR puts the work upstream even when the commits are not an
		// ancestor of the branch (squash and rebase merges), which is the one
		// case CommitsOnNoRemote cannot see (ADR 0019 D12). Local integration
		// into the base branch is the equivalent escape hatch for a repository
		// with no remote at all (ADR 0034 D2 checks).
		if n > 0 && landedPR == "" {
			if baseUsed, reason, ok, checkErr := runner.CheckLocalIntegration(r.RepoPath, r.Base, "refs/heads/"+branch); checkErr == nil && ok {
				localNote = fmt.Sprintf(" (integrated into %s: %s)", baseUsed, reason)
			} else {
				remotes, remErr := runner.Remotes(r.RepoPath)
				if remErr == nil && len(remotes) == 0 {
					return ui.SymWarn, fmt.Sprintf("worktree removed, branch not deleted: %d commit(s) exist only locally (no remote configured); use -D to delete anyway", n)
				}
				return ui.SymWarn, fmt.Sprintf("worktree removed, branch not deleted: %d commit(s) exist on no remote (use -D to delete anyway)", n)
			}
		}
		forceDelete = true
	}
	if err := runner.BranchDelete(r.RepoPath, branch, forceDelete); err != nil {
		return ui.SymWarn, fmt.Sprintf("worktree removed, branch not deleted: %v", err)
	}
	msg, planMsg := removedMsg+", branch deleted"+localNote, removedPlan+" and delete branch"+localNote
	if landedPR != "" {
		msg += " (PR " + landedPR + " merged)"
		planMsg += " (PR " + landedPR + " merged)"
	}
	return done(msg, planMsg)
}
