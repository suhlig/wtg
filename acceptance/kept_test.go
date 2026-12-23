package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Kept branches after deleting a workspace", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"kept-branches",
			"Keeping track of stranded branches",
			"What happens to a local branch whose work is neither in main nor on a remote?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")
		repoPath, _ := sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})
		sb.RunHidden(wtgBinPath, "new", "my-feature", "api")

		// A local branch in the workspace repository that is never pushed and
		// not integrated into origin/main.
		sb.RunHidden("git", "-C", repoPath, "checkout", "-b", "stranded")
		Expect(os.WriteFile(filepath.Join(repoPath, "stranded.txt"), []byte("work\n"), 0o644)).To(Succeed())
		sb.RunHidden("git", "-C", repoPath, "add", "stranded.txt")
		sb.RunHidden("git", "-C", repoPath, "commit", "-m", "stranded work")
		sb.RunHidden("git", "-C", repoPath, "checkout", "main")
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("reports and records the kept branch when deleting the workspace", func() {
		res := sb.RunWtg("delete", "my-feature", "--yes")
		Expect(res.ExitCode).To(Equal(0), res.OutputPlain)
		Expect(res.OutputPlain).To(ContainSubstring("Close-out: 1 branch not integrated and not on any remote"))
		Expect(res.OutputPlain).To(ContainSubstring("stranded"))
		Expect(res.OutputPlain).To(ContainSubstring("git push -u origin stranded"))
		Expect(res.OutputPlain).To(ContainSubstring("recorded 1 kept branch(es)"))
	})

	It("lists the kept branch", func() {
		res := sb.RunWtg("kept", "list")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("stranded"))
		Expect(res.OutputPlain).To(ContainSubstring("unmerged, unpushed"))
	})

	It("forgets the reminder without touching the branch", func() {
		res := sb.RunWtg("kept", "forget", "api", "stranded")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("forgot api stranded"))

		res = sb.RunWtg("kept", "list")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("No kept branches."))
	})
})
