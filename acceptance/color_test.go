package acceptance

import (
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

func envWithout(env []string, key string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if !strings.HasPrefix(entry, prefix) {
			out = append(out, entry)
		}
	}
	return out
}

var _ = Describe("Color and non-TTY output", Ordered, func() {
	var sb *Sandbox
	var baseEnv []string

	BeforeAll(func() {
		sb = NewSandbox(
			"color",
			"Color and non-TTY output",
			"Which output is colored, and which is plain?",
			wtgBinPath,
			fakeGHBinPath,
		)
		sb.InitRepo("api", map[string]string{"README.md": "# api\n"})
		baseEnv = envWithout(sb.Env(), "NO_COLOR")
	})

	AfterAll(func() {
		sb.Cleanup()
	})

	It("keeps color in the recorded transcript output", func() {
		res := sb.RunWtg("status")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).To(ContainSubstring("\x1b["))
	})

	It("prints no ANSI escapes when stdout is a pipe", func() {
		res := sb.RunWtgEnv(baseEnv, "status")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).NotTo(ContainSubstring("\x1b["))
	})

	It("honours NO_COLOR", func() {
		env := append(append([]string{}, baseEnv...), "NO_COLOR=1")
		res := sb.RunWtgEnv(env, "status")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).NotTo(ContainSubstring("\x1b["))
	})

	It("honours TERM=dumb", func() {
		env := envWithout(baseEnv, "TERM")
		env = append(env, "TERM=dumb")
		res := sb.RunWtgEnv(env, "status")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).NotTo(ContainSubstring("\x1b["))
	})

	It("honours CLICOLOR_FORCE on a pipe", func() {
		env := append(append([]string{}, baseEnv...), "CLICOLOR_FORCE=1")
		res := sb.RunWtgEnv(env, "status")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).To(ContainSubstring("\x1b["))
	})

	It("accepts --color=always after the subcommand", func() {
		res := sb.RunWtgEnv(baseEnv, "status", "--color=always")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).To(ContainSubstring("\x1b["))
	})

	It("lets --color=never win over CLICOLOR_FORCE", func() {
		env := append(append([]string{}, baseEnv...), "CLICOLOR_FORCE=1")
		res := sb.RunWtgEnv(env, "status", "--color=never")
		Expect(res.ExitCode).To(Equal(0))
		Expect(res.CombinedRaw).NotTo(ContainSubstring("\x1b["))
	})

	It("rejects an invalid --color value", func() {
		res := sb.RunWtgEnv(baseEnv, "status", "--color=sometimes")
		Expect(res.ExitCode).NotTo(Equal(0))
		Expect(res.OutputPlain).To(ContainSubstring("invalid"))
	})
})
