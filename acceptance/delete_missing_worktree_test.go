package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Deleting a workspace with a missing worktree", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"delete-missing-worktree",
			"Deleting a workspace with a missing worktree",
			"A worktree directory is already gone; can the workspace still be cleaned up?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")

		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})

		sb.RunHidden(wtgBinPath, "new", "my-feature", "api")

		// Simulate an external removal that also cleared the worktree
		// registration: git then refuses "worktree remove" with exit 128, and
		// wtg must prune the leftovers itself and continue.
		worktree := filepath.Join(sb.SpacesDir, "my-feature", "api")
		Expect(os.RemoveAll(worktree)).To(Succeed())
		sb.RunHidden("git", "-C", filepath.Join(sb.DiscoveryDir, "api"), "worktree", "prune")

		spaceDir := filepath.Join(sb.SpacesDir, "my-feature")
		sb.Cd(spaceDir)
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("deletes the workspace and prunes the stale worktree metadata", func() {
		res := sb.RunWtg("delete", "--yes")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("worktree directory is missing"))
		Expect(res.OutputPlain).To(ContainSubstring("worktree already gone (metadata pruned)"))
		_, err := os.Stat(filepath.Join(sb.SpacesDir, "my-feature"))
		Expect(err).To(MatchError(os.ErrNotExist))
	})
})
