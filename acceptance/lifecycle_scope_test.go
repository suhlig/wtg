package acceptance

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Prune requires an explicit scope", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"prune-scope",
			"Prune requires an explicit scope",
			"Which workspaces may a cleanup touch?",
			wtgBinPath,
			fakeGHBinPath,
		)
		sb.RunHidden(wtgBinPath, "config", "init")
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("refuses an unscoped prune", func() {
		res := sb.RunWtg("prune")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("--all"))
	})

	It("refuses to lower the age guard without --any-age", func() {
		res := sb.RunWtg("prune", "--all", "--min-age", "0")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("--any-age"))
	})

	It("accepts --all with --any-age", func() {
		res := sb.RunWtg("prune", "--all", "--any-age", "--dry-run")
		Expect(res.ExitCode).To(Equal(0))
	})
})

var _ = Describe("Landing a workspace with a local-only repo", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"land-local-only",
			"Landing a workspace with a local-only repo",
			"What happens when one repo has no remote?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")

		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})

		notes := filepath.Join(sb.DiscoveryDir, "notes")
		Expect(os.MkdirAll(notes, 0755)).To(Succeed())
		sb.runGit(notes, "init", "-b", "main")
		Expect(os.WriteFile(filepath.Join(notes, "notes.md"), []byte("# notes\n"), 0644)).To(Succeed())
		sb.runGit(notes, "add", "notes.md")
		sb.runGit(notes, "commit", "-m", "initial commit")

		sb.RunHidden(wtgBinPath, "new", "my-feature", "api", "notes")

		apiWorktree := filepath.Join(sb.SpacesDir, "my-feature", "api")
		Expect(os.WriteFile(filepath.Join(apiWorktree, "api.go"), []byte("package api\n\nfunc Hello() string { return \"world\" }\n"), 0644)).To(Succeed())
		sb.runGit(apiWorktree, "add", "api.go")
		sb.runGit(apiWorktree, "commit", "-m", "implement Hello")

		notesWorktree := filepath.Join(sb.SpacesDir, "my-feature", "notes")
		Expect(os.WriteFile(filepath.Join(notesWorktree, "more.md"), []byte("more notes\n"), 0644)).To(Succeed())
		sb.runGit(notesWorktree, "add", "more.md")
		sb.runGit(notesWorktree, "commit", "-m", "add more notes")

		sb.Cd(filepath.Join(sb.SpacesDir, "my-feature"))
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("reports the local-only repo in dry run", func() {
		res := sb.RunWtg("land", "--strategy", "merge", "--dry-run")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("would push my-feature to origin/main"))
		Expect(res.OutputPlain).To(ContainSubstring("no remote configured; wtg land cannot publish it"))
	})

	It("lands the remote-backed repo and names the local-only one", func() {
		res := sb.RunWtg("land", "--strategy", "merge")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("landed (merge)"))
		Expect(res.OutputPlain).To(ContainSubstring("no remote configured; wtg land cannot publish it"))
	})
})

var _ = Describe("Landing removes the workspace when wtg.landDelete is set", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"land-delete-config",
			"Landing removes the workspace when wtg.landDelete is set",
			"Can plain wtg land clean up a disposable workspace?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")
		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})
		sb.RunHidden("git", "config", "--global", "wtg.landDelete", "true")
		sb.RunHidden(wtgBinPath, "new", "my-feature", "api")

		apiWorktree := filepath.Join(sb.SpacesDir, "my-feature", "api")
		Expect(os.WriteFile(filepath.Join(apiWorktree, "api.go"), []byte("package api\n\nfunc Hello() string { return \"world\" }\n"), 0644)).To(Succeed())
		sb.runGit(apiWorktree, "add", "api.go")
		sb.runGit(apiWorktree, "commit", "-m", "implement Hello")

		sb.Cd(filepath.Join(sb.SpacesDir, "my-feature"))
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("publishes and removes the workspace", func() {
		res := sb.RunWtg("land", "--strategy", "merge")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("landed (merge)"))
		Expect(res.OutputPlain).To(ContainSubstring("worktree removed"))
		Expect(filepath.Join(sb.SpacesDir, "my-feature")).NotTo(BeADirectory())
	})
})

var _ = Describe("Starting a new workspace from a fresh base", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"fresh-base",
			"Starting a new workspace from a fresh base",
			"Why did wtg branch from origin/main?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")
		sb.InitRepo("api", map[string]string{
			"go.mod": "module example.com/api\n\ngo 1.22\n",
			"api.go": "package api\n",
		})
		sb.RunHidden(wtgBinPath, "new", "first", "api")

		apiWorktree := filepath.Join(sb.SpacesDir, "first", "api")
		Expect(os.WriteFile(filepath.Join(apiWorktree, "main-update.txt"), []byte("advanced main\n"), 0644)).To(Succeed())
		sb.runGit(apiWorktree, "add", "main-update.txt")
		sb.runGit(apiWorktree, "commit", "-m", "advance main")
		// Direct-push landing: origin/main advances while the main clone's local
		// main branch stays at the old commit.
		sb.runGit(apiWorktree, "push", "origin", "first:main")

		sb.Cd(sb.HomeDir)
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("warns and branches from origin/main", func() {
		res := sb.RunWtg("new", "second", "api")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("behind origin/main"))
		Expect(res.OutputPlain).To(ContainSubstring("branching from origin/main"))
		secondWorktree := filepath.Join(sb.SpacesDir, "second", "api")
		Expect(filepath.Join(secondWorktree, "main-update.txt")).To(BeARegularFile())
	})
})

var _ = Describe("Deleting a local-only branch merged into main", Ordered, func() {
	var sb *Sandbox

	BeforeAll(func() {
		sb = NewSandbox(
			"delete-local-merged",
			"Deleting a local-only branch merged into main",
			"What happens with -d when the repo has no remote?",
			wtgBinPath,
			fakeGHBinPath,
		)

		sb.RunHidden(wtgBinPath, "config", "init")

		notes := filepath.Join(sb.DiscoveryDir, "notes")
		Expect(os.MkdirAll(notes, 0755)).To(Succeed())
		sb.runGit(notes, "init", "-b", "main")
		Expect(os.WriteFile(filepath.Join(notes, "notes.md"), []byte("# notes\n"), 0644)).To(Succeed())
		sb.runGit(notes, "add", "notes.md")
		sb.runGit(notes, "commit", "-m", "initial commit")

		sb.RunHidden(wtgBinPath, "new", "my-feature", "notes", "--branch", "feat")

		notesWorktree := filepath.Join(sb.SpacesDir, "my-feature", "notes")
		Expect(os.WriteFile(filepath.Join(notesWorktree, "more.md"), []byte("more notes\n"), 0644)).To(Succeed())
		sb.runGit(notesWorktree, "add", "more.md")
		sb.runGit(notesWorktree, "commit", "-m", "add more notes")

		// Integrate the feature branch into the local main branch of the main clone.
		sb.runGit(notes, "merge", "feat")

		sb.Cd(filepath.Join(sb.SpacesDir, "my-feature"))
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("deletes the branch without -D", func() {
		res := sb.RunWtg("delete", "my-feature", "-d", "--yes")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("integrated into main"))
		Expect(res.OutputPlain).To(ContainSubstring("branch deleted"))
	})
})
