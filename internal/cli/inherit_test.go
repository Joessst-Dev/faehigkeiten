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

	run := func(args ...string) runResult {
		var out, errOut bytes.Buffer
		code := cli.Execute(context.Background(), cli.BuildInfo{Version: "test"}, args, &out, &errOut)
		return runResult{code: code, out: out.String(), errOut: errOut.String()}
	}
	// succeed runs a command that sets up a spec and returns its output.
	succeed := func(args ...string) string {
		GinkgoHelper()
		result := run(args...)
		Expect(result.code).To(Equal(0), result.errOut)
		return result.out
	}
	bundle := func(name string) config.Bundle {
		GinkgoHelper()
		appConfig, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		saved, ok := appConfig.Bundle(name)
		Expect(ok).To(BeTrue(), "bundle %s", name)
		return saved
	}
	projectLock := func() *lock.File {
		GinkgoHelper()
		lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		return lockfile
	}
	lockedNames := func() []string {
		GinkgoHelper()
		var names []string
		for _, entry := range projectLock().Skills {
			names = append(names, entry.Name)
		}
		return names
	}
	projectEntry := func(name string) lock.Entry {
		GinkgoHelper()
		entry, _ := projectLock().Get(name)
		return entry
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

	It("creates bundles that extend saved bundles", func() {
		// given
		succeed("bundle", "add", "base", origin, "alpha", "beta")

		// when
		result := run("bundle", "create", "go", "--extends", "base")

		// then
		Expect(result.code).To(Equal(0), result.errOut)
		Expect(result.out).To(Equal("created bundle go, extending base\n"))
	})

	Context("with a bundle that extends a saved bundle", func() {
		BeforeEach(func() {
			succeed("bundle", "add", "base", origin, "alpha", "beta")
			succeed("bundle", "create", "go", "--extends", "base")
			succeed("bundle", "add", "go", origin, "gamma", "alpha@1.0.0")
		})

		It("shows the inherited skills and lets its own version win", func() {
			// when
			result := run("bundle", "show", "go")

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(result.out).To(HavePrefix("bundle go extends base\n"))
			Expect(result.out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta\s+base`))
			Expect(result.out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\S+\s+-\s+skills/alpha\s+-`), "its own version wins")
		})

		It("explains how to exclude an inherited skill instead of removing it", func() {
			// when
			result := run("bundle", "rm", "go", "beta")

			// then
			Expect(result.code).To(Equal(1))
			Expect(result.errOut).To(ContainSubstring("use `faehigkeiten bundle exclude go beta`"))
		})

		It("refuses to exclude its own skills", func() {
			// when
			result := run("bundle", "exclude", "go", "gamma")

			// then
			Expect(result.code).To(Equal(1))
			Expect(result.errOut).To(ContainSubstring("gamma is a skill of go itself"))
		})

		It("excludes inherited skills", func() {
			// when
			result := run("bundle", "exclude", "go", "beta")

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(result.out).To(Equal("excluded beta (from base)\n"))
			Expect(bundle("go").Exclude).To(Equal([]config.BundleExclude{{Name: "beta"}}))
		})

		Context("and excludes an inherited skill", func() {
			BeforeEach(func() {
				succeed("bundle", "exclude", "go", "beta")
			})

			It("reports that the skill is excluded already", func() {
				// when
				result := run("bundle", "exclude", "go", "beta")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(Equal("beta is excluded from go already\n"))
			})

			It("shows the exclusion instead of the skill", func() {
				// when
				result := run("bundle", "show", "go")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(ContainSubstring("excluded: beta (from base)\n"))
				Expect(result.out).NotTo(MatchRegexp(`beta\s+latest`))
			})

			It("lists the bundle with its parent", func() {
				// when
				result := run("bundle", "ls")

				// then
				Expect(result.out).To(MatchRegexp(`go\s+2\s+-\s+base\s`))
			})

			It("installs the skills it does not exclude", func() {
				// when
				result := run("bundle", "install", "go", "-p", project, "-a", "claude-code")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(lockedNames()).To(ConsistOf("alpha", "gamma"), "not the excluded beta")
				alpha := projectEntry("alpha")
				Expect(alpha.Bundles).To(Equal([]string{"go"}), "only the bundle that was installed")
				Expect(alpha.Pinned).To(BeTrue())
			})

			It("includes the skill again", func() {
				// when
				result := run("bundle", "include", "go", "beta")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(Equal("included beta again\n"))
			})

			It("rejects including a skill it does not exclude", func() {
				// given
				succeed("bundle", "include", "go", "beta")

				// when
				result := run("bundle", "include", "go", "beta")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("go does not exclude beta"))
			})
		})

		It("follows renames of its parent", func() {
			// when
			result := run("bundle", "rename", "base", "core")

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(bundle("go").Extends).To(Equal([]config.BundleRef{{Bundle: "core"}}))
		})

		Context("whose parent was renamed", func() {
			BeforeEach(func() {
				succeed("bundle", "rename", "base", "core")
			})

			It("reports that deleting the parent leaves it extending a missing bundle", func() {
				// when
				result := run("bundle", "delete", "core")

				// then
				Expect(result.code).To(Equal(0))
				Expect(result.out).To(Equal("deleted bundle core\n"))
				Expect(result.errOut).To(ContainSubstring("note: go extends core"))
			})

			Context("and deleted", func() {
				BeforeEach(func() {
					succeed("bundle", "delete", "core")
				})

				It("reports the deleted parent", func() {
					// when
					result := run("bundle", "show", "go")

					// then
					Expect(result.code).To(Equal(1))
					Expect(result.errOut).To(ContainSubstring("go extends core: bundle not found"))
				})

				It("stops extending it", func() {
					// when
					result := run("bundle", "unextend", "go", "core")

					// then
					Expect(result.code).To(Equal(0), result.errOut)
					Expect(result.out).To(Equal("go no longer extends core\n"))
					Expect(bundle("go").Extends).To(BeEmpty())
				})
			})
		})
	})

	Context("with a saved bundle", func() {
		BeforeEach(func() {
			succeed("bundle", "create", "a")
		})

		It("rejects parents that cannot be read and saves nothing", func() {
			// when
			result := run("bundle", "extend", "a", "nope")

			// then
			Expect(result.code).To(Equal(1))
			Expect(result.errOut).To(ContainSubstring("a extends nope: bundle not found"))
			Expect(bundle("a").Extends).To(BeEmpty(), "nothing is saved")
		})

		Context("that another bundle extends", func() {
			BeforeEach(func() {
				succeed("bundle", "create", "b", "--extends", "a")
			})

			It("rejects cycles", func() {
				// when
				result := run("bundle", "extend", "a", "b")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("a → b → a"))
			})

			It("rejects --ref for saved bundles", func() {
				// when
				result := run("bundle", "extend", "a", "x", "--ref", "v1")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("--ref only applies"))
			})

			It("rejects removing a parent it does not extend", func() {
				// when
				result := run("bundle", "unextend", "a", "b")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("a does not extend b"))
			})
		})
	})

	Context("with a bundle repository", func() {
		var teamBundle string

		BeforeEach(func() {
			team := filepath.Join(base, "team")
			_, err := testutil.InitRepo(team, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: go, skills: [{name: beta, url: " + testutil.FileURL(origin) + ", path: skills/beta}]}\n  - {name: web}\n",
			})
			Expect(err).NotTo(HaveOccurred())
			teamBundle = testutil.FileURL(team) + "#go"
			succeed("bundle", "add", "mine", origin, "alpha")
		})

		It("extends a bundle of it", func() {
			// when
			result := run("bundle", "extend", "mine", teamBundle)

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(result.out).To(ContainSubstring("mine now extends"))
		})

		Context("extended", func() {
			BeforeEach(func() {
				succeed("bundle", "extend", "mine", teamBundle)
			})

			It("shows the skills it inherits from it", func() {
				// when
				result := run("bundle", "show", "mine")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta\s+\S+#go`))
			})

			It("stops extending it", func() {
				// when
				result := run("bundle", "unextend", "mine", teamBundle)

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(ContainSubstring("mine no longer extends"))
			})
		})
	})

	Describe("bundle files", func() {
		var dir string

		repoCmd := func(args ...string) runResult {
			return run(append([]string{"bundle", "repo", "-C", dir}, args...)...)
		}
		repoSucceed := func(args ...string) {
			GinkgoHelper()
			result := repoCmd(args...)
			Expect(result.code).To(Equal(0), result.errOut)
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
			result := repoCmd("add", origin, "alpha", "beta")
			Expect(result.errOut).To(BeEmpty())
			result = repoCmd("create", "web")
			Expect(result.errOut).To(BeEmpty())
		})

		It("extends bundles of the file", func() {
			// when
			result := repoCmd("extend", "-b", "web", "team-bundle")

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(result.out).To(Equal("web now extends team-bundle\n"))
		})

		Context("with a bundle that extends another", func() {
			BeforeEach(func() {
				repoSucceed("extend", "-b", "web", "team-bundle")
			})

			It("excludes inherited skills", func() {
				// when
				result := repoCmd("exclude", "-b", "web", "beta")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(Equal("excluded beta (from team-bundle)\n"))
				Expect(read()).To(ContainSubstring("  - name: web\n    extends:\n      - team-bundle\n    exclude:\n      - beta\n    skills: []\n"))
			})

			It("rejects cycles", func() {
				// when
				result := repoCmd("extend", "-b", "team-bundle", "web")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("team-bundle → web → team-bundle"))
			})

			It("refuses to delete a bundle that is extended", func() {
				// when
				result := repoCmd("delete", "team-bundle")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("team-bundle is extended by web"))
			})

			Context("and excludes an inherited skill", func() {
				BeforeEach(func() {
					repoSucceed("exclude", "-b", "web", "beta")
				})

				It("shows what it extends and excludes", func() {
					// when
					result := repoCmd("show")

					// then
					Expect(result.code).To(Equal(0))
					Expect(result.out).To(ContainSubstring("bundle web\nextends: team-bundle\nexclude: beta\nno skills\n"))
				})

				It("follows renames of its parent", func() {
					// when
					result := repoCmd("rename", "team-bundle", "core")

					// then
					Expect(result.code).To(Equal(0), result.errOut)
					Expect(read()).To(ContainSubstring("extends:\n      - core\n"))
				})

				Context("whose parent was renamed", func() {
					BeforeEach(func() {
						repoSucceed("rename", "team-bundle", "core")
					})

					It("checks the file", func() {
						// when
						result := repoCmd("check")

						// then
						Expect(result.code).To(Equal(0), result.errOut)
						Expect(result.out).To(HaveSuffix(": ok\n"))
					})

					It("stops extending it once the skill is included again", func() {
						// given
						repoSucceed("include", "-b", "web", "beta")

						// when
						result := repoCmd("unextend", "-b", "web", "core")

						// then
						Expect(result.code).To(Equal(0), result.errOut)
						Expect(read()).To(ContainSubstring("  - name: web\n    skills: []\n"))
					})
				})
			})
		})

		Context("with skills of the same name from the repository and another source", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(dir, map[string]string{
					"skills/beta/SKILL.md": testutil.SkillMD("beta", "Ours", ""),
					".bundle.yaml": "bundles:\n" +
						"  - {name: base, skills: [{name: beta, path: skills/beta}, {name: beta, url: '" + filepath.ToSlash(origin) + "', path: skills/beta}]}\n" +
						"  - {name: web, extends: [base]}\n",
				})).To(Succeed())
			})

			It("excludes the skill of the bundle repository itself only", func() {
				// when
				result := repoCmd("exclude", "-b", "web", "--from", dir, "beta")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(result.out).To(Equal("excluded beta (from base)\n"))
				Expect(read()).To(ContainSubstring("exclude: [{name: beta, path: skills/beta}]"), "skills of the repository itself are written without a url")
			})

			Context("with that skill excluded", func() {
				BeforeEach(func() {
					repoSucceed("exclude", "-b", "web", "--from", dir, "beta")
				})

				It("excludes the skill of the other source separately", func() {
					// when
					result := repoCmd("exclude", "-b", "web", "--from", origin, "beta")

					// then
					Expect(result.code).To(Equal(0), result.errOut)
					Expect(result.out).To(Equal("excluded beta (from base)\n"), "the exclusion read back does not cover the skill of the other repository")
				})

				It("shows both exclusions", func() {
					// given
					repoSucceed("exclude", "-b", "web", "--from", origin, "beta")

					// when
					result := repoCmd("show")

					// then
					Expect(result.code).To(Equal(0), result.errOut)
					Expect(result.out).To(ContainSubstring("exclude: beta at skills/beta, beta at skills/beta from "))
				})
			})
		})

		It("does not publish exclusions of a path from any source", func() {
			// given
			succeed("bundle", "create", "svc", "--extends", dir+"#team-bundle")
			appConfig, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			Expect(appConfig.SetBundleExclude("svc", []config.BundleExclude{{Path: "skills/beta"}})).To(Succeed())
			Expect(appConfig.Save()).To(Succeed())
			before := read()

			// when
			result := repoCmd("publish", "svc")

			// then
			Expect(result.code).To(Equal(1))
			Expect(result.errOut).To(ContainSubstring("svc excludes at skills/beta from any source, which a bundle file cannot say"))
			Expect(read()).To(Equal(before))
		})

		Context("with a saved bundle that extends another", func() {
			BeforeEach(func() {
				succeed("bundle", "add", "core", origin, "gamma")
				succeed("bundle", "create", "svc", "--extends", "core")
			})

			It("needs its parents published first", func() {
				// when
				result := repoCmd("publish", "svc")

				// then
				Expect(result.code).To(Equal(1))
				Expect(result.errOut).To(ContainSubstring("publish core to it first"))
			})

			It("publishes it with its parents once they are published", func() {
				// given
				repoSucceed("publish", "core")

				// when
				result := repoCmd("publish", "svc")

				// then
				Expect(result.code).To(Equal(0), result.errOut)
				Expect(read()).To(ContainSubstring("  - name: svc\n    extends:\n      - core\n    skills: []\n"))
			})
		})
	})

	Context("with a bundle that only inherits skills", func() {
		BeforeEach(func() {
			succeed("bundle", "add", "base", origin, "alpha")
			succeed("bundle", "create", "go", "--extends", "base")
		})

		It("refuses to install it when it excludes every inherited skill", func() {
			// given
			succeed("bundle", "exclude", "go", "alpha")

			// when
			result := run("bundle", "install", "go", "-p", project, "-a", "claude-code")

			// then
			Expect(result.code).To(Equal(1))
			Expect(result.errOut).To(ContainSubstring("the bundles it extends have none it does not exclude"))
		})

		It("keeps it installable once a skill is included again", func() {
			// given
			succeed("bundle", "exclude", "go", "alpha")
			succeed("bundle", "include", "go", "alpha")

			// when
			result := run("bundle", "install", "go", "-p", project, "-a", "claude-code")

			// then
			Expect(result.code).To(Equal(0), result.errOut)
			Expect(result.out).To(ContainSubstring("installed alpha"))
		})
	})
})
