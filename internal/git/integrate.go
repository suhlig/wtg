package git

import (
	"fmt"
	"strings"
)

// CheckIntegrated reports whether branchRef's work is already in baseRef,
// using the six local checks of ADR 0034 D2 in order. The returned reason
// names the matching check; when none matches, integrated is false and reason
// says the branch has changes not in base.
func (r *SystemRunner) CheckIntegrated(repoPath, baseRef, branchRef string) (string, bool, error) {
	base, err := r.ResolveRef(repoPath, baseRef)
	if err != nil {
		return "", false, fmt.Errorf("resolve base %s: %w", baseRef, err)
	}
	branch, err := r.ResolveRef(repoPath, branchRef)
	if err != nil {
		return "", false, fmt.Errorf("resolve branch %s: %w", branchRef, err)
	}

	// 1. The branch tip equals the base tip.
	if branch == base {
		return "branch tip equals base tip", true, nil
	}

	// 2. The branch is an ancestor of the base.
	ancestor, err := r.IsAncestor(repoPath, branchRef, baseRef)
	if err != nil {
		return "", false, err
	}
	if ancestor {
		return "branch is an ancestor of base", true, nil
	}

	// 3. The three-dot diff base...branch is empty.
	empty, err := r.diffEmpty(repoPath, baseRef, branchRef)
	if err != nil {
		return "", false, err
	}
	if empty {
		return "three-dot diff is empty", true, nil
	}

	baseTree, err := r.treeID(repoPath, baseRef)
	if err != nil {
		return "", false, err
	}
	branchTree, err := r.treeID(repoPath, branchRef)
	if err != nil {
		return "", false, err
	}

	// 4. The branch tree equals the base tree.
	if branchTree == baseTree {
		return "branch tree equals base tree", true, nil
	}

	// 5. A simulated merge produces the base tree.
	mergeTree, clean, err := r.mergeTree(repoPath, baseRef, branchRef)
	if err != nil {
		return "", false, err
	}
	if clean && mergeTree == baseTree {
		return "simulated merge produces base tree", true, nil
	}

	// 6. The branch's whole diff matches one commit on the base by patch-id
	// (covers a squash merge after the base advanced).
	match, err := r.patchMatchesBaseCommit(repoPath, baseRef, branchRef)
	if err != nil {
		return "", false, err
	}
	if match {
		return "patch-id matches a base commit", true, nil
	}

	return "changes not in base", false, nil
}

// CheckLocalIntegration reports whether branchRef's work is already in the
// repository's local base branch. base may be empty, in which case the repo's
// default branch is used. The local branch ref is preferred and
// origin/<base> is the fallback. A base that cannot be resolved or determined
// is reported as not integrated, never as an error, so callers keep the
// branch conservatively.
func (r *SystemRunner) CheckLocalIntegration(repoPath, base, branchRef string) (baseUsed, reason string, integrated bool, err error) {
	if base == "" {
		base, err = r.DefaultBranch(repoPath)
		if err != nil {
			return "", "", false, nil
		}
	}
	candidates := []string{"refs/heads/" + base, "refs/remotes/origin/" + base}
	var lastReason string
	resolved := false
	for _, ref := range candidates {
		if _, resolveErr := r.ResolveRef(repoPath, ref); resolveErr != nil {
			continue
		}
		resolved = true
		r, ok, checkErr := r.CheckIntegrated(repoPath, ref, branchRef)
		if checkErr != nil {
			return base, "", false, checkErr
		}
		if ok {
			return base, r, true, nil
		}
		if lastReason == "" {
			lastReason = r
		}
	}
	if !resolved {
		return "", "", false, nil
	}
	return base, lastReason, false, nil
}

func (r *SystemRunner) diffEmpty(repoPath, a, b string) (bool, error) {
	_, err := r.run(repoPath, "diff", "--quiet", a+"..."+b)
	if err == nil {
		return true, nil
	}
	if exitCode(err) == 1 {
		return false, nil
	}
	return false, err
}

func (r *SystemRunner) treeID(repoPath, ref string) (string, error) {
	return r.run(repoPath, "rev-parse", "--verify", ref+"^{tree}")
}

func (r *SystemRunner) mergeTree(repoPath, baseRef, branchRef string) (tree string, clean bool, err error) {
	out, err := r.run(repoPath, "merge-tree", "--write-tree", baseRef, branchRef)
	if err != nil {
		if exitCode(err) == 1 {
			return "", false, nil // conflict: not a clean merge
		}
		return "", false, err
	}
	line, _, _ := strings.Cut(out, "\n")
	tree = strings.TrimSpace(line)
	if tree == "" {
		return "", false, fmt.Errorf("merge-tree produced no tree for %s and %s", baseRef, branchRef)
	}
	return tree, true, nil
}

func (r *SystemRunner) patchMatchesBaseCommit(repoPath, baseRef, branchRef string) (bool, error) {
	mergeBase, err := r.run(repoPath, "merge-base", baseRef, branchRef)
	if err != nil {
		return false, err
	}
	branchDiff, err := r.run(repoPath, "diff", mergeBase, branchRef)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(branchDiff) == "" {
		return false, nil
	}
	branchPatch, err := r.patchID(repoPath, branchDiff)
	if err != nil {
		return false, err
	}
	if branchPatch == "" {
		return false, nil
	}

	commitsOut, err := r.run(repoPath, "rev-list", mergeBase+".."+baseRef)
	if err != nil {
		return false, err
	}
	for commit := range strings.FieldsSeq(commitsOut) {
		diffOut, err := r.run(repoPath, "show", "--format=", "--patch", "--no-color", commit)
		if err != nil {
			return false, err
		}
		if strings.TrimSpace(diffOut) == "" {
			continue
		}
		patch, err := r.patchID(repoPath, diffOut)
		if err != nil {
			return false, err
		}
		if patch != "" && patch == branchPatch {
			return true, nil
		}
	}
	return false, nil
}

func (r *SystemRunner) patchID(repoPath, diff string) (string, error) {
	out, err := r.runWithInput(repoPath, diff+"\n", "patch-id", "--stable")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}
