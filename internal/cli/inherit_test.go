package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/cli"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Bundle inheritance in the CLI", func() {
	var (
		project, origin, base string
	)

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := cli.Execute(context.Background(), cli.BuildInfo{Version: "test"}, args, &out, &errOut)
		return code, out.String(), errOut.String()
	}
	succeed := func(args ...string) string {
		GinkgoHelper()
		code, out, errOut := run(args...)
		Expect(code).To(Equal(0), errOut)
		return out
	}
	fail := func(args ...string) string {
		GinkgoHelper()
		code, _, errOut := run(args...)
		Expect(code).To(Equal(1))
		return errOut
	}
	bundle := func(name string) config.Bundle {
		GinkgoHelper()
		cfg, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		b, ok := cfg.Bundle(name)
		Expect(ok).To(BeTrue(), "bundle %s", name)
		return b
	}

	BeforeEach(func() {
		base = GinkgoT().TempDir()
		home := filepath.Join(base, "home")
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", home)
		GinkgoT().Setenv("XDG_STATE_HOME", "")
		GinkgoT().Setenv("USERPROFILE", home)
		project = filepath.Join(base, "project")
		Expect(os.MkdirAll(project, 0o755)).To(Succeed())
		origin = filepath.Join(base, "origin")
		_, err := testutil.InitRepo(origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned", ""),
			"skills/gamma/SKILL.md": testutil.SkillMD("gamma", "Third", ""),
		})
		Expect(err).NotTo(HaveOccurred())
	})

	It("extends saved bundles, excludes inherited skills and installs the result", func() {
		succeed("bundle", "add", "base", origin, "alpha", "beta")
		Expect(succeed("bundle", "create", "go", "--extends", "base")).To(Equal("created bundle go, extending base\n"))
		succeed("bundle", "add", "go", origin, "gamma", "alpha@1.0.0")

		out := succeed("bundle", "show", "go")
		Expect(out).To(HavePrefix("bundle go extends base\n"))
		Expect(out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta\s+base`))
		Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\S+\s+-\s+skills/alpha\s+-`), "its own version wins")

		Expect(fail("bundle", "rm", "go", "beta")).To(ContainSubstring("use `faehigkeiten bundle exclude go beta`"))
		Expect(fail("bundle", "exclude", "go", "gamma")).To(ContainSubstring("gamma is a skill of go itself"))
		Expect(succeed("bundle", "exclude", "go", "beta")).To(Equal("excluded beta (from base)\n"))
		Expect(succeed("bundle", "exclude", "go", "beta")).To(Equal("beta is excluded from go already\n"))
		Expect(bundle("go").Exclude).To(Equal([]config.BundleExclude{{Name: "beta"}}))
		out = succeed("bundle", "show", "go")
		Expect(out).To(ContainSubstring("excluded: beta (from base)\n"))
		Expect(out).NotTo(MatchRegexp(`beta\s+latest`))

		_, out, _ = run("bundle", "ls")
		Expect(out).To(MatchRegexp(`go\s+2\s+-\s+base\s`))

		succeed("bundle", "install", "go", "-p", project, "-a", "claude-code")
		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		var names []string
		for _, e := range lf.Skills {
			names = append(names, e.Name)
		}
		Expect(names).To(ConsistOf("alpha", "gamma"), "not the excluded beta")
		alpha, _ := lf.Get("alpha")
		Expect(alpha.Bundles).To(Equal([]string{"go"}), "only the bundle that was installed")
		Expect(alpha.Pinned).To(BeTrue())

		Expect(succeed("bundle", "include", "go", "beta")).To(Equal("included beta again\n"))
		Expect(fail("bundle", "include", "go", "beta")).To(ContainSubstring("go does not exclude beta"))

		By("following renames and reporting deleted parents")
		succeed("bundle", "rename", "base", "core")
		Expect(bundle("go").Extends).To(Equal([]config.BundleRef{{Bundle: "core"}}))
		code, out, errOut := run("bundle", "delete", "core")
		Expect(code).To(Equal(0))
		Expect(out).To(Equal("deleted bundle core\n"))
		Expect(errOut).To(ContainSubstring("note: go extends core"))
		Expect(fail("bundle", "show", "go")).To(ContainSubstring("go extends core: bundle not found"))
		Expect(succeed("bundle", "unextend", "go", "core")).To(Equal("go no longer extends core\n"))
		Expect(bundle("go").Extends).To(BeEmpty())
	})

	It("rejects parents that cannot be read and cycles", func() {
		succeed("bundle", "create", "a")
		Expect(fail("bundle", "extend", "a", "nope")).To(ContainSubstring("a extends nope: bundle not found"))
		Expect(bundle("a").Extends).To(BeEmpty(), "nothing is saved")
		succeed("bundle", "create", "b", "--extends", "a")
		Expect(fail("bundle", "extend", "a", "b")).To(ContainSubstring("a → b → a"))
		Expect(fail("bundle", "extend", "a", "x", "--ref", "v1")).To(ContainSubstring("--ref only applies"))
		Expect(fail("bundle", "unextend", "a", "b")).To(ContainSubstring("a does not extend b"))
	})

	It("extends bundle repositories", func() {
		team := filepath.Join(base, "team")
		_, err := testutil.InitRepo(team, map[string]string{
			".bundle.yaml": "bundles:\n  - {name: go, skills: [{name: beta, url: " + testutil.FileURL(origin) + ", path: skills/beta}]}\n  - {name: web}\n",
		})
		Expect(err).NotTo(HaveOccurred())
		succeed("bundle", "add", "mine", origin, "alpha")
		Expect(succeed("bundle", "extend", "mine", testutil.FileURL(team)+"#go")).To(ContainSubstring("mine now extends"))
		out := succeed("bundle", "show", "mine")
		Expect(out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta\s+\S+#go`))
		Expect(succeed("bundle", "unextend", "mine", testutil.FileURL(team)+"#go")).To(ContainSubstring("mine no longer extends"))
	})

	Describe("bundle files", func() {
		var dir string

		repoCmd := func(args ...string) (int, string, string) {
			return run(append([]string{"bundle", "repo", "-C", dir}, args...)...)
		}
		read := func() string {
			GinkgoHelper()
			data, err := os.ReadFile(filepath.Join(dir, ".bundle.yaml"))
			Expect(err).NotTo(HaveOccurred())
			return string(data)
		}

		BeforeEach(func() {
			dir = filepath.Join(base, "team-bundle")
			succeed("bundle", "repo", "init", dir)
			_, _, errOut := repoCmd("add", origin, "alpha", "beta")
			Expect(errOut).To(BeEmpty())
			_, _, errOut = repoCmd("create", "web")
			Expect(errOut).To(BeEmpty())
		})

		It("extends bundles of the file, excludes skills and checks them", func() {
			code, out, errOut := repoCmd("extend", "-b", "web", "team-bundle")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("web now extends team-bundle\n"))
			code, out, errOut = repoCmd("exclude", "-b", "web", "beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("excluded beta (from team-bundle)\n"))
			Expect(read()).To(ContainSubstring("  - name: web\n    extends:\n      - team-bundle\n    exclude:\n      - beta\n    skills: []\n"))

			code, out, _ = repoCmd("show")
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("bundle web\nextends: team-bundle\nexclude: beta\nno skills\n"))

			code, _, errOut = repoCmd("extend", "-b", "team-bundle", "web")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("team-bundle → web → team-bundle"))
			code, _, errOut = repoCmd("delete", "team-bundle")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("team-bundle is extended by web"))

			code, _, errOut = repoCmd("rename", "team-bundle", "core")
			Expect(code).To(Equal(0), errOut)
			Expect(read()).To(ContainSubstring("extends:\n      - core\n"))

			code, out, errOut = repoCmd("check")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(HaveSuffix(": ok\n"))

			code, _, errOut = repoCmd("include", "-b", "web", "beta")
			Expect(code).To(Equal(0), errOut)
			code, _, errOut = repoCmd("unextend", "-b", "web", "core")
			Expect(code).To(Equal(0), errOut)
			Expect(read()).To(ContainSubstring("  - name: web\n    skills: []\n"))
		})

		It("excludes a skill of the bundle repository itself only", func() {
			Expect(testutil.WriteFiles(dir, map[string]string{
				"skills/beta/SKILL.md": testutil.SkillMD("beta", "Ours", ""),
				".bundle.yaml": "bundles:\n" +
					"  - {name: base, skills: [{name: beta, path: skills/beta}, {name: beta, url: '" + filepath.ToSlash(origin) + "', path: skills/beta}]}\n" +
					"  - {name: web, extends: [base]}\n",
			})).To(Succeed())
			code, out, errOut := repoCmd("exclude", "-b", "web", "--from", dir, "beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("excluded beta (from base)\n"))
			Expect(read()).To(ContainSubstring("exclude: [{name: beta, path: skills/beta}]"), "skills of the repository itself are written without a url")
			code, out, errOut = repoCmd("exclude", "-b", "web", "--from", origin, "beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("excluded beta (from base)\n"), "the exclusion read back does not cover the skill of the other repository")
			code, out, errOut = repoCmd("show")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("exclude: beta at skills/beta, beta at skills/beta from "))
		})

		It("does not publish exclusions of a path from any source", func() {
			succeed("bundle", "create", "svc", "--extends", dir+"#team-bundle")
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.SetBundleExclude("svc", []config.BundleExclude{{Path: "skills/beta"}})).To(Succeed())
			Expect(cfg.Save()).To(Succeed())
			before := read()
			code, _, errOut := repoCmd("publish", "svc")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("svc excludes at skills/beta from any source, which a bundle file cannot say"))
			Expect(read()).To(Equal(before))
		})

		It("publishes saved bundles with their parents", func() {
			succeed("bundle", "add", "core", origin, "gamma")
			succeed("bundle", "create", "svc", "--extends", "core")
			code, _, errOut := repoCmd("publish", "svc")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("publish core to it first"))
			code, _, errOut = repoCmd("publish", "core")
			Expect(code).To(Equal(0), errOut)
			code, _, errOut = repoCmd("publish", "svc")
			Expect(code).To(Equal(0), errOut)
			Expect(read()).To(ContainSubstring("  - name: svc\n    extends:\n      - core\n    skills: []\n"))
		})
	})

	It("keeps bundles that only inherit installable", func() {
		succeed("bundle", "add", "base", origin, "alpha")
		succeed("bundle", "create", "go", "--extends", "base")
		succeed("bundle", "exclude", "go", "alpha")
		Expect(fail("bundle", "install", "go", "-p", project, "-a", "claude-code")).To(ContainSubstring("the bundles it extends have none it does not exclude"))
		succeed("bundle", "include", "go", "alpha")
		Expect(succeed("bundle", "install", "go", "-p", project, "-a", "claude-code")).To(ContainSubstring("installed alpha"))
	})
})
