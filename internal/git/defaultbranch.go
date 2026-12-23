package git

import (
	"fmt"
	"strings"
)

// DefaultBranchConfigKey is the git config key that stores a clone's default
// branch, both as the cache for a detected value and as a user override
// (ADR 0040 D2).
const DefaultBranchConfigKey = "wtg.defaultBranch"

// DefaultBranchSource says where a resolved default branch came from.
type DefaultBranchSource string

const (
	// DefaultBranchOverride is a value stored in git config (wtg.defaultBranch).
	DefaultBranchOverride DefaultBranchSource = "override"
	// DefaultBranchRemote is a value read from origin/HEAD or asked of origin.
	DefaultBranchRemote DefaultBranchSource = "remote"
	// DefaultBranchLocal is a value inferred from the clone's own refs/config.
	DefaultBranchLocal DefaultBranchSource = "local"
	// DefaultBranchUnknown means no value could be resolved.
	DefaultBranchUnknown DefaultBranchSource = "unknown"
)

// DefaultBranchInfo is the result of resolving a repo's default branch.
type DefaultBranchInfo struct {
	// Branch is the resolved branch name, or "" when unknown.
	Branch string
	// Source is where Branch came from.
	Source DefaultBranchSource
	// Stored is the value found in git config before resolution (if any).
	Stored string
	// Cached is true when Stored was non-empty.
	Cached bool
	// Changed is true when resolution produced a branch different from Stored.
	Changed bool
	// Stale is true when origin/HEAD points at a branch different from Branch.
	Stale bool
	// RemoteHead is origin/HEAD's branch when Stale is true.
	RemoteHead string
}

// DefaultBranchOptions controls default-branch resolution.
type DefaultBranchOptions struct {
	// Refresh ignores a stored value and detects again, updating the cache
	// when the remote reports a branch.
	Refresh bool
	// Offline skips network queries (remote set-head and ls-remote).
	Offline bool
	// NoCache prevents writing a detected value into git config. It is used
	// by read-only discovery (ADR 0046 D6).
	NoCache bool
}

// ResolveDefaultBranch resolves repoPath's default branch in the order fixed by
// ADR 0040: stored override (wtg.defaultBranch), origin/HEAD, remote repair and
// ls-remote, then local inference. Remote-detected values are cached in local
// git config; local guesses are not. A stored value is never overwritten
// automatically unless Refresh is set.
func ResolveDefaultBranch(r Runner, repoPath string, opts DefaultBranchOptions) (DefaultBranchInfo, error) {
	stored, found, err := r.ConfigGet(repoPath, DefaultBranchConfigKey)
	if err != nil {
		return DefaultBranchInfo{}, fmt.Errorf("read default branch config: %w", err)
	}
	stored = strings.TrimSpace(stored)
	if !found {
		stored = ""
	}

	if stored != "" && !opts.Refresh {
		info := DefaultBranchInfo{
			Branch: stored,
			Source: DefaultBranchOverride,
			Stored: stored,
			Cached: true,
		}
		if head, ok := symbolicRefBranch(r, repoPath, remoteHeadRef, "refs/remotes/origin/"); ok && head != stored {
			info.Stale = true
			info.RemoteHead = head
		}
		return info, nil
	}

	branch, source, detectErr := detectDefaultBranch(r, repoPath, opts.Offline)
	if branch == "" {
		if detectErr != nil {
			return DefaultBranchInfo{}, fmt.Errorf(
				"cannot determine default branch: %w; set one with `wtg repo default-branch --set <branch>`", detectErr)
		}
		return DefaultBranchInfo{}, fmt.Errorf(
			"cannot determine default branch; set one with `wtg repo default-branch --set <branch>`")
	}

	info := DefaultBranchInfo{
		Branch:  branch,
		Source:  source,
		Stored:  stored,
		Cached:  stored != "",
		Changed: stored != "" && stored != branch,
	}
	// Cache remote-detected values. A local guess is never cached, so an
	// outage or an unusual local branch layout cannot make a guess permanent.
	if source == DefaultBranchRemote && stored != branch && !opts.NoCache {
		if err := r.ConfigSet(repoPath, DefaultBranchConfigKey, branch); err != nil {
			return DefaultBranchInfo{}, fmt.Errorf("cache default branch: %w", err)
		}
	}
	return info, nil
}

// detectDefaultBranch tries remote sources first, then local inference.
func detectDefaultBranch(r Runner, repoPath string, offline bool) (string, DefaultBranchSource, error) {
	// 1. The cached origin/HEAD symbolic ref (populated by git clone).
	if branch, ok := symbolicRefBranch(r, repoPath, remoteHeadRef, "refs/remotes/origin/"); ok {
		return branch, DefaultBranchRemote, nil
	}

	// 2. A bare repo's HEAD is its default branch.
	if bare, err := r.IsBare(repoPath); err == nil && bare {
		if branch, ok := symbolicRefBranch(r, repoPath, "HEAD", "refs/heads/"); ok {
			return branch, DefaultBranchLocal, nil
		}
	}

	remotes, remotesErr := r.Remotes(repoPath)
	hasOrigin := false
	for _, name := range remotes {
		if name == "origin" {
			hasOrigin = true
			break
		}
	}
	var remoteErr error
	if remotesErr != nil {
		remoteErr = remotesErr
	}

	if hasOrigin && !offline {
		// Ask the remote to discover and repair origin/HEAD, then read it again.
		if err := r.RemoteSetHead(repoPath, "origin"); err != nil {
			remoteErr = err
		} else if branch, ok := symbolicRefBranch(r, repoPath, remoteHeadRef, "refs/remotes/origin/"); ok {
			return branch, DefaultBranchRemote, nil
		}
		// The repair fails when the remote's default branch was never fetched;
		// ls-remote asks the remote directly without relying on a local ref.
		if branch, err := r.LSRemoteHead(repoPath); err == nil && branch != "" {
			return branch, DefaultBranchRemote, nil
		} else if err != nil && remoteErr == nil {
			remoteErr = err
		}
	}

	branch, err := inferLocalDefaultBranch(r, repoPath)
	if err != nil {
		return "", DefaultBranchUnknown, err
	}
	if branch != "" {
		return branch, DefaultBranchLocal, nil
	}
	return "", DefaultBranchUnknown, remoteErr
}

// symbolicRefBranch reads ref and returns the branch suffix when it points at
// prefix<branch>.
func symbolicRefBranch(r Runner, repoPath, ref, prefix string) (string, bool) {
	out, err := r.SymbolicRef(repoPath, ref)
	if err != nil {
		return "", false
	}
	branch, ok := strings.CutPrefix(strings.TrimSpace(out), prefix)
	if !ok || branch == "" {
		return "", false
	}
	return branch, true
}

// inferLocalDefaultBranch decides from local branches only: a single branch,
// init.defaultBranch if it exists locally, or the first existing conventional
// name. It returns "" when none applies.
func inferLocalDefaultBranch(r Runner, repoPath string) (string, error) {
	branches, err := r.LocalBranches(repoPath)
	if err != nil {
		return "", err
	}
	if len(branches) == 1 {
		return branches[0], nil
	}
	if len(branches) == 0 {
		return "", nil
	}

	set := make(map[string]bool, len(branches))
	for _, b := range branches {
		set[b] = true
	}
	if initDefault, found, err := r.ConfigGet(repoPath, "init.defaultBranch"); err == nil && found {
		if branch := strings.TrimSpace(initDefault); branch != "" && set[branch] {
			return branch, nil
		}
	}
	for _, candidate := range []string{"main", "master", "develop", "trunk"} {
		if set[candidate] {
			return candidate, nil
		}
	}
	return "", nil
}
