// Package git provides the Runner interface and its system-git implementation.
package git

import (
	"errors"
	"time"
)

// WorktreeInfo describes a single git worktree.
type WorktreeInfo struct {
	Path   string
	HEAD   string // commit hash
	Branch string // empty if HEAD is detached
	Bare   bool
	Locked bool
}

// FileStatus holds the porcelain v2 XY status codes for a single file.
type FileStatus struct {
	Path     string
	Index    byte // X: staged change ('.' = clean, 'M' = modified, 'A' = added, etc.)
	Worktree byte // Y: unstaged change
}

// RepoStatus summarises the working-tree and branch state of a repository.
type RepoStatus struct {
	Branch   string
	Upstream string // empty if no upstream is configured
	Ahead    int
	Behind   int
	Files    []FileStatus
}

// ErrRepairUnsupported is returned by WorktreeRepair when the installed git
// version predates 2.29 and does not support the repair subcommand.
var ErrRepairUnsupported = errors.New("git worktree repair requires git ≥ 2.29")

// Sentinel errors returned (wrapped) by Rebase so callers can tell the
// recoverable failure modes apart from other errors; see
// docs/adr/0018-workspace-rebase.md (D2, D6).
var (
	// ErrRebaseConflict means the rebase stopped on a conflict and is still in
	// progress; the caller should run RebaseAbort.
	ErrRebaseConflict = errors.New("rebase conflict")
	// ErrAutostashConflict means the rebase completed but re-applying the
	// autostash conflicted; the changes are kept in the stash.
	ErrAutostashConflict = errors.New("autostash could not be re-applied cleanly")
	// ErrUntrackedBlocked means untracked files would be overwritten by the new
	// base; git refused to rebase and the worktree is unchanged.
	ErrUntrackedBlocked = errors.New("untracked files would be overwritten")
)

// Runner is the interface through which all git operations are performed.
// The production implementation shells out to system git; tests use a mock or a
// real git repo created with internal/git/testhelper.
type Runner interface {
	// Worktrees
	WorktreeAdd(repoPath, worktreePath, branch, base string, createBranch bool) error
	// WorktreeAddDetached creates a linked worktree with a detached HEAD at
	// ref, which is how a read-only member is checked out (ADR 0024 D1).
	WorktreeAddDetached(repoPath, worktreePath, ref string) error
	WorktreeRemove(repoPath, worktreePath string, force bool) error
	WorktreeList(repoPath string) ([]WorktreeInfo, error)
	WorktreeRepair(repoPath string, paths ...string) error // ErrRepairUnsupported on git < 2.29
	// WorktreePrune drops stale worktree metadata for worktree directories
	// that no longer exist (git worktree prune). wtg delete uses it when a
	// worktree directory was removed outside wtg.
	WorktreePrune(repoPath string) error
	// Toplevel returns the absolute path of the worktree root containing dir
	// (git rev-parse --show-toplevel). It is how "." finds the repo the current
	// directory is in (ADR 0025 D2).
	Toplevel(dir string) (string, error)
	// CheckoutDetached detaches the worktree's HEAD at ref, leaving any branch
	// it was on untouched. Used to advance a read-only member (ADR 0024 D4).
	CheckoutDetached(worktreePath, ref string) error

	// Branches
	BranchExists(repoPath, branch string) (bool, error)
	RemoteBranchExists(repoPath, branch string) (bool, error)
	BranchDelete(repoPath, branch string, force bool) error
	// BranchMerged reports whether branch is merged into HEAD.
	BranchMerged(repoPath, branch string) (bool, error)
	// CheckIntegrated reports whether branchRef is already integrated into
	// baseRef using local checks (ADR 0034 D2). On success reason names the
	// check that matched.
	CheckIntegrated(repoPath, baseRef, branchRef string) (reason string, integrated bool, err error)
	// CheckLocalIntegration reports whether branchRef's work is already in the
	// repository's local base branch, using base when given or the default
	// branch otherwise. It prefers refs/heads/<base> and falls back to
	// origin/<base>, then runs CheckIntegrated. Used by `wtg delete -d` when a
	// branch's commits exist on no remote (a local-only repository).
	CheckLocalIntegration(repoPath, base, branchRef string) (baseUsed, reason string, integrated bool, err error)
	// LocalBranches lists local branch names (git for-each-ref refs/heads).
	LocalBranches(repoPath string) ([]string, error)
	// SymbolicRef returns the ref that ref points at (git symbolic-ref).
	SymbolicRef(repoPath, ref string) (string, error)
	// IsBare reports whether repoPath is a bare repository.
	IsBare(repoPath string) (bool, error)

	// Status
	Status(repoPath string) (RepoStatus, error) // git status --porcelain=v2 --branch

	// Pending work
	// PendingWork returns the number of commits on any local branch that exist
	// on no remote, plus the number of stash entries. Both travel with a repo
	// that is moved rather than deleted, so callers treat them as advisory
	// warnings (see docs/adr/0013-repo-archive.md).
	PendingWork(repoPath string) (unpushedCommits, stashes int, err error)

	// Sync
	DefaultBranch(repoPath string) (string, error)
	Fetch(repoPath string) error
	// RemoteSetHead asks the remote for its default branch and updates
	// refs/remotes/<remote>/HEAD (git remote set-head <remote> --auto).
	RemoteSetHead(repoPath, remote string) error
	// LSRemoteHead asks the remote for its HEAD target directly
	// (git ls-remote --symref origin HEAD) and returns the branch name.
	LSRemoteHead(repoPath string) (string, error)
	FastForward(repoPath, branch string) error
	Push(repoPath, branch string) error
	// PushTo pushes branch to remoteBranch on origin as a fast-forward refspec
	// (no force). Used by `wtg land` merge strategy.
	PushTo(repoPath, branch, remoteBranch string) error
	// PushDeleteRemote deletes branch on origin (git push origin --delete). It
	// is how `wtg land --delete-remote-branch` removes a branch whose commits
	// are already on the base branch (docs/adr/0019-workspace-land.md D13).
	PushDeleteRemote(repoPath, branch string) error
	// Rebase runs "git rebase --autostash <onto>". Failures are wrapped with
	// ErrRebaseConflict, ErrAutostashConflict or ErrUntrackedBlocked when
	// they match; use errors.Is.
	Rebase(repoPath, onto string) error
	RebaseAbort(repoPath string) error
	// IsAncestor reports whether ancestor is an ancestor of (or equal to) descendant.
	IsAncestor(repoPath, ancestor, descendant string) (bool, error)
	// InProgress returns the multi-step operation under way in the worktree
	// ("rebase", "merge", "cherry-pick" or "revert"), or "" if there is none.
	InProgress(repoPath string) (string, error)
	// ShortRev resolves rev to an abbreviated commit hash.
	ShortRev(repoPath, rev string) (string, error)
	// ResolveRef resolves ref (a tag, commit, local branch, or origin/<branch>)
	// to a full commit hash. It fails when ref does not resolve.
	ResolveRef(repoPath, ref string) (string, error)
	// RevListCount counts the commits reachable from a but not from b (aOnly)
	// and those reachable from b but not from a (bOnly):
	// git rev-list --left-right --count a...b. Used for the drift check
	// (ADR 0024 D6).
	RevListCount(repoPath, a, b string) (aOnly, bOnly int, err error)
	// ShowFile returns the content of path at rev (git show <rev>:<path>).
	ShowFile(repoPath, rev, path string) ([]byte, error)
	// CommitsAhead counts commits reachable from branch but not from base.
	// Used by `wtg land` to decide whether a repo has work to publish.
	CommitsAhead(repoPath, base, branch string) (int, error)
	// LastCommitDate returns the committer date of the commit rev resolves to.
	// Used by the close-out report (ADR 0046 D2).
	LastCommitDate(repoPath, rev string) (time.Time, error)
	// CommitsOnNoRemote counts commits reachable from ref that no remote-tracking
	// ref contains (git rev-list --count <ref> --not --remotes). A non-zero
	// count means the commits exist only in this clone. Used by `wtg delete`
	// (docs/adr/0019-workspace-land.md D11).
	CommitsOnNoRemote(repoPath, ref string) (int, error)
	// LocalBaseStatus compares the branch checked out in repoPath with
	// origin/<branch>. ok is false when it is detached, the remote-tracking ref
	// does not resolve, or the check fails. ahead/behind are commit counts.
	// Used by `wtg new`/`wtg add` to start a new branch from a fresh base.
	LocalBaseStatus(repoPath string) (branch string, ahead, behind int, ok bool, err error)
	// ConfigGet reads a git config key from repoPath. found is false when
	// the key is absent (exit 1); other errors are real errors.
	ConfigGet(repoPath, key string) (value string, found bool, err error)
	// ConfigGetBool reads a boolean git config key with git's own -bool syntax
	// (git config --bool --get). found is false when the key is absent; an
	// invalid boolean value is an error.
	ConfigGetBool(repoPath, key string) (value, found bool, err error)
	// ConfigSet writes a key in the repo clone's local git config.
	ConfigSet(repoPath, key, value string) error
	// ConfigUnset removes a key from the repo clone's local git config. It is
	// a no-op when the key is not set locally.
	ConfigUnset(repoPath, key string) error

	// Info
	RemoteURL(repoPath, remote string) (string, error)
	Remotes(repoPath string) ([]string, error) // list configured remote names
}
