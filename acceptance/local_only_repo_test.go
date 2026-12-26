package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Status shows remote and pushed state", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"local-only-repo",
			"Status shows remote and pushed state",
			"One repo in the space has no remote; will landing work?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")

		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})

		// A repo that exists only on this machine: no remote configured.
		notes := filepath.Join(sb.DiscoveryDir, "notes")
		Expect(os.MkdirAll(notes, 0755)).To(Succeed())
		sb.runGit(notes, "init", "-b", "main")
		Expect(os.WriteFile(filepath.Join(notes, "notes.md"), []byte("# notes\n"), 0644)).To(Succeed())
		sb.runGit(notes, "add", "notes.md")
		sb.runGit(notes, "commit", "-m", "initial commit")

		sb.RunHidden(wtgBinPath, "new", "my-feature", "api", "notes")

		spaceDir := filepath.Join(sb.SpacesDir, "my-feature")
		sb.Cd(spaceDir)
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("marks the repo without a remote and the never-pushed branch", func() {
		res := sb.RunWtg("status", "my-feature")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("no remote"))
		Expect(res.OutputPlain).To(ContainSubstring("not pushed"))
		Expect(res.OutputPlain).NotTo(ContainSubstring("(local)"))
	})

	It("reports remote_state in JSON", func() {
		res := sb.RunWtg("status", "my-feature", "--format=json")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring(`"remote_state": "none"`))
		Expect(res.OutputPlain).To(ContainSubstring(`"remote_state": "unpushed"`))
	})
})
