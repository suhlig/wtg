package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Deleting a workspace with leftover files", Ordered, func() {
	var sb *Sandbox
	var spaceDir string

	BeforeAll(func() {
		sb = NewSandbox(
			"workspace-root-leftovers",
			"Deleting a workspace with leftover files",
			"What happens when the workspace root holds files wtg did not create?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")
		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})
		sb.RunHidden(wtgBinPath, "new", "my-feature", "api")
		spaceDir = filepath.Join(sb.SpacesDir, "my-feature")
		Expect(os.WriteFile(filepath.Join(spaceDir, "notes.txt"), []byte("scratch\n"), 0o644)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(spaceDir, "empty.txt"), nil, 0o644)).To(Succeed())
		sb.Cd(spaceDir)
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("refuses non-interactively without --delete-leftovers", func() {
		res := sb.RunWtg("delete", "--yes")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("notes.txt"))
		Expect(res.OutputPlain).To(ContainSubstring("--delete-leftovers"))
		Expect(spaceDir).To(BeADirectory())
	})

	It("deletes the workspace and leftovers with --delete-leftovers", func() {
		res := sb.RunWtg("delete", "--delete-leftovers")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("Deleting workspace root"))
		Expect(spaceDir).NotTo(BeADirectory())
	})
})
