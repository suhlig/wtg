package cmd

import (
	"fmt"
	"time"

	"github.com/suhlig/wtg/internal/git"
)

// testRunner is a configurable mock of git.Runner for command unit tests.
// Only set the function fields your test actually needs; unset fields panic
// with a descriptive message if called unexpectedly.
type testRunner struct {
	worktreeAddFn           func(repoPath, worktreePath, branch, base string, createBranch bool) error
	worktreeAddDetachedFn   func(repoPath, worktreePath, ref string) error
	worktreeRemoveFn        func(repoPath, worktreePath string, force bool) error
	worktreePruneFn         func(repoPath string) error
	worktreeListFn          func(repoPath string) ([]git.WorktreeInfo, error)
	worktreeRepairFn        func(repoPath string, paths ...string) error
	toplevelFn              func(dir string) (string, error)
	checkoutDetachedFn      func(worktreePath, ref string) error
	branchExistsFn          func(repoPath, branch string) (bool, error)
	remoteBranchExistsFn    func(repoPath, branch string) (bool, error)
	branchDeleteFn          func(repoPath, branch string, force bool) error
	branchMergedFn          func(repoPath, branch string) (bool, error)
	statusFn                func(repoPath string) (git.RepoStatus, error)
	defaultBranchFn         func(repoPath string) (string, error)
	defaultBranchReadOnlyFn func(repoPath string) (string, error)
	fetchFn                 func(repoPath string) error
	fastForwardFn           func(repoPath, branch string) error
	pushFn                  func(repoPath, branch string) error
	pushToFn                func(repoPath, branch, remoteBranch string) error
	pushDeleteRemoteFn      func(repoPath, branch string) error
	rebaseFn                func(repoPath, onto string) error
	rebaseAbortFn           func(repoPath string) error
	isAncestorFn            func(repoPath, ancestor, descendant string) (bool, error)
	inProgressFn            func(repoPath string) (string, error)
	shortRevFn              func(repoPath, rev string) (string, error)
	resolveRefFn            func(repoPath, ref string) (string, error)
	revListCountFn          func(repoPath, a, b string) (int, int, error)
	showFileFn              func(repoPath, rev, path string) ([]byte, error)
	remoteURLFn             func(repoPath, remote string) (string, error)
	remotesListFn           func(repoPath string) ([]string, error)
	pendingWorkFn           func(repoPath string) (int, int, error)
	commitsAheadFn          func(repoPath, base, branch string) (int, error)
	lastCommitDateFn        func(repoPath, rev string) (time.Time, error)
	commitsOnNoRemoteFn     func(repoPath, ref string) (int, error)
	localBaseStatusFn       func(repoPath string) (string, int, int, bool, error)
	checkLocalIntegrateFn   func(repoPath, base, branchRef string) (string, string, bool, error)
	configGetFn             func(repoPath, key string) (string, bool, error)
	configGetBoolFn         func(repoPath, key string) (bool, bool, error)
	configSetFn             func(repoPath, key, value string) error
	configUnsetFn           func(repoPath, key string) error
	localBranchesFn         func(repoPath string) ([]string, error)
	symbolicRefFn           func(repoPath, ref string) (string, error)
	isBareFn                func(repoPath string) (bool, error)
	checkIntegratedFn       func(repoPath, baseRef, branchRef string) (string, bool, error)
	remoteSetHeadFn         func(repoPath, remote string) error
	lsRemoteHeadFn          func(repoPath string) (string, error)
}

func (r *testRunner) WorktreeAdd(repoPath, worktreePath, branch, base string, createBranch bool) error {
	if r.worktreeAddFn == nil {
		panic(fmt.Sprintf("unexpected WorktreeAdd(%q, %q, %q, %q, %v)", repoPath, worktreePath, branch, base, createBranch))
	}
	return r.worktreeAddFn(repoPath, worktreePath, branch, base, createBranch)
}

func (r *testRunner) WorktreeRemove(repoPath, worktreePath string, force bool) error {
	if r.worktreeRemoveFn == nil {
		panic(fmt.Sprintf("unexpected WorktreeRemove(%q, %q, %v)", repoPath, worktreePath, force))
	}
	return r.worktreeRemoveFn(repoPath, worktreePath, force)
}

func (r *testRunner) WorktreePrune(repoPath string) error {
	if r.worktreePruneFn == nil {
		panic(fmt.Sprintf("unexpected WorktreePrune(%q)", repoPath))
	}
	return r.worktreePruneFn(repoPath)
}

func (r *testRunner) WorktreeAddDetached(repoPath, worktreePath, ref string) error {
	if r.worktreeAddDetachedFn == nil {
		panic(fmt.Sprintf("unexpected WorktreeAddDetached(%q, %q, %q)", repoPath, worktreePath, ref))
	}
	return r.worktreeAddDetachedFn(repoPath, worktreePath, ref)
}

func (r *testRunner) Toplevel(dir string) (string, error) {
	if r.toplevelFn == nil {
		panic(fmt.Sprintf("unexpected Toplevel(%q)", dir))
	}
	return r.toplevelFn(dir)
}

func (r *testRunner) CheckoutDetached(worktreePath, ref string) error {
	if r.checkoutDetachedFn == nil {
		panic(fmt.Sprintf("unexpected CheckoutDetached(%q, %q)", worktreePath, ref))
	}
	return r.checkoutDetachedFn(worktreePath, ref)
}

func (r *testRunner) WorktreeList(repoPath string) ([]git.WorktreeInfo, error) {
	if r.worktreeListFn == nil {
		panic(fmt.Sprintf("unexpected WorktreeList(%q)", repoPath))
	}
	return r.worktreeListFn(repoPath)
}

func (r *testRunner) WorktreeRepair(repoPath string, paths ...string) error {
	if r.worktreeRepairFn == nil {
		panic(fmt.Sprintf("unexpected WorktreeRepair(%q, %v)", repoPath, paths))
	}
	return r.worktreeRepairFn(repoPath, paths...)
}

func (r *testRunner) BranchExists(repoPath, branch string) (bool, error) {
	if r.branchExistsFn == nil {
		return true, nil
	}
	return r.branchExistsFn(repoPath, branch)
}

func (r *testRunner) RemoteBranchExists(repoPath, branch string) (bool, error) {
	if r.remoteBranchExistsFn == nil {
		return false, nil
	}
	return r.remoteBranchExistsFn(repoPath, branch)
}

func (r *testRunner) BranchDelete(repoPath, branch string, force bool) error {
	if r.branchDeleteFn == nil {
		panic(fmt.Sprintf("unexpected BranchDelete(%q, %q, %v)", repoPath, branch, force))
	}
	return r.branchDeleteFn(repoPath, branch, force)
}

func (r *testRunner) BranchMerged(repoPath, branch string) (bool, error) {
	if r.branchMergedFn == nil {
		panic(fmt.Sprintf("unexpected BranchMerged(%q, %q)", repoPath, branch))
	}
	return r.branchMergedFn(repoPath, branch)
}

func (r *testRunner) CheckIntegrated(repoPath, baseRef, branchRef string) (string, bool, error) {
	if r.checkIntegratedFn == nil {
		return "", false, fmt.Errorf("unexpected CheckIntegrated(%q, %q, %q)", repoPath, baseRef, branchRef)
	}
	return r.checkIntegratedFn(repoPath, baseRef, branchRef)
}

func (r *testRunner) Status(repoPath string) (git.RepoStatus, error) {
	if r.statusFn == nil {
		panic(fmt.Sprintf("unexpected Status(%q)", repoPath))
	}
	return r.statusFn(repoPath)
}

func (r *testRunner) DefaultBranch(repoPath string) (string, error) {
	if r.defaultBranchFn == nil {
		panic(fmt.Sprintf("unexpected DefaultBranch(%q)", repoPath))
	}
	return r.defaultBranchFn(repoPath)
}

func (r *testRunner) DefaultBranchReadOnly(repoPath string) (string, error) {
	if r.defaultBranchReadOnlyFn != nil {
		return r.defaultBranchReadOnlyFn(repoPath)
	}
	if r.defaultBranchFn != nil {
		return r.defaultBranchFn(repoPath)
	}
	return "", fmt.Errorf("unexpected DefaultBranchReadOnly(%q)", repoPath)
}

func (r *testRunner) Fetch(repoPath string) error {
	if r.fetchFn == nil {
		panic(fmt.Sprintf("unexpected Fetch(%q)", repoPath))
	}
	return r.fetchFn(repoPath)
}

func (r *testRunner) FastForward(repoPath, branch string) error {
	if r.fastForwardFn == nil {
		panic(fmt.Sprintf("unexpected FastForward(%q, %q)", repoPath, branch))
	}
	return r.fastForwardFn(repoPath, branch)
}

func (r *testRunner) Push(repoPath, branch string) error {
	if r.pushFn == nil {
		panic(fmt.Sprintf("unexpected Push(%q, %q)", repoPath, branch))
	}
	return r.pushFn(repoPath, branch)
}

func (r *testRunner) PushTo(repoPath, branch, remoteBranch string) error {
	if r.pushToFn == nil {
		panic(fmt.Sprintf("unexpected PushTo(%q, %q, %q)", repoPath, branch, remoteBranch))
	}
	return r.pushToFn(repoPath, branch, remoteBranch)
}

func (r *testRunner) PushDeleteRemote(repoPath, branch string) error {
	if r.pushDeleteRemoteFn == nil {
		panic(fmt.Sprintf("unexpected PushDeleteRemote(%q, %q)", repoPath, branch))
	}
	return r.pushDeleteRemoteFn(repoPath, branch)
}

func (r *testRunner) Rebase(repoPath, onto string) error {
	if r.rebaseFn == nil {
		panic(fmt.Sprintf("unexpected Rebase(%q, %q)", repoPath, onto))
	}
	return r.rebaseFn(repoPath, onto)
}

func (r *testRunner) RebaseAbort(repoPath string) error {
	if r.rebaseAbortFn == nil {
		panic(fmt.Sprintf("unexpected RebaseAbort(%q)", repoPath))
	}
	return r.rebaseAbortFn(repoPath)
}

func (r *testRunner) IsAncestor(repoPath, ancestor, descendant string) (bool, error) {
	if r.isAncestorFn == nil {
		panic(fmt.Sprintf("unexpected IsAncestor(%q, %q, %q)", repoPath, ancestor, descendant))
	}
	return r.isAncestorFn(repoPath, ancestor, descendant)
}

func (r *testRunner) InProgress(repoPath string) (string, error) {
	if r.inProgressFn == nil {
		return "", nil // default: nothing in progress
	}
	return r.inProgressFn(repoPath)
}

func (r *testRunner) ShortRev(repoPath, rev string) (string, error) {
	if r.shortRevFn == nil {
		return "a1b2c3d", nil
	}
	return r.shortRevFn(repoPath, rev)
}

func (r *testRunner) ResolveRef(repoPath, ref string) (string, error) {
	if r.resolveRefFn == nil {
		return "", fmt.Errorf("unexpected ResolveRef(%q, %q)", repoPath, ref)
	}
	return r.resolveRefFn(repoPath, ref)
}

func (r *testRunner) RevListCount(repoPath, a, b string) (int, int, error) {
	if r.revListCountFn == nil {
		panic(fmt.Sprintf("unexpected RevListCount(%q, %q, %q)", repoPath, a, b))
	}
	return r.revListCountFn(repoPath, a, b)
}

func (r *testRunner) ShowFile(repoPath, rev, path string) ([]byte, error) {
	if r.showFileFn == nil {
		return nil, fmt.Errorf("unexpected ShowFile(%q, %q, %q)", repoPath, rev, path)
	}
	return r.showFileFn(repoPath, rev, path)
}

func (r *testRunner) RemoteURL(repoPath, remote string) (string, error) {
	if r.remoteURLFn == nil {
		return "", fmt.Errorf("unexpected RemoteURL(%q, %q)", repoPath, remote)
	}
	return r.remoteURLFn(repoPath, remote)
}

func (r *testRunner) Remotes(repoPath string) ([]string, error) {
	if r.remotesListFn == nil {
		return []string{"origin"}, nil // default: has a remote, so nothing is skipped
	}
	return r.remotesListFn(repoPath)
}

func (r *testRunner) PendingWork(repoPath string) (int, int, error) {
	if r.pendingWorkFn == nil {
		return 0, 0, nil // default: nothing pending
	}
	return r.pendingWorkFn(repoPath)
}

func (r *testRunner) CommitsAhead(repoPath, base, branch string) (int, error) {
	if r.commitsAheadFn == nil {
		return 0, nil
	}
	return r.commitsAheadFn(repoPath, base, branch)
}

func (r *testRunner) LastCommitDate(repoPath, rev string) (time.Time, error) {
	if r.lastCommitDateFn == nil {
		return time.Time{}, nil
	}
	return r.lastCommitDateFn(repoPath, rev)
}

func (r *testRunner) CommitsOnNoRemote(repoPath, ref string) (int, error) {
	if r.commitsOnNoRemoteFn == nil {
		return 0, nil // default: everything is on a remote
	}
	return r.commitsOnNoRemoteFn(repoPath, ref)
}

func (r *testRunner) ConfigGet(repoPath, key string) (string, bool, error) {
	if r.configGetFn == nil {
		return "", false, nil // default: key not set
	}
	return r.configGetFn(repoPath, key)
}

func (r *testRunner) ConfigGetBool(repoPath, key string) (bool, bool, error) {
	if r.configGetBoolFn == nil {
		return false, false, nil // default: key not set
	}
	return r.configGetBoolFn(repoPath, key)
}

func (r *testRunner) LocalBaseStatus(repoPath string) (string, int, int, bool, error) {
	if r.localBaseStatusFn == nil {
		return "", 0, 0, false, nil // default: no comparison
	}
	return r.localBaseStatusFn(repoPath)
}

func (r *testRunner) CheckLocalIntegration(repoPath, base, branchRef string) (string, string, bool, error) {
	if r.checkLocalIntegrateFn == nil {
		return "", "", false, nil // default: not integrated
	}
	return r.checkLocalIntegrateFn(repoPath, base, branchRef)
}

func (r *testRunner) ConfigSet(repoPath, key, value string) error {
	if r.configSetFn == nil {
		return nil
	}
	return r.configSetFn(repoPath, key, value)
}

func (r *testRunner) ConfigUnset(repoPath, key string) error {
	if r.configUnsetFn == nil {
		return nil
	}
	return r.configUnsetFn(repoPath, key)
}

func (r *testRunner) LocalBranches(repoPath string) ([]string, error) {
	if r.localBranchesFn == nil {
		return nil, nil
	}
	return r.localBranchesFn(repoPath)
}

func (r *testRunner) SymbolicRef(repoPath, ref string) (string, error) {
	if r.symbolicRefFn == nil {
		return "", fmt.Errorf("unexpected SymbolicRef(%q, %q)", repoPath, ref)
	}
	return r.symbolicRefFn(repoPath, ref)
}

func (r *testRunner) IsBare(repoPath string) (bool, error) {
	if r.isBareFn == nil {
		return false, nil
	}
	return r.isBareFn(repoPath)
}

func (r *testRunner) RemoteSetHead(repoPath, remote string) error {
	if r.remoteSetHeadFn == nil {
		return nil
	}
	return r.remoteSetHeadFn(repoPath, remote)
}

func (r *testRunner) LSRemoteHead(repoPath string) (string, error) {
	if r.lsRemoteHeadFn == nil {
		return "", fmt.Errorf("unexpected LSRemoteHead(%q)", repoPath)
	}
	return r.lsRemoteHeadFn(repoPath)
}
