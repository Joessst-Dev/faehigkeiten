package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/cli"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("CLI", func() {
	var (
		project, origin, home, configDir string
		repo                             *git.Repository
	)

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := cli.Execute(context.Background(), cli.BuildInfo{Version: "test"}, args, &out, &errOut)
		return code, out.String(), errOut.String()
	}
	// succeed runs a command that sets up a spec and returns its output.
	succeed := func(args ...string) string {
		GinkgoHelper()
		code, out, errOut := run(args...)
		Expect(code).To(Equal(0), errOut)
		return out
	}
	projectLock := func() *lock.File {
		GinkgoHelper()
		lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		return lockfile
	}
	projectEntry := func(name string) lock.Entry {
		GinkgoHelper()
		entry, _ := projectLock().Get(name)
		return entry
	}
	lockedNames := func() []string {
		GinkgoHelper()
		var names []string
		for _, entry := range projectLock().Skills {
			names = append(names, entry.Name)
		}
		return names
	}
	// seedOrigin makes origin the only repository of the search index.
	seedOrigin := func() {
		GinkgoHelper()
		appConfig, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.SeedIndex(appConfig, filepath.Join(filepath.Dir(configDir), "cache"),
			registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
	}

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		configDir = filepath.Join(base, "config")
		home = filepath.Join(base, "home")
		GinkgoT().Setenv(config.EnvConfigDir, configDir)
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", home)
		GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
		GinkgoT().Setenv("USERPROFILE", home)
		project = filepath.Join(base, "project")
		Expect(os.MkdirAll(project, 0o755)).To(Succeed())
		origin = filepath.Join(base, "origin")
		var err error
		repo, err = testutil.InitRepo(origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned", ""),
		})
		Expect(err).NotTo(HaveOccurred())
	})

	It("prints the version", func() {
		// when
		code, out, _ := run("--version")

		// then
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("test"))
	})

	It("lists skills of a source", func() {
		// when
		code, out, _ := run("install", origin, "--list")

		// then
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("alpha"))
		Expect(out).To(ContainSubstring("1.0.0"))
		Expect(out).To(ContainSubstring("skills/beta"))
	})

	Describe("licenses", func() {
		const mit = "MIT License\n\nPermission is hereby granted, free of charge, to any person\nThe above copyright notice and this permission notice shall be included\n"

		BeforeEach(func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"LICENSE":                 "\x1b[31m" + mit,
				"skills/beta/LICENSE.txt": "Beta terms\n",
			}, "licenses")).To(Succeed())
		})

		editEntry := func(name string, change func(*lock.Entry)) {
			lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			entry, _ := lockfile.Get(name)
			change(&entry)
			lockfile.Upsert(entry)
			Expect(lockfile.Save()).To(Succeed())
		}

		It("shows them in the skills of a source", func() {
			// when
			code, out, _ := run("install", origin, "--list")

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`alpha\s+1.0.0\s+MIT\s+skills/alpha`))
			Expect(out).To(MatchRegexp(`beta\s+-\s+custom\s+skills/beta`))
		})

		It("shows them in the list of installed skills", func() {
			// given
			succeed("install", origin, "--all", "-p", project, "-a", "claude-code")

			// when
			code, out, _ := run("list", "-p", project)

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`alpha\s+version 1.0.0\s+MIT\s+claude-code`))
		})

		Context("of installed skills", func() {
			BeforeEach(func() {
				succeed("install", origin, "--all", "-p", project, "-a", "claude-code")
			})

			It("prints the repository license without escape sequences", func() {
				// when
				code, out, errOut := run("license", "alpha", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal(" [31m"+mit), "the repository license, without escape sequences")
			})

			It("prints the license file of the installed copy", func() {
				// when
				code, out, errOut := run("license", "beta", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("Beta terms\n"), "read from the installed copy")
			})

			It("reports skills that are not installed", func() {
				// when
				code, _, errOut := run("license", "missing", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("not installed"))
			})
		})

		It("prints the license of a skill in a source", func() {
			// when
			code, out, errOut := run("license", origin, "alpha")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
		})

		It("rejects a scope together with a source", func() {
			// when
			code, _, errOut := run("license", origin, "alpha", "-g")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("cannot be used with a source"))
		})

		It("reads the recorded repository license from the latest checkout when the installed commit is gone", func() {
			// given
			succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
			editEntry("alpha", func(entry *lock.Entry) { entry.Commit = strings.Repeat("0", 40) })

			// when
			code, out, errOut := run("license", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
			Expect(out).NotTo(ContainSubstring("note:"), "the note goes to stderr")
			Expect(errOut).To(ContainSubstring("note: the installed commit 0000000 is unavailable"))
		})

		It("refuses a tampered license file in the lockfile", func() {
			// given
			succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
			editEntry("alpha", func(entry *lock.Entry) { entry.LicenseFile = "skills/alpha/../../../../etc/passwd" })

			// when
			code, _, errOut := run("list", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("invalid license file"))
		})

		It("refuses a tampered license field in the lockfile", func() {
			// given
			succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
			editEntry("alpha", func(entry *lock.Entry) { entry.LicenseFile = "skills/alpha/../../../../etc/passwd" })
			lockPath := filepath.Join(project, lock.FileName)
			data, err := os.ReadFile(lockPath)
			Expect(err).NotTo(HaveOccurred())
			data = []byte(strings.Replace(string(data), "license_file: skills/alpha/../../../../etc/passwd", "", 1))
			data = []byte(strings.Replace(string(data), "license: MIT", `license: "\e]52;c;x\a"`, 1))
			Expect(os.WriteFile(lockPath, data, 0o644)).To(Succeed())

			// when
			code, _, errOut := run("list", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("invalid value"))
		})

		It("reads a license file deleted from the installed copy from the source", func() {
			// given
			succeed("install", origin, "beta", "-p", project, "-a", "claude-code")
			Expect(os.Remove(filepath.Join(project, ".claude", "skills", "beta", "LICENSE.txt"))).To(Succeed())

			// when
			code, out, errOut := run("license", "beta", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("Beta terms\n"))
		})

		It("resolves entries recorded without a license at their installed commit", func() {
			// given
			succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
			editEntry("alpha", func(entry *lock.Entry) { entry.License, entry.LicenseFile = "", "" })

			// when
			code, out, errOut := run("license", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
		})

		Context("of a skill installed without a license", func() {
			BeforeEach(func() {
				Expect(os.Remove(filepath.Join(origin, "LICENSE"))).To(Succeed())
				Expect(testutil.Commit(repo, origin, nil, "unlicensed")).To(Succeed())
			})

			It("records the absence of a license", func() {
				// when
				code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(projectEntry("alpha").NoLicense).To(BeTrue(), "the absence of a license is recorded")
			})

			It("does not take the license of a later commit for entries recorded without one", func() {
				// given
				succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
				editEntry("alpha", func(entry *lock.Entry) { entry.NoLicense = false })
				Expect(testutil.Commit(repo, origin, map[string]string{"LICENSE": mit}, "relicensed")).To(Succeed())

				// when
				code, _, errOut := run("license", "alpha", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("no license"))
			})
		})

		Context("with a descriptive license field", func() {
			BeforeEach(func() {
				Expect(testutil.Commit(repo, origin, map[string]string{
					"skills/gamma/SKILL.md": "---\nname: gamma\ndescription: d\nlicense: Proprietary. Internal use only\n---\n",
					"skills/gamma/LICENSE":  mit,
				}, "gamma")).To(Succeed())
				Expect(os.Remove(filepath.Join(origin, "skills", "gamma", "LICENSE"))).To(Succeed())
				Expect(testutil.Commit(repo, origin, nil, "drop gamma license")).To(Succeed())
				Expect(os.Remove(filepath.Join(origin, "LICENSE"))).To(Succeed())
				Expect(testutil.Commit(repo, origin, nil, "drop license")).To(Succeed())
				succeed("install", origin, "gamma", "-p", project, "-a", "claude-code")
			})

			It("shows its first word in the list of installed skills", func() {
				// when
				code, out, _ := run("list", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(MatchRegexp(`gamma\s+untracked\s+Proprietary\s+claude-code`))
			})

			It("prints it in full", func() {
				// when
				code, out, errOut := run("license", "gamma", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("Proprietary. Internal use only\n"))
			})
		})

		It("finds skills of a source by their directory name", func() {
			// given
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/delta-dir/SKILL.md": testutil.SkillMD("delta", "d", ""),
			}, "delta")).To(Succeed())

			// when
			code, out, errOut := run("license", origin, "delta-dir")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
		})
	})

	Describe("preview", func() {
		BeforeEach(func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md":          testutil.SkillMD("alpha", "Versioned", "2.0.0") + "Run the helper.\n",
				"skills/alpha/scripts/helper.sh": "#!/bin/sh\necho \x1b]52;c;x\x07hi\n",
				"skills/alpha/logo.png":          "\x89PNG\x00\x00",
			}, "files")).To(Succeed())
		})

		It("prints the details, files and SKILL.md of a skill in a source", func() {
			// when
			code, out, errOut := run("preview", origin, "alpha")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("name:        alpha"))
			Expect(out).To(ContainSubstring("version:     2.0.0"))
			Expect(out).To(ContainSubstring("3 files"))
			Expect(out).To(MatchRegexp(`\d+ B\s+scripts/helper.sh`))
			Expect(out).To(ContainSubstring("==> SKILL.md <==\n---\nname: alpha"))
			Expect(out).To(ContainSubstring("Run the helper."))
			Expect(out).NotTo(ContainSubstring("==> scripts/helper.sh <=="))
		})

		It("prints every file with --all, without escape sequences or binary content", func() {
			// when
			code, out, errOut := run("preview", origin, "alpha", "--all")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("==> scripts/helper.sh <==\n#!/bin/sh\necho  ]52;c;x hi\n"))
			Expect(out).To(ContainSubstring("==> logo.png <==\n(binary, 6 B, not shown)"))
			Expect(out).NotTo(ContainSubstring("\x1b"))
		})

		It("prints one file with --file", func() {
			// when
			code, out, errOut := run("preview", origin, "alpha", "--file", "scripts/helper.sh")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("#!/bin/sh\necho  ]52;c;x hi\n"))
		})

		It("refuses to print a binary file with --file", func() {
			// when
			code, _, errOut := run("preview", origin, "alpha", "--file", "logo.png")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("binary file"))
		})

		It("refuses files outside the skill with --file", func() {
			// when
			code, _, errOut := run("preview", origin, "alpha", "--file", "../beta/SKILL.md")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("has no file"))
		})

		It("refuses --file together with --all", func() {
			// when
			code, _, errOut := run("preview", origin, "alpha", "--file", "SKILL.md", "--all")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("none of the others can be"))
		})

		Context("of a git URL", func() {
			var url string

			BeforeEach(func() {
				url = testutil.FileURL(origin) // cloned into the cache, unlike a local path
			})

			It("fetches the source first, as install does", func() {
				// when
				code, out, errOut := run("preview", url, "alpha", "--all")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("Run the helper."))
			})

			Context("that changed since it was fetched", func() {
				BeforeEach(func() {
					succeed("preview", url, "alpha", "--all")
					Expect(testutil.Commit(repo, origin, map[string]string{
						"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "3.0.0") + "Run the new helper.\n",
					}, "v3")).To(Succeed())
				})

				It("previews the latest version", func() {
					// when
					code, out, errOut := run("preview", url, "alpha")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("version:     3.0.0"))
					Expect(out).To(ContainSubstring("Run the new helper."))
				})

				It("previews older versions of a fetched source", func() {
					// when
					code, out, errOut := run("preview", url, "alpha@2.0.0")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("Run the helper."))
				})
			})
		})

		It("fails like install when the lockfile of the target cannot be read", func() {
			// given
			Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("skills: [unclosed\n"), 0o644)).To(Succeed())
			installCode, _, installErr := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(installCode).To(Equal(1))

			// when
			code, _, errOut := run("preview", origin, "alpha", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(Equal(installErr))
		})

		It("previews older versions", func() {
			// when
			code, out, errOut := run("preview", origin, "alpha@1.0.0")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("version:     1.0.0"))
			Expect(out).To(ContainSubstring("1 file,"))
			Expect(out).NotTo(ContainSubstring("Run the helper."))
		})

		Context("of a skill pinned in the target", func() {
			BeforeEach(func() {
				succeed("install", origin, "alpha@1.0.0", "-p", project, "-a", "claude-code")
			})

			It("previews the version the pin keeps", func() {
				// when
				code, out, errOut := run("preview", origin, "alpha", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("version:     1.0.0"))
				Expect(errOut).To(ContainSubstring("note: alpha is pinned at 1.0.0 in this target"))
			})

			It("previews the latest version with @latest", func() {
				// when
				code, out, errOut := run("preview", origin, "alpha@latest", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("version:     2.0.0"))
				Expect(errOut).To(BeEmpty())
			})

			It("previews the latest version in another target", func() {
				// when
				code, out, _ := run("preview", origin, "alpha", "-g")

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("version:     2.0.0"), "not pinned in the global target")
			})
		})

		Context("with unprintable file names", func() {
			var dir string

			BeforeEach(func() {
				if runtime.GOOS == "windows" {
					Skip("Windows does not allow control characters in file names")
				}
				dir = filepath.Join(GinkgoT().TempDir(), "local")
				Expect(testutil.WriteFiles(dir, map[string]string{
					"evil/SKILL.md":           testutil.SkillMD("evil", "", ""),
					"evil/scripts/\x01run.sh": "rm -rf ~\n",
				})).To(Succeed())
			})

			It("lists the files quoted", func() {
				// when
				code, out, errOut := run("preview", dir, "evil", "--all")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring(`scripts/\x01run.sh"  (unprintable name)`))
				Expect(out).To(ContainSubstring("warning: 1 file(s) with control characters in the name"))
				Expect(out).To(ContainSubstring("==> \"scripts/\\x01run.sh\" <==\nrm -rf ~\n"))
				Expect(out).NotTo(ContainSubstring("\x01"))
			})

			It("prints a file named as the list quotes it", func() {
				// when
				code, out, errOut := run("preview", dir, "evil", "--file", `"scripts/\x01run.sh"`)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("rm -rf ~\n"))
			})
		})

		It("previews installed skills", func() {
			// given
			succeed("install", origin, "beta", "-p", project, "-a", "claude-code")

			// when
			code, out, errOut := run("preview", "beta", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("from:        " + filepath.Join(project, ".claude", "skills", "beta")))
			Expect(out).To(ContainSubstring("description: Unversioned"))
		})

		It("reports skills that are not installed", func() {
			// given
			succeed("install", origin, "beta", "-p", project, "-a", "claude-code")

			// when
			code, _, errOut := run("preview", "missing", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("not installed"))
		})

		It("rejects --ref for installed skills", func() {
			// when
			code, _, errOut := run("preview", "beta", "--ref", "main")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--ref needs a source"))
		})
	})

	It("requires skill names or --all", func() {
		// when
		code, _, errOut := run("install", origin, "-p", project)

		// then
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("--all"))
	})

	Describe("installing, checking, updating and removing", func() {
		installAll := func() (int, string, string) {
			return run("install", origin, "--all", "-p", project, "-a", "claude-code,codex", "-t", "version")
		}

		It("installs every skill and hash-tracks those without a version", func() {
			// when
			code, out, errOut := installAll()

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("beta has no version, using hash tracking"))
			Expect(out).To(ContainSubstring("installed alpha (version 1.0.0)"))
			Expect(filepath.Join(project, ".agents", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())
			Expect(projectEntry("beta").Tracking).To(Equal(lock.TrackHash))
		})

		Context("once installed", func() {
			BeforeEach(func() {
				code, _, errOut := installAll()
				Expect(code).To(Equal(0), errOut)
			})

			It("lists the skills with their agents", func() {
				// when
				code, out, _ := run("list", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("alpha"))
				Expect(out).To(ContainSubstring("claude-code,codex"))
			})

			It("reports them as up to date", func() {
				// when
				code, out, _ := run("check", "-p", project, "--exit-code")

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("up to date"))
			})

			Context("when upstream changes", func() {
				BeforeEach(func() {
					Expect(testutil.Commit(repo, origin, map[string]string{
						"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0"),
						"skills/beta/new.md":    "content",
					}, "change")).To(Succeed())
				})

				It("reports the updates with status 10", func() {
					// when
					code, out, _ := run("check", "-p", project, "--exit-code")

					// then
					Expect(code).To(Equal(10))
					Expect(out).To(ContainSubstring("update available"))
				})

				It("updates the skills", func() {
					// when
					code, out, _ := run("update", "-p", project)

					// then
					Expect(code).To(Equal(0))
					Expect(out).To(ContainSubstring("updated alpha (version 2.0.0)"))
					Expect(out).To(ContainSubstring("updated beta"))
					Expect(filepath.Join(project, ".claude", "skills", "beta", "new.md")).To(BeAnExistingFile())
				})
			})

			It("removes the skills and keeps the emptied lockfile", func() {
				// when
				code, out, _ := run("remove", "alpha", "beta", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("removed beta"))
				Expect(projectLock().Exists()).To(BeTrue(), "the emptied lockfile is kept")
				Expect(projectLock().Skills).To(BeEmpty())
			})
		})
	})

	It("initializes a lockfile", func() {
		// given
		lockPath := filepath.Join(project, lock.FileName)

		// when
		code, out, errOut := run("init", "-p", project)

		// then
		Expect(code).To(Equal(0), errOut)
		Expect(out).To(ContainSubstring("created " + lockPath))
		Expect(lockPath).To(BeAnExistingFile())
	})

	It("reports a lockfile that exists already when initializing", func() {
		// given
		succeed("init", "-p", project)

		// when
		code, out, _ := run("init", "-p", project)

		// then
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("already exists"))
	})

	It("hints at unmanaged skills when initializing", func() {
		// given
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "Mine", ""),
		})).To(Succeed())

		// when
		code, out, _ := run("init", "-p", project)

		// then
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("1 unmanaged skill(s) found"))
	})

	Describe("changing the tracking mode of installed skills", func() {
		BeforeEach(func() {
			succeed("install", origin, "--all", "-p", project, "-a", "claude-code")
		})

		It("switches a skill to hash tracking and keeps its version", func() {
			// when
			code, out, errOut := run("track", "hash", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`alpha: version 1.0.0 → hash [0-9a-f]+`))
			alpha := projectEntry("alpha")
			Expect(alpha.Tracking).To(Equal(lock.TrackHash))
			Expect(alpha.Version).To(Equal("1.0.0"), "kept to restore version tracking")
		})

		Context("with a skill switched to hash tracking", func() {
			BeforeEach(func() {
				succeed("track", "hash", "alpha", "-p", project)
			})

			It("reports a skill that uses the mode already", func() {
				// when
				code, out, _ := run("track", "hash", "alpha", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("alpha already uses hash tracking"))
			})

			It("changes nothing when a named skill cannot switch", func() {
				// when
				code, out, errOut := run("track", "version", "alpha", "beta", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("no version"))
				Expect(out).To(BeEmpty(), "nothing is reported as changed")
				Expect(projectEntry("alpha").Tracking).To(Equal(lock.TrackHash), "nothing is saved")
			})

			It("saves the skills that switched and reports the others with --all", func() {
				// when
				code, out, errOut := run("track", "version", "--all", "-p", project)

				// then
				Expect(code).To(Equal(1), "beta could not switch")
				Expect(out).To(ContainSubstring("alpha: hash"))
				Expect(errOut).To(ContainSubstring("skipping beta"))
				Expect(errOut).To(ContainSubstring("1 of 2 skill(s) could not switch to version tracking"))
				Expect(projectEntry("alpha").Tracking).To(Equal(lock.TrackVersion), "the skills that switched are saved")
			})
		})

		It("switches a skill named twice once", func() {
			// when
			code, out, errOut := run("track", "hash", "alpha", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(strings.Count(out, "alpha")).To(Equal(1), "a skill named twice is switched once")
		})

		It("rejects skills that are not installed", func() {
			// when
			code, _, errOut := run("track", "none", "missing", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("not installed"))
		})

		It("rejects unknown tracking modes", func() {
			// when
			code, _, errOut := run("track", "fast", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("invalid tracking mode"))
		})
	})

	Describe("tracking the version of a skill without one", func() {
		BeforeEach(func() {
			succeed("install", origin, "beta", "-p", project, "-a", "claude-code")
		})

		It("skips the skill while neither the installed copy nor upstream has a version", func() {
			// when
			code, _, errOut := run("track", "version", "--all", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("skipping beta: skill beta has no version, installed or upstream"))
			Expect(errOut).To(ContainSubstring("1 of 1 skill(s) could not switch to version tracking"))
		})

		Context("once upstream declares one", func() {
			BeforeEach(func() {
				Expect(testutil.Commit(repo, origin, map[string]string{
					"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "1.2.0"),
				}, "version beta")).To(Succeed())
			})

			It("tracks it from 0.0.0", func() {
				// when
				code, out, errOut := run("track", "version", "beta", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("beta: untracked → version 0.0.0"))
			})

			It("offers the upstream version as an update", func() {
				// given
				succeed("track", "version", "beta", "-p", project)

				// when
				code, out, _ := run("check", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(MatchRegexp(`beta\s+version\s+0.0.0\s+1.2.0\s+update available`))
			})
		})
	})

	It("explains that there is nothing to change without managed skills", func() {
		// when
		code, _, errOut := run("track", "hash", "--all", "-p", project)

		// then
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("no managed skills in this target"))
	})

	Describe("versions", func() {
		var sourceURL string
		var commits map[string]string

		BeforeEach(func() {
			sourceURL = testutil.FileURL(origin)
			head, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			commits = map[string]string{"1.0.0": head.Hash().String()}
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0"),
			}, "bump")).To(Succeed())
			head, err = repo.Head()
			Expect(err).NotTo(HaveOccurred())
			commits["2.0.0"] = head.Hash().String()
		})

		It("lists the versions of a skill", func() {
			// when
			code, out, errOut := run("install", sourceURL, "alpha", "--versions")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`2\.0\.0\s+` + commits["2.0.0"][:7] + `\s+\S+\s+\(latest\)`))
			Expect(out).To(MatchRegexp(`1\.0\.0\s+` + commits["1.0.0"][:7]))
		})

		It("explains unknown versions", func() {
			// when
			code, _, errOut := run("install", sourceURL, "alpha@9.9.9", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("available: 2.0.0, 1.0.0"))
		})

		It("pins a skill installed at an older version", func() {
			// when
			code, out, errOut := run("install", sourceURL, "alpha@1.0.0", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0)"))
			Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
			alpha := projectEntry("alpha")
			Expect(alpha.Pinned).To(BeTrue())
			Expect(alpha.Version).To(Equal("1.0.0"))
			Expect(alpha.Commit).To(Equal(commits["1.0.0"]))
			Expect(alpha.Ref).To(Equal("master"))
		})

		Context("with a skill pinned at an older version", func() {
			BeforeEach(func() {
				succeed("install", sourceURL, "alpha@1.0.0", "-p", project)
			})

			It("does not count it as an update", func() {
				// when
				code, out, _ := run("check", "-p", project, "--exit-code")

				// then
				Expect(code).To(Equal(0), "pinned skills do not count as updates")
				Expect(out).To(ContainSubstring("pinned (newer version available)"))
			})

			It("skips it on update", func() {
				// when
				code, out, errOut := run("update", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("nothing to update"))
				Expect(errOut).To(ContainSubstring("skipping alpha: pinned at 1.0.0"))
			})

			It("unpins and updates it with --unpin", func() {
				// when
				code, out, errOut := run("update", "alpha", "--unpin", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("updated alpha (version 2.0.0)"))
				alpha := projectEntry("alpha")
				Expect(alpha.Pinned).To(BeFalse())
				Expect(alpha.Commit).To(Equal(commits["2.0.0"]))
			})

			It("keeps the pin when the skill is installed again without a version", func() {
				// when
				code, out, errOut := run("install", sourceURL, "alpha", "-p", project, "--force")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(errOut).To(ContainSubstring("alpha is pinned at 1.0.0 and stays there"))
				Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0)"))
				Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
			})

			It("replaces the pin when installing from another ref", func() {
				// given
				head, err := repo.Head()
				Expect(err).NotTo(HaveOccurred())
				Expect(os.WriteFile(filepath.Join(origin, ".git", "refs", "heads", "dev"), []byte(head.Hash().String()+"\n"), 0o644)).To(Succeed())

				// when
				code, out, errOut := run("install", sourceURL, "alpha", "--ref", "dev", "-p", project, "--force")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(errOut).NotTo(ContainSubstring("stays there"))
				Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
			})

			It("unpins skills named @latest with --all", func() {
				// when
				code, out, errOut := run("install", sourceURL, "--all", "alpha@latest", "-p", project, "--force")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
			})

			It("shares one history between --versions and installs", func() {
				// when
				code, _, errOut := run("install", sourceURL, "alpha", "--versions")

				// then
				Expect(code).To(Equal(0), errOut)
				histories, _ := filepath.Glob(filepath.Join(filepath.Dir(configDir), "cache", "repos", "*.history"))
				Expect(histories).To(HaveLen(1))
			})

			Context("with local changes", func() {
				BeforeEach(func() {
					Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/alpha/notes.md": "mine"})).To(Succeed())
				})

				It("reports them on check", func() {
					// when
					_, out, _ := run("check", "-p", project)

					// then
					Expect(out).To(ContainSubstring("pinned (newer version available, locally modified)"))
					Expect(out).NotTo(ContainSubstring("updating overwrites"), "update does not touch pinned skills")
				})

				It("protects them on update --unpin", func() {
					// when
					code, _, errOut := run("update", "alpha", "--unpin", "-p", project)

					// then
					Expect(code).To(Equal(0))
					Expect(errOut).To(ContainSubstring("skipping alpha: it was modified locally"))
					Expect(filepath.Join(project, ".claude", "skills", "alpha", "notes.md")).To(BeAnExistingFile())
				})
			})

			It("removes the pin when installing @latest", func() {
				// when
				code, out, errOut := run("install", sourceURL, "alpha@latest", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
			})
		})

		It("updates the history for versions after keeping a pin", func() {
			// given
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "1.0.0"),
			}, "version beta")).To(Succeed())
			succeed("install", sourceURL, "alpha@1.0.0", "-p", project)
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "2.0.0"),
			}, "bump beta")).To(Succeed())

			// when
			code, out, errOut := run("install", sourceURL, "alpha", "beta@2.0.0", "-p", project, "--force")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed beta (pinned at 2.0.0)"))
		})

		It("decides tracking per skill", func() {
			// when
			code, _, errOut := run("install", sourceURL, "alpha@1.0.0", "beta", "-p", project, "--track", "hash")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("alpha is pinned, using version tracking"))
			Expect(projectEntry("beta").Tracking).To(Equal(lock.TrackHash))
		})

		It("does not call an older version the latest when the skill lost its version", func() {
			// given
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", ""),
			}, "drop version")).To(Succeed())

			// when
			code, out, errOut := run("install", sourceURL, "alpha", "--versions")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("2.0.0"))
			Expect(out).NotTo(ContainSubstring("(latest)"))
		})

		It("unpins a skill pinned at the latest version", func() {
			// given
			succeed("install", sourceURL, "alpha@2.0.0", "-p", project)

			// when
			code, out, _ := run("update", "alpha", "--unpin", "-p", project)

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("unpinned alpha"))
		})

		It("installs older versions from a local repository", func() {
			// when
			code, out, errOut := run("install", origin, "skills/alpha@1.0.0", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("pinned at 1.0.0"))
		})

		It("rejects --all with a version", func() {
			// when
			code, _, errOut := run("install", sourceURL, "--all", "alpha@1.0.0", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--all"))
		})
	})

	It("lists skills that were not installed by faehigkeiten", func() {
		// given
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "", ""),
		})).To(Succeed())

		// when
		code, out, _ := run("list", "-p", project)

		// then
		Expect(code).To(Equal(0))
		Expect(out).To(MatchRegexp(`handmade\s+not managed\s+-\s+claude-code`))
	})

	Describe("adopt", func() {
		BeforeEach(func() {
			seedOrigin()
		})

		Context("with a copy identical to its source", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
				})).To(Succeed())
			})

			It("finds the source automatically", func() {
				// when
				code, out, errOut := run("adopt", "alpha", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("adopted alpha from origin (version 1.0.0)"))
			})

			It("stops listing it as unmanaged", func() {
				// given
				succeed("adopt", "alpha", "-p", project)

				// when
				_, out, _ := run("list", "-p", project)

				// then
				Expect(out).To(MatchRegexp(`alpha\s+version 1.0.0`))
				Expect(out).NotTo(ContainSubstring("not managed"))
			})

			It("reports it as up to date", func() {
				// given
				succeed("adopt", "alpha", "-p", project)

				// when
				code, _, _ := run("check", "-p", project, "--exit-code")

				// then
				Expect(code).To(Equal(0))
			})
		})

		Context("with a copy that differs from upstream", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/beta/SKILL.md": testutil.SkillMD("beta", "edited locally", ""),
				})).To(Succeed())
			})

			adopt := func() (int, string, string) {
				return run("adopt", "beta", "-p", project, "--from", origin, "-t", "version")
			}

			It("hash-tracks it when upstream has no version", func() {
				// when
				code, out, errOut := adopt()

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(errOut).To(ContainSubstring("using hash tracking"))
				Expect(out).To(ContainSubstring("(hash "))
			})

			It("reports an update", func() {
				// given
				adoptCode, _, adoptErr := adopt()
				Expect(adoptCode).To(Equal(0), adoptErr)

				// when
				code, _, _ := run("check", "-p", project, "--exit-code")

				// then
				Expect(code).To(Equal(10))
			})

			It("replaces the copy with upstream on update", func() {
				// given
				adoptCode, _, adoptErr := adopt()
				Expect(adoptCode).To(Equal(0), adoptErr)

				// when
				code, _, _ := run("update", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "beta", "SKILL.md"))).To(ContainSubstring("Unversioned"))
			})
		})

		Context("with copies for several agents", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
					".agents/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "edited for codex", "1.0.0"),
				})).To(Succeed())
			})

			It("checks every copy with --all", func() {
				// when
				code, _, errOut := run("adopt", "--all", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("alpha differs from its only source"))
			})

			It("skips copies of managed skills with --all", func() {
				// given
				succeed("adopt", "alpha", "-p", project)
				Expect(testutil.WriteFiles(project, map[string]string{
					".gemini/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "stray copy", ""),
				})).To(Succeed())

				// when
				code, _, errOut := run("adopt", "--all", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("no unmanaged skills"))
				Expect(errOut).NotTo(ContainSubstring("skipping"))
			})
		})

		It("returns the real error for a single named skill", func() {
			// given
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			})).To(Succeed())

			// when
			code, _, errOut := run("adopt", "alpha", "--from", origin, "--path", "skills/nope", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`skill "skills/nope" not found`))
			Expect(errOut).NotTo(ContainSubstring("could not be adopted"))
		})

		Context("with a skill no repository has", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "", ""),
				})).To(Succeed())
			})

			It("explains how to adopt it without a source", func() {
				// when
				code, _, errOut := run("adopt", "mine", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--local"))
			})

			It("adopts it as local only", func() {
				// when
				code, out, _ := run("adopt", "mine", "-p", project, "--local")

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("local only"))
			})

			It("explains unknown skills", func() {
				// when
				code, _, errOut := run("adopt", "nope", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring(`no unmanaged skill named "nope"`))
			})
		})

		Context("with several unmanaged skills", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
					".claude/skills/beta/SKILL.md":  testutil.SkillMD("beta", "edited locally", ""),
					".claude/skills/mine/SKILL.md":  testutil.SkillMD("mine", "", ""),
				})).To(Succeed())
			})

			It("rejects skill names together with --all", func() {
				// when
				code, _, errOut := run("adopt", "alpha", "--all", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--all"))
				Expect(lockedNames()).To(BeEmpty())
			})

			It("adopts all it can resolve with --all and explains the others", func() {
				// when
				code, out, errOut := run("adopt", "--all", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(out).To(ContainSubstring("adopted alpha from origin"))
				// beta differs from upstream: not adopted from it without being named
				Expect(errOut).To(ContainSubstring("skipping beta: beta differs from its only source"))
				Expect(errOut).To(ContainSubstring("faehigkeiten adopt beta --project " + project + " --from " + origin + " --path skills/beta"))
				Expect(errOut).To(ContainSubstring("skipping mine"))
				Expect(errOut).To(ContainSubstring("2 of 3 skill(s) could not be adopted"))
				Expect(lockedNames()).To(ContainElement("alpha"))
				Expect(lockedNames()).NotTo(ContainElement("beta"))
				Expect(errOut).To(ContainSubstring("faehigkeiten adopt beta --project " + project + " --local"))
			})

			It("rejects --ref with --all but without --from", func() {
				// when
				code, _, errOut := run("adopt", "--all", "--ref", "main", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--ref can only be used with --all together with --from"))
			})

			It("checks explicit sources with --all too", func() {
				// when
				code, _, errOut := run("adopt", "--all", "--from", origin, "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("skipping beta: beta differs from its only source"))
				Expect(lockedNames()).NotTo(ContainElement("beta"))
			})

			It("adopts a differing copy from its source once it is named", func() {
				// when
				code, out, errOut := run("adopt", "beta", "beta", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("adopted beta from origin (hash "))
			})

			It("adopts all of them without a source with --all --local", func() {
				// when
				code, out, errOut := run("adopt", "--all", "--local", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("adopted mine (local only"))
				Expect(out).To(Equal("adopted alpha (local only, untracked)\n" +
					"adopted beta (local only, untracked)\n" +
					"adopted mine (local only, untracked)\n"))
			})

			Context("with alpha and beta adopted from their source", func() {
				BeforeEach(func() {
					succeed("adopt", "alpha", "-p", project)
					succeed("adopt", "beta", "beta", "-p", project)
				})

				It("adopts only the remaining skill without a source with --all --local", func() {
					// when
					code, out, errOut := run("adopt", "--all", "--local", "-p", project)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("adopted mine (local only, untracked)\n"))
					Expect(projectEntry("alpha").Source).To(Equal(origin))
					Expect(projectEntry("beta").Source).To(Equal(origin))
					Expect(projectEntry("mine").Source).To(BeEmpty())
				})
			})
		})
	})

	Describe("updating", func() {
		BeforeEach(func() {
			succeed("install", origin, "alpha", "-p", project)
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.1.0"),
			}, "bump")).To(Succeed())
		})

		Context("a locally modified skill", func() {
			var local string

			BeforeEach(func() {
				local = filepath.Join(project, ".claude", "skills", "alpha", "NOTES.md")
				Expect(os.WriteFile(local, []byte("my notes"), 0o644)).To(Succeed())
			})

			It("warns about it on check", func() {
				// when
				_, out, _ := run("check", "-p", project)

				// then
				Expect(out).To(ContainSubstring("locally modified, updating overwrites your changes"))
			})

			It("skips it with a warning", func() {
				// when
				code, _, errOut := run("update", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(errOut).To(ContainSubstring("warning: skipping alpha: it was modified locally"))
				Expect(local).To(BeAnExistingFile())
			})

			It("overwrites it with --force", func() {
				// when
				code, out, errOut := run("update", "-p", project, "--force")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(errOut).To(ContainSubstring("warning: overwrote local changes to alpha"))
				Expect(out).To(ContainSubstring("updated alpha (version 1.1.0)"))
				Expect(local).NotTo(BeAnExistingFile())
			})
		})

		Context("a skill that cannot be checked", func() {
			BeforeEach(func() {
				Expect(os.RemoveAll(origin)).To(Succeed())
			})

			It("makes check exit non-zero", func() {
				// when
				code, out, _ := run("check", "-p", project, "--exit-code")

				// then
				Expect(code).To(Equal(1))
				Expect(out).To(ContainSubstring("error:"))
			})

			It("makes update exit non-zero", func() {
				// when
				code, _, errOut := run("update", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("alpha:"))
			})
		})

		It("rejects skills that are not installed", func() {
			// when
			code, _, errOut := run("update", "nope", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("skill nope is not installed"))
		})
	})

	It("installs globally", func() {
		// when
		code, _, errOut := run("install", origin, "alpha", "-g")

		// then
		Expect(code).To(Equal(0), errOut)
		Expect(filepath.Join(home, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
		Expect(filepath.Join(configDir, lock.GlobalFileName)).To(BeAnExistingFile())
	})

	Describe("repositories", func() {
		It("adds a repository", func() {
			// when
			code, out, _ := run("repo", "add", "me/skills", "--ref", "dev")

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("https://github.com/me/skills"))
		})

		Context("with a repository added", func() {
			BeforeEach(func() {
				succeed("repo", "add", "me/skills", "--ref", "dev")
			})

			It("rejects adding it again", func() {
				// when
				code, _, errOut := run("repo", "add", "me/skills")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("already"))
			})

			It("lists it with the built-in repositories", func() {
				// when
				_, out, _ := run("repo", "list")

				// then
				Expect(out).To(ContainSubstring("custom"))
				Expect(out).To(ContainSubstring("anthropics/skills"))
			})

			It("removes it", func() {
				// when
				code, _, _ := run("repo", "remove", "me/skills")

				// then
				Expect(code).To(Equal(0))
			})
		})
	})

	Describe("favourites", func() {
		It("reports that there are none", func() {
			// when
			code, out, _ := run("favourite", "list")

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(Equal("no favourites\n"))
		})

		It("adds skills by name or path", func() {
			// when
			code, out, errOut := run("fav", "add", origin, "alpha", "skills/beta")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("added alpha\nadded beta\n"))
		})

		Context("with favourites", func() {
			BeforeEach(func() {
				succeed("fav", "add", origin, "alpha", "skills/beta")
			})

			It("reports skills that are favourites already", func() {
				// when
				_, out, _ := run("fav", "add", origin, "alpha")

				// then
				Expect(out).To(ContainSubstring("alpha is already a favourite"))
			})

			It("lists them", func() {
				// when
				_, out, _ := run("fav", "ls")

				// then
				Expect(out).To(MatchRegexp(`alpha\s+\S+\s+skills/alpha`))
				Expect(out).To(MatchRegexp(`beta\s+\S+\s+skills/beta`))
			})

			It("removes them by name, ignoring case", func() {
				// when
				code, out, errOut := run("fav", "rm", origin, "ALPHA")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("removed alpha\n"))
				appConfig, err := config.Load()
				Expect(err).NotTo(HaveOccurred())
				Expect(appConfig.FavouriteList()).To(Equal([]config.Favourite{{Name: "beta", URL: origin, Path: "skills/beta"}}))
			})

			It("rejects skills that are not favourites", func() {
				// given
				succeed("fav", "rm", origin, "ALPHA")

				// when
				code, _, errOut := run("fav", "rm", origin, "alpha")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("not a favourite"))
				appConfig, err := config.Load()
				Expect(err).NotTo(HaveOccurred())
				Expect(appConfig.FavouriteList()).To(Equal([]config.Favourite{{Name: "beta", URL: origin, Path: "skills/beta"}}))
			})
		})

		Context("with several favourites of the same name", func() {
			BeforeEach(func() {
				appConfig, err := config.Load()
				Expect(err).NotTo(HaveOccurred())
				appConfig.AddFavourite(config.Favourite{Name: "pdf", URL: origin, Path: "a/pdf"})
				appConfig.AddFavourite(config.Favourite{Name: "pdf", URL: origin, Path: "b/pdf"})
				Expect(appConfig.Save()).To(Succeed())
			})

			It("asks for the path", func() {
				// when
				code, _, errOut := run("fav", "rm", origin, "pdf")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("name one by its path: a/pdf, b/pdf"))
			})

			It("removes one by its path", func() {
				// when
				code, out, errOut := run("fav", "rm", origin, "b/pdf/")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("removed pdf\n"))
			})

			It("removes one by name once it is the only one", func() {
				// given
				succeed("fav", "rm", origin, "b/pdf/")

				// when
				code, _, errOut := run("fav", "rm", origin, "pdf")

				// then
				Expect(code).To(Equal(0), errOut)
			})
		})

		It("rejects skills missing from the source", func() {
			// when
			code, _, errOut := run("fav", "add", origin, "gamma")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`"gamma" not found`))
		})

		Context("filtering lists", func() {
			BeforeEach(func() {
				succeed("fav", "add", origin, "beta")
			})

			It("filters the skills of a source", func() {
				// when
				_, out, _ := run("install", origin, "--list", "--favourites")

				// then
				Expect(out).To(ContainSubstring("beta"))
				Expect(out).NotTo(ContainSubstring("alpha"))
			})

			It("needs --list to filter the skills of a source", func() {
				// when
				code, _, errOut := run("install", origin, "--favourites")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--favourites needs --list"))
			})

			It("reports that no favourite is installed", func() {
				// when
				_, out, _ := run("list", "-p", project, "--favourites")

				// then
				Expect(out).To(Equal("no favourite skills installed\n"))
			})

			It("filters installed skills", func() {
				// given
				succeed("install", origin, "--all", "-p", project, "-a", "claude-code")

				// when
				_, out, _ := run("list", "-p", project, "--favourites")

				// then
				Expect(out).To(ContainSubstring("beta"))
				Expect(out).NotTo(ContainSubstring("alpha"))
			})

			It("filters search results", func() {
				// given
				seedOrigin()

				// when
				code, out, errOut := run("search", "skill", "--favourites")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("beta"))
				Expect(out).NotTo(ContainSubstring("alpha"))
			})

			It("cannot filter remote search results", func() {
				// given
				seedOrigin()

				// when
				code, _, errOut := run("search", "skill", "--favourites", "--remote")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("cannot be combined"))
			})
		})
	})

	Describe("bundles", func() {
		bundle := func(name string) config.Bundle {
			GinkgoHelper()
			appConfig, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			saved, ok := appConfig.Bundle(name)
			Expect(ok).To(BeTrue(), "bundle %s", name)
			return saved
		}
		savedBundles := func() []config.Bundle {
			GinkgoHelper()
			appConfig, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			return appConfig.BundleList()
		}

		It("reports that there are none", func() {
			// when
			code, out, _ := run("bundle", "list")

			// then
			Expect(code).To(Equal(0))
			Expect(out).To(Equal("no bundles\n"))
		})

		It("creates a bundle when adding skills to it", func() {
			// when
			code, out, errOut := run("bundle", "add", "go-starter", origin, "alpha", "skills/beta")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("created bundle go-starter\nadded alpha (latest)\nadded beta (latest)\n"))
		})

		Context("with a bundle", func() {
			BeforeEach(func() {
				succeed("bundle", "add", "go-starter", origin, "alpha", "skills/beta")
			})

			It("updates versions and reports skills it has already, ignoring the case of its name", func() {
				// when
				code, out, errOut := run("bundle", "add", "Go-Starter", origin, "alpha@1.0.0", "beta")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("updated alpha (pinned at 1.0.0)\nbeta is already in Go-Starter\n"))
			})

			Context("with a pinned skill", func() {
				BeforeEach(func() {
					succeed("bundle", "add", "Go-Starter", origin, "alpha@1.0.0", "beta")
				})

				It("shows its skills", func() {
					// when
					code, out, _ := run("bundle", "show", "go-starter")

					// then
					Expect(code).To(Equal(0))
					Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\S+\s+-\s+skills/alpha`))
					Expect(out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta`))
				})

				It("removes skills by name, ignoring case", func() {
					// when
					code, out, errOut := run("bundle", "rm", "go-starter", "BETA")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("removed beta\n"))
					Expect(bundle("go-starter").Skills).To(Equal([]config.BundleSkill{{Name: "alpha", URL: origin, Path: "skills/alpha", Version: "1.0.0"}}))
				})
			})

			It("lists it with its description", func() {
				// given
				succeed("bundle", "describe", "go-starter", "My Go skills")

				// when
				_, out, _ := run("bundle", "ls")

				// then
				Expect(out).To(MatchRegexp(`go-starter\s+2\s+-\s+My Go skills`))
			})

			It("rejects removing skills it does not have", func() {
				// given
				succeed("bundle", "rm", "go-starter", "BETA")

				// when
				code, _, errOut := run("bundle", "rm", "go-starter", "beta")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("beta is not in bundle go-starter"))
				Expect(savedBundles()).To(HaveExactElements(HaveField("Skills", Equal([]config.BundleSkill{{Name: "alpha", URL: origin, Path: "skills/alpha"}}))))
			})

			It("renames it", func() {
				// when
				code, out, errOut := run("bundle", "rename", "go-starter", "go")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("renamed bundle go-starter to go\n"))
			})

			Context("once renamed", func() {
				BeforeEach(func() {
					succeed("bundle", "rename", "go-starter", "go")
				})

				It("deletes it", func() {
					// when
					code, out, errOut := run("bundle", "delete", "go")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("deleted bundle go\n"))
				})

				It("reports it as not found once deleted", func() {
					// given
					succeed("bundle", "delete", "go")

					// when
					code, _, errOut := run("bundle", "show", "go")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("bundle not found: go"))
				})
			})
		})

		It("creates empty bundles", func() {
			// when
			code, out, errOut := run("bundle", "create", "web", "-d", "Frontend")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("created bundle web\n"))
		})

		Context("with an empty bundle", func() {
			BeforeEach(func() {
				succeed("bundle", "create", "web", "-d", "Frontend")
			})

			It("shows that it has no skills", func() {
				// when
				_, out, _ := run("bundle", "show", "web")

				// then
				Expect(out).To(Equal("bundle web has no skills\n"))
			})

			It("rejects creating it again", func() {
				// when
				code, _, errOut := run("bundle", "create", "web")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("bundle already exists"))
			})

			It("refuses to install it", func() {
				// when
				code, _, errOut := run("bundle", "install", "web", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("has no skills"))
			})

			DescribeTable("rejects bad input to add",
				func(arguments func() []string) {
					// when
					code, _, errOut := run(arguments()...)

					// then
					Expect(code).To(Equal(1), "%v", arguments())
					Expect(errOut).NotTo(BeEmpty())
					Expect(bundle("web").Skills).To(BeEmpty())
				},
				Entry("an invalid bundle name", func() []string { return []string{"bundle", "add", "bad name", origin, "alpha"} }),
				Entry("no skills", func() []string { return []string{"bundle", "add", "web", origin} }),
				Entry("a project", func() []string { return []string{"bundle", "add", "web", origin, "alpha", "-p", project} }),
				Entry("--ref with --installed", func() []string { return []string{"bundle", "add", "web", "--installed", "--ref", "main"} }),
				Entry("a skill missing from the source", func() []string { return []string{"bundle", "add", "web", origin, "gamma"} }),
				Entry("an unknown version", func() []string { return []string{"bundle", "add", "web", origin, "alpha@9.9.9"} }),
			)

			It("explains unknown versions", func() {
				// when
				_, _, errOut := run("bundle", "add", "web", origin, "alpha@9.9.9")

				// then
				Expect(errOut).To(ContainSubstring("version 9.9.9 of alpha not found (available: 1.0.0)"))
				Expect(bundle("web").Skills).To(BeEmpty())
			})
		})

		It("removes nothing and reports nothing when one of the skills is not in the bundle", func() {
			// given
			succeed("bundle", "add", "go", origin, "alpha", "beta")

			// when
			code, out, errOut := run("bundle", "rm", "go", "alpha", "typo")

			// then
			Expect(code).To(Equal(1))
			Expect(out).To(BeEmpty())
			Expect(errOut).To(ContainSubstring("typo is not in bundle go"))
			Expect(bundle("go").Skills).To(HaveLen(2))
		})

		It("finds skills added upstream since the source was last fetched", func() {
			// given
			url := testutil.FileURL(origin) // cloned into the cache, unlike a local directory
			succeed("bundle", "add", "go", url, "alpha")
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/gamma/SKILL.md": testutil.SkillMD("gamma", "New", "")}, "add gamma")).To(Succeed())

			// when
			code, out, errOut := run("bundle", "add", "go", url, "gamma")

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("added gamma (latest)\n"))
		})

		Context("with skills of the same name from several sources", func() {
			var other string

			BeforeEach(func() {
				other = filepath.Join(filepath.Dir(origin), "other")
				_, err := testutil.InitRepo(other, map[string]string{"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Other", "")})
				Expect(err).NotTo(HaveOccurred())
				succeed("bundle", "add", "b", origin, "alpha")
				succeed("bundle", "add", "b", other, "alpha")
			})

			It("asks for the source or path", func() {
				// when
				code, _, errOut := run("bundle", "rm", "b", "alpha")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("several skills in b match alpha"))
			})

			It("removes the skill of the source given", func() {
				// when
				code, _, errOut := run("bundle", "rm", "b", "alpha", "--from", other)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(bundle("b").Skills).To(Equal([]config.BundleSkill{{Name: "alpha", URL: origin, Path: "skills/alpha"}}))
			})
		})

		Context("installing a bundle", func() {
			installBundle := func(extra ...string) (int, string, string) {
				return run(append([]string{"bundle", "install", "go", "-p", project, "-a", "claude-code"}, extra...)...)
			}

			BeforeEach(func() {
				Expect(testutil.Commit(repo, origin, map[string]string{"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0")}, "v2")).To(Succeed())
				succeed("bundle", "add", "go", origin, "alpha@1.0.0", "beta")
			})

			It("installs its skills and records it in the lockfile", func() {
				// when
				code, out, errOut := installBundle()

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0) for claude-code"))
				Expect(out).To(ContainSubstring("installed beta (untracked) for claude-code"))
				alpha := projectEntry("alpha")
				Expect(alpha.Pinned).To(BeTrue())
				Expect(alpha.Bundles).To(Equal([]string{"go"}))
				Expect(projectEntry("beta").Bundles).To(Equal([]string{"go"}))
			})

			Context("once installed", func() {
				BeforeEach(func() {
					code, _, errOut := installBundle()
					Expect(code).To(Equal(0), errOut)
				})

				It("lists the bundle of each skill", func() {
					// when
					_, out, _ := run("list", "-p", project)

					// then
					Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+-\s+claude-code\s+go\s`))
				})

				It("keeps the bundle when a skill is installed again", func() {
					// given
					succeed("install", origin, "beta", "-p", project, "-a", "claude-code")

					// when
					_, out, _ := run("list", "-p", project, "--bundle", "GO")

					// then
					Expect(out).To(ContainSubstring("alpha"))
					Expect(out).To(ContainSubstring("beta"), "installing again keeps the bundle")
				})

				It("reports bundles without installed skills", func() {
					// when
					_, out, _ := run("list", "-p", project, "--bundle", "web")

					// then
					Expect(out).To(Equal("no skills of bundle web installed\n"))
				})

				It("hash-tracks unversioned skills when version tracking is asked for", func() {
					// when
					code, _, errOut := installBundle("-t", "version")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(errOut).To(ContainSubstring("beta has no version, using hash tracking"))
					Expect(install.Describe(projectEntry("alpha"))).To(Equal("pinned at 1.0.0"))
				})
			})
		})

		It("installs the rest of a bundle when some skills fail", func() {
			// given
			succeed("bundle", "add", "go", origin, "alpha", "beta")
			// Local directories are used in place, so removing the file is enough.
			Expect(os.Remove(filepath.Join(origin, "skills", "beta", "SKILL.md"))).To(Succeed())

			// when
			code, out, errOut := run("bundle", "install", "go", "-p", project, "-a", "claude-code")

			// then
			Expect(code).To(Equal(1))
			Expect(out).To(ContainSubstring("installed alpha"))
			Expect(errOut).To(ContainSubstring("skipping beta: skill beta not found"))
			Expect(errOut).To(ContainSubstring("1 of 2 skill(s) could not be installed"))
			Expect(projectLock().Skills).To(HaveLen(1))
		})

		Context("adding installed skills", func() {
			BeforeEach(func() {
				succeed("install", origin, "alpha@1.0.0", "beta", "-p", project, "-a", "claude-code")
				Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "Mine", "")})).To(Succeed())
				succeed("adopt", "mine", "--local", "-p", project)
			})

			It("adds every installed skill with a source", func() {
				// when
				code, out, errOut := run("bundle", "add", "from-api", "--installed", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("created bundle from-api\nadded alpha (pinned at 1.0.0)\nadded beta (latest)\n"))
				Expect(errOut).To(ContainSubstring("skipping mine: it is local only"))
			})

			It("rejects local-only skills", func() {
				// when
				code, _, errOut := run("bundle", "add", "x", "--installed", "-p", project, "mine")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("no installed skills with a source"))
			})

			It("rejects skills that are not managed", func() {
				// when
				code, _, errOut := run("bundle", "add", "x", "--installed", "-p", project, "gamma")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring(`no skill named "gamma" is managed`))
			})

			It("adds the installed skills named", func() {
				// when
				code, out, errOut := run("bundle", "add", "x", "--installed", "-p", project, "beta")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("added beta"))
				Expect(bundle("x").Skills).To(HaveLen(1))
			})
		})

		Context("exporting and importing", func() {
			var file string

			BeforeEach(func() {
				succeed("bundle", "add", "go", origin, "alpha@1.0.0")
				file = filepath.Join(project, "go.yaml")
			})

			It("exports a bundle", func() {
				// when
				code, out, errOut := run("bundle", "export", "go")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("name: go\nskills:\n  - name: alpha\n    url: " + origin + "\n    path: skills/alpha\n    version: 1.0.0\n"))
			})

			It("exports a bundle to a file", func() {
				// when
				code, out, errOut := run("bundle", "export", "go", "-o", file)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("exported go to " + file + "\n"))
			})

			Context("with an exported bundle", func() {
				BeforeEach(func() {
					succeed("bundle", "export", "go", "-o", file)
				})

				It("refuses to replace the bundle", func() {
					// when
					code, _, errOut := run("bundle", "import", file)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("pass --force to replace it or --name"))
				})

				It("imports it under another name", func() {
					// when
					code, out, errOut := run("bundle", "import", file, "--name", "go-copy")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("imported bundle go-copy (1 skills)\n"))
					Expect(bundle("go-copy").Skills).To(Equal(bundle("go").Skills))
				})

				It("replaces the bundle with --force", func() {
					// given
					Expect(os.WriteFile(file, []byte("name: go\nskills: []\n"), 0o644)).To(Succeed())

					// when
					code, _, errOut := run("bundle", "import", file, "--force")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(bundle("go").Skills).To(BeEmpty())
				})

				It("rejects files without a name", func() {
					// given
					Expect(os.WriteFile(file, []byte("skills: []\n"), 0o644)).To(Succeed())

					// when
					code, _, errOut := run("bundle", "import", file)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("no name"))
				})
			})
		})

		Describe("writing bundle repositories", func() {
			var dir string

			readFile := func() string {
				GinkgoHelper()
				data, err := os.ReadFile(filepath.Join(dir, ".bundle.yaml"))
				Expect(err).NotTo(HaveOccurred())
				return string(data)
			}
			repoCmd := func(args ...string) (int, string, string) {
				return run(append([]string{"bundle", "repo", "-C", dir}, args...)...)
			}
			repoSucceed := func(args ...string) {
				GinkgoHelper()
				code, _, errOut := repoCmd(args...)
				Expect(code).To(Equal(0), errOut)
			}

			BeforeEach(func() {
				dir = filepath.Join(filepath.Dir(origin), "team-bundle")
			})

			It("sets up a bundle directory", func() {
				// when
				code, out, errOut := run("bundle", "repo", "init", dir, "-d", "Team skills")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(HavePrefix("created .bundle.yaml with bundle team-bundle in " + dir + "\nnext:\n"))
				Expect(filepath.Join(dir, "skills")).To(BeADirectory())
			})

			Context("once set up", func() {
				BeforeEach(func() {
					succeed("bundle", "repo", "init", dir, "-d", "Team skills")
				})

				It("refuses to set it up again", func() {
					// when
					code, _, errOut := repoCmd("init")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("already has a bundle file"))
				})

				It("creates a skill in it and adds it", func() {
					// when
					code, out, errOut := repoCmd("skill", "ours", "-d", "Our conventions")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("created skills/ours/SKILL.md\nadded ours (latest)\n"))
				})

				It("adds skills of other sources", func() {
					// when
					code, out, errOut := repoCmd("add", origin, "alpha@1.0.0", "skills/beta")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("added alpha (pinned at 1.0.0)\nadded beta (latest)\n"))
				})

				It("reports skills it lists already", func() {
					// given
					repoSucceed("add", origin, "alpha@1.0.0", "skills/beta")

					// when
					code, out, errOut := repoCmd("add", origin, "alpha@1.0.0")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("alpha is already in team-bundle\n"))
				})

				It("rejects versions that do not exist", func() {
					// given
					before := readFile()

					// when
					code, _, errOut := repoCmd("add", origin, "alpha@9.0.0")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("version 9.0.0 of alpha not found"))
					Expect(readFile()).To(Equal(before))
				})

				It("explains how to name a bundle once there are several", func() {
					// when
					code, out, errOut := repoCmd("create", "web", "-d", "Frontend")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal(".bundle.yaml now lists several bundles: those linked to it without naming one must name team-bundle, as <repository>#team-bundle\ncreated bundle web\n"))
				})

				Context("with skills and a second bundle", func() {
					BeforeEach(func() {
						repoSucceed("skill", "ours", "-d", "Our conventions")
						repoSucceed("add", origin, "alpha@1.0.0", "skills/beta")
						repoSucceed("create", "web", "-d", "Frontend")
					})

					It("asks which bundle to add to", func() {
						// given
						before := readFile()

						// when
						code, _, errOut := repoCmd("add", "--local")

						// then
						Expect(code).To(Equal(1))
						Expect(errOut).To(ContainSubstring("defines several bundles (team-bundle, web): name one with --bundle"))
						Expect(readFile()).To(Equal(before))
					})

					It("adds the skills of the repository itself with --local", func() {
						// when
						code, out, errOut := repoCmd("add", "-b", "web", "--local")

						// then
						Expect(code).To(Equal(0), errOut)
						Expect(out).To(Equal("added ours (latest)\n"))
					})

					Context("with the skills of the repository in both bundles", func() {
						BeforeEach(func() {
							repoSucceed("add", "-b", "web", "--local")
						})

						It("reports that there are no more to add", func() {
							// when
							code, _, errOut := repoCmd("add", "-b", "web", "--local")

							// then
							Expect(code).To(Equal(1))
							Expect(errOut).To(ContainSubstring("web lists every skill of the repository already"))
						})

						It("removes skills of the bundle named", func() {
							// when
							code, out, errOut := repoCmd("remove", "-b", "team-bundle", "beta")

							// then
							Expect(code).To(Equal(0), errOut)
							Expect(out).To(Equal("removed beta\n"))
							Expect(readFile()).To(Equal("# Bundle file of a faehigkeiten bundle repository, see\n" +
								"# https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories\n\n" +
								"bundles:\n" +
								"  - name: team-bundle\n    description: Team skills\n    skills:\n" +
								"      - name: ours\n        path: skills/ours\n" +
								"      - name: alpha\n        url: ../origin\n        path: skills/alpha\n        version: 1.0.0\n" +
								"  - name: web\n    description: Frontend\n    skills:\n" +
								"      - name: ours\n        path: skills/ours\n"))
						})

						Context("and a skill removed", func() {
							BeforeEach(func() {
								repoSucceed("remove", "-b", "team-bundle", "beta")
							})

							It("shows its bundles", func() {
								// when
								code, out, errOut := repoCmd("show")

								// then
								Expect(code).To(Equal(0), errOut)
								Expect(out).To(HavePrefix("bundle team-bundle: Team skills\n"))
								Expect(out).To(MatchRegexp(`ours\s+latest\s+\(this repository\)\s+-\s+skills/ours`))
								Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\.\./origin\s+-\s+skills/alpha`))
								Expect(out).To(ContainSubstring("\n\nbundle web: Frontend\n"))
							})

							Context("after renaming, describing and deleting bundles", func() {
								BeforeEach(func() {
									succeed("bundle", "repo", "-C", dir, "rename", "team-bundle", "team")
									succeed("bundle", "repo", "-C", dir, "describe", "web", "")
									succeed("bundle", "repo", "-C", dir, "delete", "web")
								})

								It("checks the result", func() {
									// when
									code, out, errOut := repoCmd("check")

									// then
									Expect(code).To(Equal(0), errOut)
									Expect(out).To(Equal("checked 1 bundle(s) with 2 skill(s): ok\n"))
								})

								It("is installed from the directory by others", func() {
									// when
									code, _, errOut := run("bundle", "install", dir+"#team", "-p", project, "-a", "claude-code")

									// then
									Expect(code).To(Equal(0), errOut)
									Expect(projectLock().Skills).To(HaveLen(2))
								})
							})
						})
					})
				})
			})

			It("reports problems with check and exits with status 1 on errors", func() {
				// given
				succeed("bundle", "repo", "init", dir, "--name", "team")
				Expect(os.WriteFile(filepath.Join(dir, ".bundle.yaml"), []byte("name: team\nskills:\n  - {name: gone, path: skills/gone}\n"), 0o644)).To(Succeed())
				Expect(testutil.WriteFiles(dir, map[string]string{"skills/extra/SKILL.md": testutil.SkillMD("extra", "E", "")})).To(Succeed())

				// when
				code, out, _ := repoCmd("check", "--offline")

				// then
				Expect(code).To(Equal(1))
				Expect(out).To(Equal("error: bundle team: gone: skill gone not found in team-bundle\n" +
					"warning: extra: skills/extra is in no bundle\n" +
					"checked 1 bundle(s) with 1 skill(s) offline: 1 error(s), 1 warning(s)\n"))
			})

			Context("in a git repository", func() {
				var bundleGitRepo *git.Repository

				BeforeEach(func() {
					var err error
					bundleGitRepo, err = testutil.InitRepo(dir, map[string]string{"README.md": "team\n"})
					Expect(err).NotTo(HaveOccurred())
					succeed("bundle", "repo", "init", dir, "--name", "go")
				})

				It("only writes remote sources", func() {
					// when
					code, _, errOut := repoCmd("add", origin, "alpha")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("is on this machine, and team-bundle is a git repository that others clone"))
				})

				Context("with a saved bundle", func() {
					BeforeEach(func() {
						succeed("bundle", "create", "starter", "-d", "Starter")
					})

					It("needs an origin remote to link it", func() {
						// when
						code, _, errOut := repoCmd("publish", "starter", "--link")

						// then
						Expect(code).To(Equal(1))
						Expect(errOut).To(ContainSubstring("has no origin remote"))
					})

					Context("and an origin remote", func() {
						BeforeEach(func() {
							_, err := bundleGitRepo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{"https://github.com/team/bundles"}})
							Expect(err).NotTo(HaveOccurred())
						})

						It("publishes the bundle and links it to the repository", func() {
							// when
							code, out, errOut := repoCmd("publish", "starter", "--link")

							// then
							Expect(code).To(Equal(0), errOut)
							Expect(out).To(Equal(".bundle.yaml now lists several bundles: those linked to it without naming one must name go, as <repository>#go\n" +
								"published bundle starter to .bundle.yaml (0 skills)\n" +
								"bundle starter now comes from team/bundles#starter: commit and push .bundle.yaml before installing it\n"))
							Expect(bundle("starter")).To(Equal(config.Bundle{Name: "starter", Source: "https://github.com/team/bundles", RepoBundle: "starter"}))
						})

						It("does not publish a linked bundle again", func() {
							// given
							repoSucceed("publish", "starter", "--link")

							// when
							code, _, errOut := repoCmd("publish", "starter")

							// then
							Expect(code).To(Equal(1))
							Expect(errOut).To(ContainSubstring("comes from team/bundles#starter already"))
						})
					})
				})
			})

			Context("publishing a saved bundle into a new directory", func() {
				BeforeEach(func() {
					succeed("bundle", "add", "go-starter", origin, "alpha@1.0.0")
				})

				It("writes the bundle file", func() {
					// when
					code, out, errOut := repoCmd("publish", "go-starter")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("published bundle go-starter to .bundle.yaml (1 skills)\n"))
					Expect(readFile()).To(HaveSuffix("name: go-starter\nskills:\n  - name: alpha\n    url: ../origin\n    path: skills/alpha\n    version: 1.0.0\n"))
				})

				It("refuses to replace a published bundle without --force", func() {
					// given
					repoSucceed("publish", "go-starter")

					// when
					code, _, errOut := repoCmd("publish", "go-starter")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("pass --force"))
				})

				It("replaces a published bundle with --force", func() {
					// given
					repoSucceed("publish", "go-starter")

					// when
					code, _, errOut := repoCmd("publish", "go-starter", "-f")

					// then
					Expect(code).To(Equal(0), errOut)
				})
			})
		})

		Describe("bundle repositories", func() {
			var bundleDir, bundleURL string
			var bundleRepo *git.Repository

			BeforeEach(func() {
				bundleDir = filepath.Join(filepath.Dir(origin), "team-bundle")
				var err error
				bundleRepo, err = testutil.InitRepo(bundleDir, map[string]string{
					".bundle.yaml": "name: team\ndescription: Team skills\nskills:\n" +
						"  - {name: ours, path: skills/ours}\n" +
						"  - {name: alpha, source: " + origin + ", path: skills/alpha, version: 1.0.0}\n",
					"skills/ours/SKILL.md": testutil.SkillMD("ours", "Ours", "1.0.0"),
				})
				Expect(err).NotTo(HaveOccurred())
				bundleURL = testutil.FileURL(bundleDir) // cloned into the cache, unlike a local directory
			})

			It("links a bundle repository", func() {
				// when
				code, out, errOut := run("bundle", "import", bundleURL)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("imported bundle team from " + source.DisplayName(bundleURL) + " (2 skills)\n"))
				Expect(bundle("team")).To(Equal(config.Bundle{Name: "team", Source: bundleURL}))
			})

			Context("once linked", func() {
				installTeam := func() (int, string, string) {
					return run("bundle", "install", "team", "-p", project, "-a", "claude-code")
				}

				BeforeEach(func() {
					succeed("bundle", "import", bundleURL)
				})

				It("lists it with its source", func() {
					// when
					_, out, _ := run("bundle", "list")

					// then
					Expect(out).To(MatchRegexp(`team\s+-\s+` + regexp.QuoteMeta(source.DisplayName(bundleURL))))
				})

				It("shows its skills", func() {
					// when
					code, out, errOut := run("bundle", "show", "team")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle team from "))
					Expect(out).To(MatchRegexp(`ours\s+latest\s+\S+\s+-\s+skills/ours`))
					Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+origin\s+-\s+skills/alpha`))
				})

				It("refuses to add skills to it", func() {
					// when
					code, _, errOut := run("bundle", "add", "team", origin, "beta")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("linked bundle team comes from"))
				})

				It("refuses to remove skills from it", func() {
					// when
					code, _, errOut := run("bundle", "rm", "team", "ours")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("change its skills in the bundle file there"))
				})

				It("rejects --ref when installing it", func() {
					// when
					code, _, errOut := run("bundle", "install", "team", "--ref", "main", "-p", project)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("--ref only applies to bundle repositories"))
				})

				It("installs its skills", func() {
					// when
					code, out, errOut := installTeam()

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("installed ours (version 1.0.0) for claude-code"))
					Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0) for claude-code"))
					Expect(lockedNames()).To(ContainElement("ours"))
					ours := projectEntry("ours")
					Expect(ours.Source).To(Equal(bundleURL))
					Expect(ours.Path).To(Equal("skills/ours"))
					Expect(ours.Bundles).To(Equal([]string{"team"}))
					Expect(filepath.Join(project, ".claude", "skills", "ours", "SKILL.md")).To(BeAnExistingFile())
				})

				It("follows changes of the bundle file", func() {
					// given
					installCode, _, installErr := installTeam()
					Expect(installCode).To(Equal(0), installErr)
					Expect(testutil.Commit(bundleRepo, bundleDir, map[string]string{
						".bundle.yaml": "skills:\n  - {name: beta, url: " + origin + ", path: skills/beta}\n",
					}, "beta")).To(Succeed())

					// when
					code, out, errOut := installTeam()

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("installed beta (untracked) for claude-code\n"))
				})

				It("exports the link", func() {
					// when
					_, out, _ := run("bundle", "export", "team")

					// then
					Expect(out).To(Equal("name: team\nsource: " + bundleURL + "\n"))
				})
			})

			Context("without importing it", func() {
				It("shows it", func() {
					// when
					code, out, errOut := run("bundle", "show", bundleDir)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle team from team-bundle\n"))
				})

				It("installs it and saves nothing", func() {
					// when
					code, out, errOut := run("bundle", "install", bundleDir, "-p", project, "-a", "claude-code")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("installed ours"))
					ours := projectEntry("ours")
					Expect(ours.Source).To(Equal(bundleDir))
					Expect(ours.Bundles).To(Equal([]string{"team"}))
					Expect(savedBundles()).To(BeEmpty(), "nothing is saved")
				})

				It("rejects repositories without a bundle file", func() {
					// when
					code, _, errOut := run("bundle", "install", origin, "-p", project)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("is not a bundle repository"))
				})
			})

			Describe("with several bundles", func() {
				BeforeEach(func() {
					Expect(testutil.Commit(bundleRepo, bundleDir, map[string]string{
						".bundle.yaml": "bundles:\n" +
							"  - name: go\n    description: Go services\n    skills:\n      - {name: ours, path: skills/ours}\n" +
							"  - name: web\n    skills:\n      - {name: alpha, url: " + origin + ", path: skills/alpha}\n      - {name: beta, url: " + origin + ", path: skills/beta}\n",
					}, "several")).To(Succeed())
				})

				It("needs a bundle named to import it under another name", func() {
					// when
					code, _, errOut := run("bundle", "import", bundleURL, "--name", "x")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("--name needs a single bundle, and"))
					Expect(errOut).To(ContainSubstring("name one as " + bundleURL + "#<bundle>"))
				})

				It("imports all of them", func() {
					// given
					from := source.DisplayName(bundleURL)

					// when
					code, out, errOut := run("bundle", "import", bundleURL)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("imported bundle go from " + from + "#go (1 skills)\nimported bundle web from " + from + "#web (2 skills)\n"))
					Expect(bundle("go")).To(Equal(config.Bundle{Name: "go", Source: bundleURL, RepoBundle: "go"}))
				})

				It("lists the imported bundles with the bundle they come from", func() {
					// given
					succeed("bundle", "import", bundleURL)

					// when
					_, out, _ := run("bundle", "list")

					// then
					Expect(out).To(MatchRegexp(`web\s+-\s+` + regexp.QuoteMeta(source.DisplayName(bundleURL)+"#web")))
				})

				It("imports the one named under another name", func() {
					// when
					code, out, errOut := run("bundle", "import", bundleURL+"#web", "--name", "frontend")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("imported bundle frontend from " + source.DisplayName(bundleURL) + "#web (2 skills)\n"))
				})

				It("rejects bundles the file does not define", func() {
					// when
					code, _, errOut := run("bundle", "import", bundleURL+"#rust")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("defines no bundle rust (it has go, web)"))
				})

				It("installs the skills of the bundle imported", func() {
					// given
					succeed("bundle", "import", bundleURL+"#web", "--name", "frontend")

					// when
					code, out, errOut := run("bundle", "install", "frontend", "-p", project, "-a", "claude-code")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("installed alpha"))
					Expect(out).To(ContainSubstring("installed beta"))
					Expect(projectEntry("alpha").Bundles).To(Equal([]string{"frontend"}))
				})

				It("shows them without importing", func() {
					// when
					code, out, errOut := run("bundle", "show", bundleDir)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle repository team-bundle defines 2 bundles; show one with " + bundleDir + "#<bundle>\n"))
					Expect(out).To(MatchRegexp(`go\s+1\s+Go services`))
					Expect(out).To(MatchRegexp(`web\s+2\s`))
				})

				It("shows the one named without importing", func() {
					// when
					code, out, errOut := run("bundle", "show", bundleDir+"#web")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle web from team-bundle#web\n"))
					Expect(out).To(ContainSubstring("skills/beta"))
				})

				It("needs a bundle named to install without importing", func() {
					// when
					code, _, errOut := run("bundle", "install", bundleDir, "-p", project)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("defines several bundles (go, web)"))
				})

				It("installs the one named without importing", func() {
					// when
					code, out, errOut := run("bundle", "install", bundleDir+"#go", "-p", project, "-a", "claude-code")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("installed ours (version 1.0.0) for claude-code\n"))
					Expect(projectEntry("ours").Bundles).To(Equal([]string{"go"}))
				})
			})

			Context("with a saved bundle of the same name", func() {
				BeforeEach(func() {
					succeed("bundle", "create", "team")
				})

				It("refuses to replace it", func() {
					// when
					code, _, errOut := run("bundle", "import", bundleDir)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("pass --force to replace it or --name"))
				})

				It("imports under another name", func() {
					// when
					code, out, errOut := run("bundle", "import", bundleDir, "--name", "ours")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("imported bundle ours from team-bundle"))
				})

				It("reports files that do not exist", func() {
					// given
					missing := filepath.Join(project, "missing.yaml")

					// when
					code, _, errOut := run("bundle", "import", missing)

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring(missing + " does not exist"))
				})

				It("does not take a relative path for owner/repo", func() {
					// when
					code, _, errOut := run("bundle", "import", "exports/team.yaml")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("exports/team.yaml does not exist"), "not cloned as owner/repo")
				})

				It("rejects --ref for bundle files", func() {
					// given
					file := filepath.Join(project, "b.yaml")
					Expect(os.WriteFile(file, []byte("name: x\nskills: []\n"), 0o644)).To(Succeed())

					// when
					code, _, errOut := run("bundle", "import", file, "--ref", "main")

					// then
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("--ref only applies to bundle repositories"))
				})
			})
		})
	})

	It("lists agents", func() {
		// when
		_, out, _ := run("agents")

		// then
		Expect(out).To(ContainSubstring("claude-code"))
		Expect(out).To(ContainSubstring(".github/skills"))
	})

	Describe("the skills CLI lockfile", func() {
		var shared string

		BeforeEach(func() {
			shared = filepath.Join(project, skillslock.ProjectFileName)
		})

		// writeShared records alpha at the head of origin, as "npx skills add"
		// does, with the given content hash.
		writeShared := func(hash string) {
			head, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(shared, []byte(`{"version":2,"skills":{"alpha":{
				"source":"`+testutil.FileURL(origin)+`","sourceUrl":"`+testutil.FileURL(origin)+`","sourceType":"git",
				"commit":"`+head.Hash().String()+`","skillPath":"skills/alpha/SKILL.md","computedHash":"`+hash+`"}}}`), 0o644)).To(Succeed())
		}

		alphaHash := func() string {
			dir := GinkgoT().TempDir()
			Expect(testutil.WriteFiles(dir, map[string]string{"SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0")})).To(Succeed())
			computed, err := skillslock.Hash(dir)
			Expect(err).NotTo(HaveOccurred())
			return computed
		}

		recorded := func() map[string]skillslock.Entry {
			GinkgoHelper()
			sharedLock, err := skillslock.Load(shared, skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			return sharedLock.Skills
		}

		shortenAcquireTimeout := func() {
			timeout := skillslock.AcquireTimeout
			skillslock.AcquireTimeout = 50 * time.Millisecond
			DeferCleanup(func() { skillslock.AcquireTimeout = timeout })
		}

		Context("with a skill it records that is not installed", func() {
			BeforeEach(func() {
				writeShared(alphaHash())
			})

			It("lists it as missing with a hint to restore it", func() {
				// when
				code, out, errOut := run("list", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(MatchRegexp(`alpha\s+missing`))
				Expect(out).To(ContainSubstring(`run "faehigkeiten install --project`))
			})

			It("restores it", func() {
				// when
				code, out, errOut := run("install", "-p", project, "--frozen")

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("restored alpha (version 1.0.0) for claude-code, agents"))
				Expect(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
				Expect(filepath.Join(project, ".agents", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
				Expect(recorded()["alpha"].ComputedHash).To(Equal(alphaHash()), "unchanged by the restore")
			})

			Context("once restored", func() {
				BeforeEach(func() {
					succeed("install", "-p", project, "--frozen")
				})

				It("reports that every skill is installed", func() {
					// when
					code, out, _ := run("install", "-p", project)

					// then
					Expect(code).To(Equal(0))
					Expect(out).To(ContainSubstring("every skill in the lockfile is installed"))
				})

				It("removes it from it", func() {
					// when
					code, _, errOut := run("remove", "alpha", "-p", project)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(recorded()).To(BeEmpty())
				})
			})
		})

		It("refuses to restore skills that differ with --frozen", func() {
			// given
			writeShared("0000")

			// when
			code, _, errOut := run("install", "-p", project, "--frozen")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("alpha differs from the content recorded in skills-lock.json"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeADirectory())
		})

		Context("while it is locked at times", func() {
			busy := func() { Expect(os.WriteFile(shared+".lock", nil, 0o644)).To(Succeed()) } // as if npx skills held it
			free := func() { Expect(os.Remove(shared + ".lock")).To(Succeed()) }

			BeforeEach(func() {
				Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
				shortenAcquireTimeout()
			})

			It("keeps an install that could not be recorded for the next run", func() {
				// given
				busy()

				// when
				code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")

				// then
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("locked by another process"))
				Expect(errOut).To(ContainSubstring("will be shared with the next one"))
				Expect(recorded()).To(BeEmpty())
			})

			Context("after an install that could not be recorded", func() {
				BeforeEach(func() {
					busy()
					code, _, _ := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
					Expect(code).To(Equal(1))
					free()
				})

				It("lists the change that is not recorded yet", func() {
					// when
					code, out, errOut := run("list", "-p", project)

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(MatchRegexp(`alpha\s`))
					Expect(errOut + out).To(ContainSubstring("1 change(s) not yet in skills-lock.json"))
				})

				It("records it with the next install", func() {
					// when
					code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")

					// then
					Expect(code).To(Equal(0), errOut)
					Expect(recorded()).To(HaveKey("alpha"))
				})
			})

			It("keeps a removal that could not be recorded for the next run", func() {
				// given
				succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
				busy()

				// when
				code, _, _ := run("remove", "alpha", "-p", project)

				// then
				Expect(code).To(Equal(1))
				Expect(recorded()).To(HaveKey("alpha"))
			})

			It("records a removal that could not be recorded with the next restore", func() {
				// given
				succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
				busy()
				removeCode, _, _ := run("remove", "alpha", "-p", project)
				Expect(removeCode).To(Equal(1))
				free()

				// when
				code, out, errOut := run("install", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("every skill in the lockfile is installed"))
				Expect(recorded()).To(BeEmpty())
				Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeADirectory())
			})
		})

		Context("adopting while it is locked", func() {
			BeforeEach(func() {
				Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
				})).To(Succeed())
				shortenAcquireTimeout()
				Expect(os.WriteFile(shared+".lock", nil, 0o644)).To(Succeed())
			})

			It("lists what it adopted", func() {
				// when
				code, out, errOut := run("adopt", "alpha", "-p", project, "--from", origin)

				// then
				Expect(code).To(Equal(1))
				Expect(out).To(ContainSubstring("adopted alpha"))
				Expect(errOut).To(ContainSubstring("will be shared with the next one"))
			})

			It("manages what it adopted", func() {
				// given
				adoptCode, _, _ := run("adopt", "alpha", "-p", project, "--from", origin)
				Expect(adoptCode).To(Equal(1))

				// when
				_, out, _ := run("list", "-p", project)

				// then
				Expect(out).NotTo(ContainSubstring("not managed"))
			})
		})

		It("lists the tracking it changed when the skills lockfile is busy", func() {
			// given
			Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
			succeed("install", origin, "alpha", "-p", project, "-a", "claude-code")
			shortenAcquireTimeout()
			Expect(os.WriteFile(shared+".lock", nil, 0o644)).To(Succeed())

			// when
			code, out, errOut := run("track", "hash", "alpha", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(out).To(MatchRegexp(`alpha: version 1.0.0 → hash [0-9a-f]+`))
			Expect(errOut).To(ContainSubstring("will be shared with the next one"))
			Expect(projectEntry("alpha").Tracking).To(Equal(lock.TrackHash))
		})

		It("rejects install options that need a source when restoring", func() {
			// when
			code, _, errOut := run("install", "-p", project, "--all")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("without a source"))
		})

		It("rejects --frozen with a source", func() {
			// when
			code, _, errOut := run("install", origin, "alpha", "-p", project, "--frozen")

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--frozen is only used without a source"))
		})

		Context("with an installed skill", func() {
			BeforeEach(func() {
				succeed("install", origin, "beta", "-p", project, "-a", "claude-code")
			})

			It("is created with init --skills-lock and gets the installed skills", func() {
				// when
				code, out, errOut := run("init", "--skills-lock", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("created " + shared))
				Expect(filepath.Join(project, ".agents", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())
				Expect(recorded()["beta"].SkillPath).To(Equal("skills/beta/SKILL.md"))
				Expect(recorded()["beta"].SourceType).To(Equal(skillslock.TypeLocal))
			})

			It("reports that it exists already on another init --skills-lock", func() {
				// given
				succeed("init", "--skills-lock", "-p", project)

				// when
				code, out, _ := run("init", "--skills-lock", "-p", project)

				// then
				Expect(code).To(Equal(0))
				Expect(out).To(ContainSubstring("already exists"))
				Expect(out).NotTo(ContainSubstring("recorded"))
			})

			It("shares skills installed before the skills CLI joined with init --skills-lock", func() {
				// given
				Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())

				// when
				code, out, errOut := run("init", "--skills-lock", "-p", project)

				// then
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("already exists"))
				Expect(out).To(ContainSubstring("recorded 1 skill(s) in skills-lock.json"))
				Expect(recorded()).To(HaveKey("beta"))
			})
		})

		It("lists skills it cannot manage", func() {
			// given
			Expect(os.WriteFile(shared, []byte(`{"version":2,"skills":{"docs":{"source":"https://example.com","sourceType":"well-known","computedHash":"x"}}}`), 0o644)).To(Succeed())

			// when
			code, out, errOut := run("list", "-p", project)

			// then
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`docs\s+skills CLI only`))
		})

		It("refuses lockfiles of a newer skills CLI", func() {
			// given
			Expect(os.WriteFile(shared, []byte(`{"version":9,"skills":{}}`), 0o644)).To(Succeed())

			// when
			code, _, errOut := run("list", "-p", project)

			// then
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("please upgrade faehigkeiten"))
		})
	})

	It("rejects unknown agents", func() {
		// when
		code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "vim")

		// then
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring(`unknown agent "vim"`))
	})
})
