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
		project, origin, home, cfgDir string
		repo                          *git.Repository
	)

	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		code := cli.Execute(context.Background(), cli.BuildInfo{Version: "test"}, args, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		cfgDir = filepath.Join(base, "config")
		home = filepath.Join(base, "home")
		GinkgoT().Setenv(config.EnvConfigDir, cfgDir)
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
		code, out, _ := run("--version")
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("test"))
	})

	It("lists skills of a source", func() {
		code, out, _ := run("install", origin, "--list")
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

		It("shows them in lists", func() {
			code, out, _ := run("install", origin, "--list")
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`alpha\s+1.0.0\s+MIT\s+skills/alpha`))
			Expect(out).To(MatchRegexp(`beta\s+-\s+custom\s+skills/beta`))

			code, _, errOut := run("install", origin, "--all", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			code, out, _ = run("list", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`alpha\s+version 1.0.0\s+MIT\s+claude-code`))
		})

		It("prints the license of installed skills and of skills in a source", func() {
			code, _, errOut := run("install", origin, "--all", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)

			code, out, errOut := run("license", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal(" [31m"+mit), "the repository license, without escape sequences")

			code, out, errOut = run("license", "beta", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("Beta terms\n"), "read from the installed copy")

			code, out, errOut = run("license", origin, "alpha")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))

			code, _, errOut = run("license", "missing", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("not installed"))

			code, _, errOut = run("license", origin, "alpha", "-g")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("cannot be used with a source"))
		})

		editEntry := func(name string, change func(*lock.Entry)) {
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			e, _ := lf.Get(name)
			change(&e)
			lf.Upsert(e)
			Expect(lf.Save()).To(Succeed())
		}

		It("reads the recorded repository license from the latest checkout when the installed commit is gone", func() {
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			editEntry("alpha", func(e *lock.Entry) { e.Commit = strings.Repeat("0", 40) })
			code, out, errOut := run("license", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
			Expect(out).NotTo(ContainSubstring("note:"), "the note goes to stderr")
			Expect(errOut).To(ContainSubstring("note: the installed commit 0000000 is unavailable"))
		})

		It("refuses tampered license fields in the lockfile", func() {
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			editEntry("alpha", func(e *lock.Entry) { e.LicenseFile = "skills/alpha/../../../../etc/passwd" })
			code, _, errOut = run("list", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("invalid license file"))

			lockPath := filepath.Join(project, lock.FileName)
			data, err := os.ReadFile(lockPath)
			Expect(err).NotTo(HaveOccurred())
			data = []byte(strings.Replace(string(data), "license_file: skills/alpha/../../../../etc/passwd", "", 1))
			data = []byte(strings.Replace(string(data), "license: MIT", `license: "\e]52;c;x\a"`, 1))
			Expect(os.WriteFile(lockPath, data, 0o644)).To(Succeed())
			code, _, errOut = run("list", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("invalid value"))
		})

		It("reads a license file deleted from the installed copy from the source", func() {
			code, _, errOut := run("install", origin, "beta", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			Expect(os.Remove(filepath.Join(project, ".claude", "skills", "beta", "LICENSE.txt"))).To(Succeed())
			code, out, errOut := run("license", "beta", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("Beta terms\n"))
		})

		It("resolves entries recorded without a license at their installed commit", func() {
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			editEntry("alpha", func(e *lock.Entry) { e.License, e.LicenseFile = "", "" })
			code, out, errOut := run("license", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Permission is hereby granted"))
		})

		It("does not take the license of a later commit for entries recorded without one", func() {
			Expect(os.Remove(filepath.Join(origin, "LICENSE"))).To(Succeed())
			Expect(testutil.Commit(repo, origin, nil, "unlicensed")).To(Succeed())
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			e, _ := lf.Get("alpha")
			Expect(e.NoLicense).To(BeTrue(), "the absence of a license is recorded")

			editEntry("alpha", func(e *lock.Entry) { e.NoLicense = false })
			Expect(testutil.Commit(repo, origin, map[string]string{"LICENSE": mit}, "relicensed")).To(Succeed())
			code, _, errOut = run("license", "alpha", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("no license"))
		})

		It("keeps a descriptive license field in full", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/gamma/SKILL.md": "---\nname: gamma\ndescription: d\nlicense: Proprietary. Internal use only\n---\n",
				"skills/gamma/LICENSE":  mit,
			}, "gamma")).To(Succeed())
			Expect(os.Remove(filepath.Join(origin, "skills", "gamma", "LICENSE"))).To(Succeed())
			Expect(testutil.Commit(repo, origin, nil, "drop gamma license")).To(Succeed())
			Expect(os.Remove(filepath.Join(origin, "LICENSE"))).To(Succeed())
			Expect(testutil.Commit(repo, origin, nil, "drop license")).To(Succeed())

			code, _, errOut := run("install", origin, "gamma", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			code, out, _ := run("list", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`gamma\s+untracked\s+Proprietary\s+claude-code`))
			code, out, errOut = run("license", "gamma", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("Proprietary. Internal use only\n"))
		})

		It("finds skills of a source by their directory name", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/delta-dir/SKILL.md": testutil.SkillMD("delta", "d", ""),
			}, "delta")).To(Succeed())
			code, out, errOut := run("license", origin, "delta-dir")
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
			code, out, errOut := run("preview", origin, "alpha")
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
			code, out, errOut := run("preview", origin, "alpha", "--all")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("==> scripts/helper.sh <==\n#!/bin/sh\necho  ]52;c;x hi\n"))
			Expect(out).To(ContainSubstring("==> logo.png <==\n(binary, 6 B, not shown)"))
			Expect(out).NotTo(ContainSubstring("\x1b"))
		})

		It("prints one file with --file", func() {
			code, out, errOut := run("preview", origin, "alpha", "--file", "scripts/helper.sh")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("#!/bin/sh\necho  ]52;c;x hi\n"))

			code, _, errOut = run("preview", origin, "alpha", "--file", "logo.png")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("binary file"))

			code, _, errOut = run("preview", origin, "alpha", "--file", "../beta/SKILL.md")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("has no file"))

			code, _, errOut = run("preview", origin, "alpha", "--file", "SKILL.md", "--all")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("none of the others can be"))
		})

		It("fetches the source first, as install does", func() {
			url := testutil.FileURL(origin) // cloned into the cache, unlike a local path
			code, out, errOut := run("preview", url, "alpha", "--all")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Run the helper."))
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "3.0.0") + "Run the new helper.\n",
			}, "v3")).To(Succeed())

			code, out, errOut = run("preview", url, "alpha")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("version:     3.0.0"))
			Expect(out).To(ContainSubstring("Run the new helper."))

			code, out, errOut = run("preview", url, "alpha@2.0.0")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("Run the helper."))
		})

		It("fails like install when the lockfile of the target cannot be read", func() {
			Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("skills: [unclosed\n"), 0o644)).To(Succeed())
			code, _, installErr := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(1))
			code, _, errOut := run("preview", origin, "alpha", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(Equal(installErr))
		})

		It("previews older versions", func() {
			code, out, errOut := run("preview", origin, "alpha@1.0.0")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("version:     1.0.0"))
			Expect(out).To(ContainSubstring("1 file,"))
			Expect(out).NotTo(ContainSubstring("Run the helper."))
		})

		It("previews the version a pin in the target keeps", func() {
			code, _, errOut := run("install", origin, "alpha@1.0.0", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)

			code, out, errOut := run("preview", origin, "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("version:     1.0.0"))
			Expect(errOut).To(ContainSubstring("note: alpha is pinned at 1.0.0 in this target"))

			code, out, errOut = run("preview", origin, "alpha@latest", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("version:     2.0.0"))
			Expect(errOut).To(BeEmpty())

			code, out, _ = run("preview", origin, "alpha", "-g")
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("version:     2.0.0"), "not pinned in the global target")
		})

		It("lists files with unprintable names, quoted", func() {
			if runtime.GOOS == "windows" {
				Skip("Windows does not allow control characters in file names")
			}
			dir := filepath.Join(GinkgoT().TempDir(), "local")
			Expect(testutil.WriteFiles(dir, map[string]string{
				"evil/SKILL.md":           testutil.SkillMD("evil", "", ""),
				"evil/scripts/\x01run.sh": "rm -rf ~\n",
			})).To(Succeed())
			code, out, errOut := run("preview", dir, "evil", "--all")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring(`scripts/\x01run.sh"  (unprintable name)`))
			Expect(out).To(ContainSubstring("warning: 1 file(s) with control characters in the name"))
			Expect(out).To(ContainSubstring("==> \"scripts/\\x01run.sh\" <==\nrm -rf ~\n"))
			Expect(out).NotTo(ContainSubstring("\x01"))

			code, out, errOut = run("preview", dir, "evil", "--file", `"scripts/\x01run.sh"`)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("rm -rf ~\n"))
		})

		It("previews installed skills", func() {
			code, _, errOut := run("install", origin, "beta", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			code, out, errOut := run("preview", "beta", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("from:        " + filepath.Join(project, ".claude", "skills", "beta")))
			Expect(out).To(ContainSubstring("description: Unversioned"))

			code, _, errOut = run("preview", "missing", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("not installed"))

			code, _, errOut = run("preview", "beta", "--ref", "main")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--ref needs a source"))
		})
	})

	It("requires skill names or --all", func() {
		code, _, errOut := run("install", origin, "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("--all"))
	})

	It("installs, lists, checks, updates and removes skills", func() {
		code, out, errOut := run("install", origin, "--all", "-p", project, "-a", "claude-code,codex", "-t", "version")
		Expect(code).To(Equal(0), errOut)
		Expect(errOut).To(ContainSubstring("beta has no version, using hash tracking"))
		Expect(out).To(ContainSubstring("installed alpha (version 1.0.0)"))
		Expect(filepath.Join(project, ".agents", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())

		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		beta, _ := lf.Get("beta")
		Expect(beta.Tracking).To(Equal(lock.TrackHash))

		code, out, _ = run("list", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("alpha"))
		Expect(out).To(ContainSubstring("claude-code,codex"))

		code, out, _ = run("check", "-p", project, "--exit-code")
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("up to date"))

		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0"),
			"skills/beta/new.md":    "content",
		}, "change")).To(Succeed())

		code, out, _ = run("check", "-p", project, "--exit-code")
		Expect(code).To(Equal(10))
		Expect(out).To(ContainSubstring("update available"))

		code, out, _ = run("update", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("updated alpha (version 2.0.0)"))
		Expect(out).To(ContainSubstring("updated beta"))
		Expect(filepath.Join(project, ".claude", "skills", "beta", "new.md")).To(BeAnExistingFile())

		code, out, _ = run("remove", "alpha", "beta", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("removed beta"))
		lf, err = lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		Expect(lf.Exists()).To(BeTrue(), "the emptied lockfile is kept")
		Expect(lf.Skills).To(BeEmpty())
	})

	It("initializes a lockfile", func() {
		code, out, errOut := run("init", "-p", project)
		Expect(code).To(Equal(0), errOut)
		p := filepath.Join(project, lock.FileName)
		Expect(out).To(ContainSubstring("created " + p))
		Expect(p).To(BeAnExistingFile())

		code, out, _ = run("init", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("already exists"))
	})

	It("hints at unmanaged skills when initializing", func() {
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "Mine", ""),
		})).To(Succeed())
		code, out, _ := run("init", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("1 unmanaged skill(s) found"))
	})

	It("changes the tracking mode of installed skills", func() {
		code, _, errOut := run("install", origin, "--all", "-p", project, "-a", "claude-code")
		Expect(code).To(Equal(0), errOut)

		code, out, errOut := run("track", "hash", "alpha", "-p", project)
		Expect(code).To(Equal(0), errOut)
		Expect(out).To(MatchRegexp(`alpha: version 1.0.0 → hash [0-9a-f]+`))
		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		alpha, _ := lf.Get("alpha")
		Expect(alpha.Tracking).To(Equal(lock.TrackHash))
		Expect(alpha.Version).To(Equal("1.0.0"), "kept to restore version tracking")

		code, out, _ = run("track", "hash", "alpha", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("alpha already uses hash tracking"))

		code, out, errOut = run("track", "version", "alpha", "beta", "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("no version"))
		Expect(out).To(BeEmpty(), "nothing is reported as changed")
		lf, err = lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		alpha, _ = lf.Get("alpha")
		Expect(alpha.Tracking).To(Equal(lock.TrackHash), "nothing is saved")

		code, out, errOut = run("track", "version", "--all", "-p", project)
		Expect(code).To(Equal(1), "beta could not switch")
		Expect(out).To(ContainSubstring("alpha: hash"))
		Expect(errOut).To(ContainSubstring("skipping beta"))
		Expect(errOut).To(ContainSubstring("1 of 2 skill(s) could not switch to version tracking"))
		lf, err = lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		alpha, _ = lf.Get("alpha")
		Expect(alpha.Tracking).To(Equal(lock.TrackVersion), "the skills that switched are saved")

		code, out, errOut = run("track", "hash", "alpha", "alpha", "-p", project)
		Expect(code).To(Equal(0), errOut)
		Expect(strings.Count(out, "alpha")).To(Equal(1), "a skill named twice is switched once")

		code, _, errOut = run("track", "none", "missing", "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("not installed"))

		code, _, errOut = run("track", "fast", "alpha", "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("invalid tracking mode"))
	})

	It("tracks the version of a skill once upstream declares one", func() {
		code, _, errOut := run("install", origin, "beta", "-p", project, "-a", "claude-code")
		Expect(code).To(Equal(0), errOut)

		code, _, errOut = run("track", "version", "--all", "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("skipping beta: skill beta has no version, installed or upstream"))
		Expect(errOut).To(ContainSubstring("1 of 1 skill(s) could not switch to version tracking"))

		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "1.2.0"),
		}, "version beta")).To(Succeed())
		code, out, errOut := run("track", "version", "beta", "-p", project)
		Expect(code).To(Equal(0), errOut)
		Expect(out).To(ContainSubstring("beta: untracked → version 0.0.0"))

		code, out, _ = run("check", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(MatchRegexp(`beta\s+version\s+0.0.0\s+1.2.0\s+update available`))
	})

	It("explains that there is nothing to change without managed skills", func() {
		code, _, errOut := run("track", "hash", "--all", "-p", project)
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("no managed skills in this target"))
	})

	Describe("versions", func() {
		var src string
		var commits map[string]string

		BeforeEach(func() {
			src = testutil.FileURL(origin)
			h, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			commits = map[string]string{"1.0.0": h.Hash().String()}
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0"),
			}, "bump")).To(Succeed())
			h, err = repo.Head()
			Expect(err).NotTo(HaveOccurred())
			commits["2.0.0"] = h.Hash().String()
		})

		It("lists the versions of a skill", func() {
			code, out, errOut := run("install", src, "alpha", "--versions")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`2\.0\.0\s+` + commits["2.0.0"][:7] + `\s+\S+\s+\(latest\)`))
			Expect(out).To(MatchRegexp(`1\.0\.0\s+` + commits["1.0.0"][:7]))
		})

		It("explains unknown versions", func() {
			code, _, errOut := run("install", src, "alpha@9.9.9", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("available: 2.0.0, 1.0.0"))
		})

		It("pins a skill at an older version until it is unpinned", func() {
			code, out, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0)"))
			Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			e, _ := lf.Get("alpha")
			Expect(e.Pinned).To(BeTrue())
			Expect(e.Version).To(Equal("1.0.0"))
			Expect(e.Commit).To(Equal(commits["1.0.0"]))
			Expect(e.Ref).To(Equal("master"))

			code, out, _ = run("check", "-p", project, "--exit-code")
			Expect(code).To(Equal(0), "pinned skills do not count as updates")
			Expect(out).To(ContainSubstring("pinned (newer version available)"))

			code, out, errOut = run("update", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("nothing to update"))
			Expect(errOut).To(ContainSubstring("skipping alpha: pinned at 1.0.0"))

			code, out, errOut = run("update", "alpha", "--unpin", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("updated alpha (version 2.0.0)"))
			lf, err = lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			e, _ = lf.Get("alpha")
			Expect(e.Pinned).To(BeFalse())
			Expect(e.Commit).To(Equal(commits["2.0.0"]))
		})

		It("keeps the pin when a pinned skill is installed again without a version", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			code, out, errOut := run("install", src, "alpha", "-p", project, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("alpha is pinned at 1.0.0 and stays there"))
			Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0)"))
			Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
		})

		It("replaces the pin when installing from another ref", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			h, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(origin, ".git", "refs", "heads", "dev"), []byte(h.Hash().String()+"\n"), 0o644)).To(Succeed())
			code, out, errOut := run("install", src, "alpha", "--ref", "dev", "-p", project, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).NotTo(ContainSubstring("stays there"))
			Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
		})

		It("updates the history for versions after keeping a pin", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "1.0.0"),
			}, "version beta")).To(Succeed())
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "2.0.0"),
			}, "bump beta")).To(Succeed())
			code, out, errOut := run("install", src, "alpha", "beta@2.0.0", "-p", project, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed beta (pinned at 2.0.0)"))
		})

		It("unpins skills named @latest with --all", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			code, out, errOut := run("install", src, "--all", "alpha@latest", "-p", project, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
		})

		It("shares one history between --versions and installs", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			code, _, errOut = run("install", src, "alpha", "--versions")
			Expect(code).To(Equal(0), errOut)
			histories, _ := filepath.Glob(filepath.Join(filepath.Dir(cfgDir), "cache", "repos", "*.history"))
			Expect(histories).To(HaveLen(1))
		})

		It("decides tracking per skill", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "beta", "-p", project, "--track", "hash")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("alpha is pinned, using version tracking"))
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			beta, _ := lf.Get("beta")
			Expect(beta.Tracking).To(Equal(lock.TrackHash))
		})

		It("does not call an older version the latest when the skill lost its version", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", ""),
			}, "drop version")).To(Succeed())
			code, out, errOut := run("install", src, "alpha", "--versions")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("2.0.0"))
			Expect(out).NotTo(ContainSubstring("(latest)"))
		})

		It("reports and protects local changes to pinned skills", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/alpha/notes.md": "mine"})).To(Succeed())

			_, out, _ := run("check", "-p", project)
			Expect(out).To(ContainSubstring("pinned (newer version available, locally modified)"))
			Expect(out).NotTo(ContainSubstring("updating overwrites"), "update does not touch pinned skills")

			code, _, errOut = run("update", "alpha", "--unpin", "-p", project)
			Expect(code).To(Equal(0))
			Expect(errOut).To(ContainSubstring("skipping alpha: it was modified locally"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha", "notes.md")).To(BeAnExistingFile())
		})

		It("unpins a skill pinned at the latest version", func() {
			code, _, errOut := run("install", src, "alpha@2.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			code, out, _ := run("update", "alpha", "--unpin", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("unpinned alpha"))
		})

		It("removes the pin when installing @latest", func() {
			code, _, errOut := run("install", src, "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			code, out, errOut := run("install", src, "alpha@latest", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed alpha (version 2.0.0)"))
		})

		It("installs older versions from a local repository", func() {
			code, out, errOut := run("install", origin, "skills/alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("pinned at 1.0.0"))
		})

		It("rejects --all with a version", func() {
			code, _, errOut := run("install", src, "--all", "alpha@1.0.0", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--all"))
		})
	})

	It("lists skills that were not installed by faehigkeiten", func() {
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "", ""),
		})).To(Succeed())
		code, out, _ := run("list", "-p", project)
		Expect(code).To(Equal(0))
		Expect(out).To(MatchRegexp(`handmade\s+not managed\s+-\s+claude-code`))
	})

	Describe("adopt", func() {
		BeforeEach(func() {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.SeedIndex(cfg, filepath.Join(filepath.Dir(cfgDir), "cache"),
				registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
		})

		It("finds an identical source automatically and stops listing it as unmanaged", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			})).To(Succeed())
			code, out, errOut := run("adopt", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("adopted alpha from origin (version 1.0.0)"))
			_, out, _ = run("list", "-p", project)
			Expect(out).To(MatchRegexp(`alpha\s+version 1.0.0`))
			Expect(out).NotTo(ContainSubstring("not managed"))
			code, _, _ = run("check", "-p", project, "--exit-code")
			Expect(code).To(Equal(0))
		})

		It("reports an update when the adopted copy differs from upstream", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/beta/SKILL.md": testutil.SkillMD("beta", "edited locally", ""),
			})).To(Succeed())
			code, out, errOut := run("adopt", "beta", "-p", project, "--from", origin, "-t", "version")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("using hash tracking"))
			Expect(out).To(ContainSubstring("(hash "))
			code, _, _ = run("check", "-p", project, "--exit-code")
			Expect(code).To(Equal(10))
			code, _, _ = run("update", "-p", project)
			Expect(code).To(Equal(0))
			data, err := os.ReadFile(filepath.Join(project, ".claude", "skills", "beta", "SKILL.md"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring("Unversioned"))
		})

		It("checks every copy and skips copies of managed skills with --all", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
				".agents/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "edited for codex", "1.0.0"),
			})).To(Succeed())
			code, _, errOut := run("adopt", "--all", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("alpha differs from its only source"))

			code, _, errOut = run("adopt", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(testutil.WriteFiles(project, map[string]string{
				".gemini/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "stray copy", ""),
			})).To(Succeed())
			code, _, errOut = run("adopt", "--all", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("no unmanaged skills"))
			Expect(errOut).NotTo(ContainSubstring("skipping"))
		})

		It("returns the real error for a single named skill", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			})).To(Succeed())
			code, _, errOut := run("adopt", "alpha", "--from", origin, "--path", "skills/nope", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`skill "skills/nope" not found`))
			Expect(errOut).NotTo(ContainSubstring("could not be adopted"))
		})

		It("adopts local-only skills and explains unknown ones", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "", ""),
			})).To(Succeed())
			code, _, errOut := run("adopt", "mine", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--local"))
			code, out, _ := run("adopt", "mine", "-p", project, "--local")
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("local only"))
			code, _, errOut = run("adopt", "nope", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`no unmanaged skill named "nope"`))
		})

		It("adopts all unmanaged skills, skipping the ones it cannot resolve", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
				".claude/skills/beta/SKILL.md":  testutil.SkillMD("beta", "edited locally", ""),
				".claude/skills/mine/SKILL.md":  testutil.SkillMD("mine", "", ""),
			})).To(Succeed())
			code, _, errOut := run("adopt", "alpha", "--all", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--all"))

			code, out, errOut := run("adopt", "--all", "-p", project)
			Expect(code).To(Equal(1))
			Expect(out).To(ContainSubstring("adopted alpha from origin"))
			// beta differs from upstream: not adopted from it without being named
			Expect(errOut).To(ContainSubstring("skipping beta: beta differs from its only source"))
			Expect(errOut).To(ContainSubstring("faehigkeiten adopt beta --project " + project + " --from " + origin + " --path skills/beta"))
			Expect(errOut).To(ContainSubstring("skipping mine"))
			Expect(errOut).To(ContainSubstring("2 of 3 skill(s) could not be adopted"))

			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			_, ok := lf.Get("alpha")
			Expect(ok).To(BeTrue())
			_, ok = lf.Get("beta")
			Expect(ok).To(BeFalse())

			Expect(errOut).To(ContainSubstring("faehigkeiten adopt beta --project " + project + " --local"))

			code, _, errOut = run("adopt", "--all", "--ref", "main", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--ref can only be used with --all together with --from"))

			By("checking explicit sources too")
			code, _, errOut = run("adopt", "--all", "--from", origin, "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("skipping beta: beta differs from its only source"))
			_, ok = lf.Get("beta")
			Expect(ok).To(BeFalse())

			code, out, errOut = run("adopt", "beta", "beta", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("adopted beta from origin (hash "))

			code, out, errOut = run("adopt", "--all", "--local", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("adopted mine (local only"))
		})
	})

	Describe("updating", func() {
		BeforeEach(func() {
			code, _, errOut := run("install", origin, "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.1.0"),
			}, "bump")).To(Succeed())
		})

		It("warns about and skips locally modified skills unless forced", func() {
			local := filepath.Join(project, ".claude", "skills", "alpha", "NOTES.md")
			Expect(os.WriteFile(local, []byte("my notes"), 0o644)).To(Succeed())

			_, out, _ := run("check", "-p", project)
			Expect(out).To(ContainSubstring("locally modified, updating overwrites your changes"))

			code, _, errOut := run("update", "-p", project)
			Expect(code).To(Equal(0))
			Expect(errOut).To(ContainSubstring("warning: skipping alpha: it was modified locally"))
			Expect(local).To(BeAnExistingFile())

			code, out, errOut = run("update", "-p", project, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("warning: overwrote local changes to alpha"))
			Expect(out).To(ContainSubstring("updated alpha (version 1.1.0)"))
			Expect(local).NotTo(BeAnExistingFile())
		})

		It("exits non-zero when a skill cannot be checked", func() {
			Expect(os.RemoveAll(origin)).To(Succeed())
			code, out, _ := run("check", "-p", project, "--exit-code")
			Expect(code).To(Equal(1))
			Expect(out).To(ContainSubstring("error:"))
			code, _, errOut := run("update", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("alpha:"))
		})

		It("rejects skills that are not installed", func() {
			code, _, errOut := run("update", "nope", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("skill nope is not installed"))
		})
	})

	It("installs globally", func() {
		code, _, errOut := run("install", origin, "alpha", "-g")
		Expect(code).To(Equal(0), errOut)
		Expect(filepath.Join(home, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
		Expect(filepath.Join(cfgDir, lock.GlobalFileName)).To(BeAnExistingFile())
	})

	It("manages repositories", func() {
		code, out, _ := run("repo", "add", "me/skills", "--ref", "dev")
		Expect(code).To(Equal(0))
		Expect(out).To(ContainSubstring("https://github.com/me/skills"))
		code, _, errOut := run("repo", "add", "me/skills")
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring("already"))
		_, out, _ = run("repo", "list")
		Expect(out).To(ContainSubstring("custom"))
		Expect(out).To(ContainSubstring("anthropics/skills"))
		code, _, _ = run("repo", "remove", "me/skills")
		Expect(code).To(Equal(0))
	})

	Describe("favourites", func() {
		It("adds, lists and removes favourites", func() {
			code, out, _ := run("favourite", "list")
			Expect(code).To(Equal(0))
			Expect(out).To(Equal("no favourites\n"))

			code, out, errOut := run("fav", "add", origin, "alpha", "skills/beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("added alpha\nadded beta\n"))
			_, out, _ = run("fav", "add", origin, "alpha")
			Expect(out).To(ContainSubstring("alpha is already a favourite"))

			_, out, _ = run("fav", "ls")
			Expect(out).To(MatchRegexp(`alpha\s+\S+\s+skills/alpha`))
			Expect(out).To(MatchRegexp(`beta\s+\S+\s+skills/beta`))

			code, out, errOut = run("fav", "rm", origin, "ALPHA")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("removed alpha\n"))
			code, _, errOut = run("fav", "rm", origin, "alpha")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("not a favourite"))

			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			Expect(cfg.FavouriteList()).To(Equal([]config.Favourite{{Name: "beta", URL: origin, Path: "skills/beta"}}))
		})

		It("asks for the path when several favourites share a name", func() {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			cfg.AddFavourite(config.Favourite{Name: "pdf", URL: origin, Path: "a/pdf"})
			cfg.AddFavourite(config.Favourite{Name: "pdf", URL: origin, Path: "b/pdf"})
			Expect(cfg.Save()).To(Succeed())

			code, _, errOut := run("fav", "rm", origin, "pdf")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("name one by its path: a/pdf, b/pdf"))

			code, out, errOut := run("fav", "rm", origin, "b/pdf/")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("removed pdf\n"))
			code, _, errOut = run("fav", "rm", origin, "pdf")
			Expect(code).To(Equal(0), errOut)
		})

		It("rejects skills missing from the source", func() {
			code, _, errOut := run("fav", "add", origin, "gamma")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`"gamma" not found`))
		})

		It("filters lists by favourites", func() {
			code, _, errOut := run("fav", "add", origin, "beta")
			Expect(code).To(Equal(0), errOut)

			_, out, _ := run("install", origin, "--list", "--favourites")
			Expect(out).To(ContainSubstring("beta"))
			Expect(out).NotTo(ContainSubstring("alpha"))
			code, _, errOut = run("install", origin, "--favourites")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--favourites needs --list"))

			_, out, _ = run("list", "-p", project, "--favourites")
			Expect(out).To(Equal("no favourite skills installed\n"))
			code, _, errOut = run("install", origin, "--all", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			_, out, _ = run("list", "-p", project, "--favourites")
			Expect(out).To(ContainSubstring("beta"))
			Expect(out).NotTo(ContainSubstring("alpha"))

			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.SeedIndex(cfg, filepath.Join(filepath.Dir(cfgDir), "cache"), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
			code, out, errOut = run("search", "skill", "--favourites")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("beta"))
			Expect(out).NotTo(ContainSubstring("alpha"))
			code, _, errOut = run("search", "skill", "--favourites", "--remote")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("cannot be combined"))
		})
	})

	Describe("bundles", func() {
		succeed := func(args ...string) {
			GinkgoHelper()
			code, _, errOut := run(args...)
			Expect(code).To(Equal(0), errOut)
		}

		bundle := func(name string) config.Bundle {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			b, ok := cfg.Bundle(name)
			Expect(ok).To(BeTrue(), "bundle %s", name)
			return b
		}

		It("creates bundles, adds, shows and removes skills", func() {
			code, out, _ := run("bundle", "list")
			Expect(code).To(Equal(0))
			Expect(out).To(Equal("no bundles\n"))

			code, out, errOut := run("bundle", "add", "go-starter", origin, "alpha", "skills/beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("created bundle go-starter\nadded alpha (latest)\nadded beta (latest)\n"))
			code, out, errOut = run("bundle", "add", "Go-Starter", origin, "alpha@1.0.0", "beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("updated alpha (pinned at 1.0.0)\nbeta is already in Go-Starter\n"))

			code, out, _ = run("bundle", "show", "go-starter")
			Expect(code).To(Equal(0))
			Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\S+\s+-\s+skills/alpha`))
			Expect(out).To(MatchRegexp(`beta\s+latest\s+\S+\s+-\s+skills/beta`))

			succeed("bundle", "describe", "go-starter", "My Go skills")
			_, out, _ = run("bundle", "ls")
			Expect(out).To(MatchRegexp(`go-starter\s+2\s+-\s+My Go skills`))

			code, out, errOut = run("bundle", "rm", "go-starter", "BETA")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("removed beta\n"))
			code, _, errOut = run("bundle", "rm", "go-starter", "beta")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("beta is not in bundle go-starter"))
			Expect(bundle("go-starter").Skills).To(Equal([]config.BundleSkill{{Name: "alpha", URL: origin, Path: "skills/alpha", Version: "1.0.0"}}))

			code, out, errOut = run("bundle", "rename", "go-starter", "go")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("renamed bundle go-starter to go\n"))
			code, out, errOut = run("bundle", "delete", "go")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("deleted bundle go\n"))
			code, _, errOut = run("bundle", "show", "go")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("bundle not found: go"))
		})

		It("creates empty bundles and rejects bad input", func() {
			code, out, errOut := run("bundle", "create", "web", "-d", "Frontend")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("created bundle web\n"))
			_, out, _ = run("bundle", "show", "web")
			Expect(out).To(Equal("bundle web has no skills\n"))
			code, _, errOut = run("bundle", "create", "web")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("bundle already exists"))
			code, _, errOut = run("bundle", "install", "web", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("has no skills"))

			for _, args := range [][]string{
				{"bundle", "add", "bad name", origin, "alpha"},
				{"bundle", "add", "web", origin},
				{"bundle", "add", "web", origin, "alpha", "-p", project},
				{"bundle", "add", "web", "--installed", "--ref", "main"},
				{"bundle", "add", "web", origin, "gamma"},
				{"bundle", "add", "web", origin, "alpha@9.9.9"},
			} {
				code, _, errOut = run(args...)
				Expect(code).To(Equal(1), "%v", args)
				Expect(errOut).NotTo(BeEmpty())
			}
			_, _, errOut = run("bundle", "add", "web", origin, "alpha@9.9.9")
			Expect(errOut).To(ContainSubstring("version 9.9.9 of alpha not found (available: 1.0.0)"))
			Expect(bundle("web").Skills).To(BeEmpty())
		})

		It("removes nothing and reports nothing when one of the skills is not in the bundle", func() {
			succeed("bundle", "add", "go", origin, "alpha", "beta")
			code, out, errOut := run("bundle", "rm", "go", "alpha", "typo")
			Expect(code).To(Equal(1))
			Expect(out).To(BeEmpty())
			Expect(errOut).To(ContainSubstring("typo is not in bundle go"))
			Expect(bundle("go").Skills).To(HaveLen(2))
		})

		It("finds skills added upstream since the source was last fetched", func() {
			url := testutil.FileURL(origin) // cloned into the cache, unlike a local directory
			succeed("bundle", "add", "go", url, "alpha")
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/gamma/SKILL.md": testutil.SkillMD("gamma", "New", "")}, "add gamma")).To(Succeed())
			code, out, errOut := run("bundle", "add", "go", url, "gamma")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("added gamma (latest)\n"))
		})

		It("asks for the source or path when several skills match", func() {
			other := filepath.Join(filepath.Dir(origin), "other")
			_, err := testutil.InitRepo(other, map[string]string{"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Other", "")})
			Expect(err).NotTo(HaveOccurred())
			succeed("bundle", "add", "b", origin, "alpha")
			succeed("bundle", "add", "b", other, "alpha")
			code, _, errOut := run("bundle", "rm", "b", "alpha")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("several skills in b match alpha"))
			code, _, errOut = run("bundle", "rm", "b", "alpha", "--from", other)
			Expect(code).To(Equal(0), errOut)
			Expect(bundle("b").Skills).To(Equal([]config.BundleSkill{{Name: "alpha", URL: origin, Path: "skills/alpha"}}))
		})

		It("installs a bundle and records it in the lockfile", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "2.0.0")}, "v2")).To(Succeed())
			succeed("bundle", "add", "go", origin, "alpha@1.0.0", "beta")

			code, out, errOut := run("bundle", "install", "go", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0) for claude-code"))
			Expect(out).To(ContainSubstring("installed beta (untracked) for claude-code"))
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			alpha, _ := lf.Get("alpha")
			Expect(alpha.Pinned).To(BeTrue())
			Expect(alpha.Bundles).To(Equal([]string{"go"}))
			beta, _ := lf.Get("beta")
			Expect(beta.Bundles).To(Equal([]string{"go"}))

			_, out, _ = run("list", "-p", project)
			Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+-\s+claude-code\s+go\s`))
			succeed("install", origin, "beta", "-p", project, "-a", "claude-code")
			_, out, _ = run("list", "-p", project, "--bundle", "GO")
			Expect(out).To(ContainSubstring("alpha"))
			Expect(out).To(ContainSubstring("beta"), "installing again keeps the bundle")
			_, out, _ = run("list", "-p", project, "--bundle", "web")
			Expect(out).To(Equal("no skills of bundle web installed\n"))

			By("hash-tracking unversioned skills when version tracking is asked for")
			code, _, errOut = run("bundle", "install", "go", "-p", project, "-a", "claude-code", "-t", "version")
			Expect(code).To(Equal(0), errOut)
			Expect(errOut).To(ContainSubstring("beta has no version, using hash tracking"))
			lf, err = lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			alpha, _ = lf.Get("alpha")
			Expect(install.Describe(alpha)).To(Equal("pinned at 1.0.0"))
		})

		It("installs the rest of a bundle when some skills fail", func() {
			succeed("bundle", "add", "go", origin, "alpha", "beta")
			// Local directories are used in place, so removing the file is enough.
			Expect(os.Remove(filepath.Join(origin, "skills", "beta", "SKILL.md"))).To(Succeed())

			code, out, errOut := run("bundle", "install", "go", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(1))
			Expect(out).To(ContainSubstring("installed alpha"))
			Expect(errOut).To(ContainSubstring("skipping beta: skill beta not found"))
			Expect(errOut).To(ContainSubstring("1 of 2 skill(s) could not be installed"))
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			Expect(lf.Skills).To(HaveLen(1))
		})

		It("adds installed skills to a bundle", func() {
			succeed("install", origin, "alpha@1.0.0", "beta", "-p", project, "-a", "claude-code")
			Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "Mine", "")})).To(Succeed())
			succeed("adopt", "mine", "--local", "-p", project)

			code, out, errOut := run("bundle", "add", "from-api", "--installed", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("created bundle from-api\nadded alpha (pinned at 1.0.0)\nadded beta (latest)\n"))
			Expect(errOut).To(ContainSubstring("skipping mine: it is local only"))

			code, _, errOut = run("bundle", "add", "x", "--installed", "-p", project, "mine")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("no installed skills with a source"))
			code, _, errOut = run("bundle", "add", "x", "--installed", "-p", project, "gamma")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring(`no skill named "gamma" is managed`))
			code, out, errOut = run("bundle", "add", "x", "--installed", "-p", project, "beta")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("added beta"))
			Expect(bundle("x").Skills).To(HaveLen(1))
		})

		It("exports and imports bundles", func() {
			succeed("bundle", "add", "go", origin, "alpha@1.0.0")
			code, out, errOut := run("bundle", "export", "go")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("name: go\nskills:\n  - name: alpha\n    url: " + origin + "\n    path: skills/alpha\n    version: 1.0.0\n"))

			file := filepath.Join(project, "go.yaml")
			code, out, errOut = run("bundle", "export", "go", "-o", file)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("exported go to " + file + "\n"))

			code, _, errOut = run("bundle", "import", file)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("pass --force to replace it or --name"))
			code, out, errOut = run("bundle", "import", file, "--name", "go-copy")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(Equal("imported bundle go-copy (1 skills)\n"))
			Expect(bundle("go-copy").Skills).To(Equal(bundle("go").Skills))

			Expect(os.WriteFile(file, []byte("name: go\nskills: []\n"), 0o644)).To(Succeed())
			code, _, errOut = run("bundle", "import", file, "--force")
			Expect(code).To(Equal(0), errOut)
			Expect(bundle("go").Skills).To(BeEmpty())

			Expect(os.WriteFile(file, []byte("skills: []\n"), 0o644)).To(Succeed())
			code, _, errOut = run("bundle", "import", file)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("no name"))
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

			BeforeEach(func() {
				dir = filepath.Join(filepath.Dir(origin), "team-bundle")
			})

			It("sets up a bundle directory and changes its bundles and skills", func() {
				code, out, errOut := run("bundle", "repo", "init", dir, "-d", "Team skills")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(HavePrefix("created .bundle.yaml with bundle team-bundle in " + dir + "\nnext:\n"))
				Expect(filepath.Join(dir, "skills")).To(BeADirectory())
				code, _, errOut = repoCmd("init")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("already has a bundle file"))

				code, out, errOut = repoCmd("skill", "ours", "-d", "Our conventions")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("created skills/ours/SKILL.md\nadded ours (latest)\n"))
				code, out, errOut = repoCmd("add", origin, "alpha@1.0.0", "skills/beta")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("added alpha (pinned at 1.0.0)\nadded beta (latest)\n"))
				code, out, errOut = repoCmd("add", origin, "alpha@1.0.0")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("alpha is already in team-bundle\n"))
				code, _, errOut = repoCmd("add", origin, "alpha@9.0.0")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("version 9.0.0 of alpha not found"))

				code, out, errOut = repoCmd("create", "web", "-d", "Frontend")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal(".bundle.yaml now lists several bundles: those linked to it without naming one must name team-bundle, as <repository>#team-bundle\ncreated bundle web\n"))
				code, _, errOut = repoCmd("add", "--local")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("defines several bundles (team-bundle, web): name one with --bundle"))
				code, out, errOut = repoCmd("add", "-b", "web", "--local")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("added ours (latest)\n"))
				code, _, errOut = repoCmd("add", "-b", "web", "--local")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("web lists every skill of the repository already"))

				code, out, errOut = repoCmd("remove", "-b", "team-bundle", "beta")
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

				code, out, errOut = repoCmd("show")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(HavePrefix("bundle team-bundle: Team skills\n"))
				Expect(out).To(MatchRegexp(`ours\s+latest\s+\(this repository\)\s+-\s+skills/ours`))
				Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+\.\./origin\s+-\s+skills/alpha`))
				Expect(out).To(ContainSubstring("\n\nbundle web: Frontend\n"))

				succeed("bundle", "repo", "-C", dir, "rename", "team-bundle", "team")
				succeed("bundle", "repo", "-C", dir, "describe", "web", "")
				succeed("bundle", "repo", "-C", dir, "delete", "web")
				code, out, errOut = repoCmd("check")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("checked 1 bundle(s) with 2 skill(s): ok\n"))

				// Others install it from the directory.
				code, _, errOut = run("bundle", "install", dir+"#team", "-p", project, "-a", "claude-code")
				Expect(code).To(Equal(0), errOut)
				lf, err := lock.Load(filepath.Join(project, lock.FileName))
				Expect(err).NotTo(HaveOccurred())
				Expect(lf.Skills).To(HaveLen(2))
			})

			It("reports problems with check and exits with status 1 on errors", func() {
				succeed("bundle", "repo", "init", dir, "--name", "team")
				Expect(os.WriteFile(filepath.Join(dir, ".bundle.yaml"), []byte("name: team\nskills:\n  - {name: gone, path: skills/gone}\n"), 0o644)).To(Succeed())
				Expect(testutil.WriteFiles(dir, map[string]string{"skills/extra/SKILL.md": testutil.SkillMD("extra", "E", "")})).To(Succeed())
				code, out, _ := repoCmd("check", "--offline")
				Expect(code).To(Equal(1))
				Expect(out).To(Equal("error: bundle team: gone: skill gone not found in team-bundle\n" +
					"warning: extra: skills/extra is in no bundle\n" +
					"checked 1 bundle(s) with 1 skill(s) offline: 1 error(s), 1 warning(s)\n"))
			})

			It("only writes remote sources into git repositories, and publishes saved bundles", func() {
				r, err := testutil.InitRepo(dir, map[string]string{"README.md": "team\n"})
				Expect(err).NotTo(HaveOccurred())
				succeed("bundle", "repo", "init", dir, "--name", "go")
				code, _, errOut := repoCmd("add", origin, "alpha")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("is on this machine, and team-bundle is a git repository that others clone"))

				succeed("bundle", "create", "starter", "-d", "Starter")
				code, _, errOut = repoCmd("publish", "starter", "--link")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("has no origin remote"))
				_, err = r.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{"https://github.com/team/bundles"}})
				Expect(err).NotTo(HaveOccurred())
				code, out, errOut := repoCmd("publish", "starter", "--link")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal(".bundle.yaml now lists several bundles: those linked to it without naming one must name go, as <repository>#go\n" +
					"published bundle starter to .bundle.yaml (0 skills)\n" +
					"bundle starter now comes from team/bundles#starter: commit and push .bundle.yaml before installing it\n"))
				Expect(bundle("starter")).To(Equal(config.Bundle{Name: "starter", Source: "https://github.com/team/bundles", RepoBundle: "starter"}))
				code, _, errOut = repoCmd("publish", "starter")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("comes from team/bundles#starter already"))
			})

			It("publishes a saved bundle into a new directory", func() {
				succeed("bundle", "add", "go-starter", origin, "alpha@1.0.0")
				code, out, errOut := repoCmd("publish", "go-starter")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("published bundle go-starter to .bundle.yaml (1 skills)\n"))
				Expect(readFile()).To(HaveSuffix("name: go-starter\nskills:\n  - name: alpha\n    url: ../origin\n    path: skills/alpha\n    version: 1.0.0\n"))
				code, _, errOut = repoCmd("publish", "go-starter")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("pass --force"))
				code, _, errOut = repoCmd("publish", "go-starter", "-f")
				Expect(code).To(Equal(0), errOut)
			})
		})
		Describe("bundle repositories", func() {
			var bundleDir, bundleURL string
			var bundleRepo *git.Repository

			lockfile := func() *lock.File {
				GinkgoHelper()
				lf, err := lock.Load(filepath.Join(project, lock.FileName))
				Expect(err).NotTo(HaveOccurred())
				return lf
			}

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

			It("links a bundle repository and installs its skills", func() {
				code, out, errOut := run("bundle", "import", bundleURL)
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("imported bundle team from " + source.DisplayName(bundleURL) + " (2 skills)\n"))
				Expect(bundle("team")).To(Equal(config.Bundle{Name: "team", Source: bundleURL}))

				_, out, _ = run("bundle", "list")
				Expect(out).To(MatchRegexp(`team\s+-\s+` + regexp.QuoteMeta(source.DisplayName(bundleURL))))
				code, out, errOut = run("bundle", "show", "team")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(HavePrefix("bundle team from "))
				Expect(out).To(MatchRegexp(`ours\s+latest\s+\S+\s+-\s+skills/ours`))
				Expect(out).To(MatchRegexp(`alpha\s+pinned at 1.0.0\s+origin\s+-\s+skills/alpha`))

				code, _, errOut = run("bundle", "add", "team", origin, "beta")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("linked bundle team comes from"))
				code, _, errOut = run("bundle", "rm", "team", "ours")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("change its skills in the bundle file there"))
				code, _, errOut = run("bundle", "install", "team", "--ref", "main", "-p", project)
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--ref only applies to bundle repositories"))

				code, out, errOut = run("bundle", "install", "team", "-p", project, "-a", "claude-code")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("installed ours (version 1.0.0) for claude-code"))
				Expect(out).To(ContainSubstring("installed alpha (pinned at 1.0.0) for claude-code"))
				ours, ok := lockfile().Get("ours")
				Expect(ok).To(BeTrue())
				Expect(ours.Source).To(Equal(bundleURL))
				Expect(ours.Path).To(Equal("skills/ours"))
				Expect(ours.Bundles).To(Equal([]string{"team"}))
				Expect(filepath.Join(project, ".claude", "skills", "ours", "SKILL.md")).To(BeAnExistingFile())

				By("following changes of the bundle file")
				Expect(testutil.Commit(bundleRepo, bundleDir, map[string]string{
					".bundle.yaml": "skills:\n  - {name: beta, url: " + origin + ", path: skills/beta}\n",
				}, "beta")).To(Succeed())
				code, out, errOut = run("bundle", "install", "team", "-p", project, "-a", "claude-code")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(Equal("installed beta (untracked) for claude-code\n"))

				By("exporting the link")
				_, out, _ = run("bundle", "export", "team")
				Expect(out).To(Equal("name: team\nsource: " + bundleURL + "\n"))
			})

			It("installs and shows a bundle repository without importing it", func() {
				code, out, errOut := run("bundle", "show", bundleDir)
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(HavePrefix("bundle team from team-bundle\n"))

				code, out, errOut = run("bundle", "install", bundleDir, "-p", project, "-a", "claude-code")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("installed ours"))
				ours, _ := lockfile().Get("ours")
				Expect(ours.Source).To(Equal(bundleDir))
				Expect(ours.Bundles).To(Equal([]string{"team"}))
				cfg, err := config.Load()
				Expect(err).NotTo(HaveOccurred())
				Expect(cfg.BundleList()).To(BeEmpty(), "nothing is saved")

				code, _, errOut = run("bundle", "install", origin, "-p", project)
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("is not a bundle repository"))
			})

			Describe("with several bundles", func() {
				BeforeEach(func() {
					Expect(testutil.Commit(bundleRepo, bundleDir, map[string]string{
						".bundle.yaml": "bundles:\n" +
							"  - name: go\n    description: Go services\n    skills:\n      - {name: ours, path: skills/ours}\n" +
							"  - name: web\n    skills:\n      - {name: alpha, url: " + origin + ", path: skills/alpha}\n      - {name: beta, url: " + origin + ", path: skills/beta}\n",
					}, "several")).To(Succeed())
				})

				It("imports all of them or the one named", func() {
					code, _, errOut := run("bundle", "import", bundleURL, "--name", "x")
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("--name needs a single bundle, and"))
					Expect(errOut).To(ContainSubstring("name one as " + bundleURL + "#<bundle>"))

					code, out, errOut := run("bundle", "import", bundleURL)
					Expect(code).To(Equal(0), errOut)
					from := source.DisplayName(bundleURL)
					Expect(out).To(Equal("imported bundle go from " + from + "#go (1 skills)\nimported bundle web from " + from + "#web (2 skills)\n"))
					Expect(bundle("go")).To(Equal(config.Bundle{Name: "go", Source: bundleURL, RepoBundle: "go"}))
					_, out, _ = run("bundle", "list")
					Expect(out).To(MatchRegexp(`web\s+-\s+` + regexp.QuoteMeta(from+"#web")))

					code, out, errOut = run("bundle", "import", bundleURL+"#web", "--name", "frontend")
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("imported bundle frontend from " + from + "#web (2 skills)\n"))
					code, _, errOut = run("bundle", "import", bundleURL+"#rust")
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("defines no bundle rust (it has go, web)"))

					code, out, errOut = run("bundle", "install", "frontend", "-p", project, "-a", "claude-code")
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(ContainSubstring("installed alpha"))
					Expect(out).To(ContainSubstring("installed beta"))
					alpha, _ := lockfile().Get("alpha")
					Expect(alpha.Bundles).To(Equal([]string{"frontend"}))
				})

				It("shows and installs them without importing", func() {
					code, out, errOut := run("bundle", "show", bundleDir)
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle repository team-bundle defines 2 bundles; show one with " + bundleDir + "#<bundle>\n"))
					Expect(out).To(MatchRegexp(`go\s+1\s+Go services`))
					Expect(out).To(MatchRegexp(`web\s+2\s`))

					code, out, errOut = run("bundle", "show", bundleDir+"#web")
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(HavePrefix("bundle web from team-bundle#web\n"))
					Expect(out).To(ContainSubstring("skills/beta"))

					code, _, errOut = run("bundle", "install", bundleDir, "-p", project)
					Expect(code).To(Equal(1))
					Expect(errOut).To(ContainSubstring("defines several bundles (go, web)"))
					code, out, errOut = run("bundle", "install", bundleDir+"#go", "-p", project, "-a", "claude-code")
					Expect(code).To(Equal(0), errOut)
					Expect(out).To(Equal("installed ours (version 1.0.0) for claude-code\n"))
					ours, _ := lockfile().Get("ours")
					Expect(ours.Bundles).To(Equal([]string{"go"}))
				})
			})

			It("imports under another name and refuses to replace bundles", func() {
				succeed("bundle", "create", "team")
				code, _, errOut := run("bundle", "import", bundleDir)
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("pass --force to replace it or --name"))
				code, out, errOut := run("bundle", "import", bundleDir, "--name", "ours")
				Expect(code).To(Equal(0), errOut)
				Expect(out).To(ContainSubstring("imported bundle ours from team-bundle"))
				missing := filepath.Join(project, "missing.yaml")
				code, _, errOut = run("bundle", "import", missing)
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring(missing + " does not exist"))
				code, _, errOut = run("bundle", "import", "exports/team.yaml")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("exports/team.yaml does not exist"), "not cloned as owner/repo")
				file := filepath.Join(project, "b.yaml")
				Expect(os.WriteFile(file, []byte("name: x\nskills: []\n"), 0o644)).To(Succeed())
				code, _, errOut = run("bundle", "import", file, "--ref", "main")
				Expect(code).To(Equal(1))
				Expect(errOut).To(ContainSubstring("--ref only applies to bundle repositories"))
			})
		})
	})

	It("lists agents", func() {
		_, out, _ := run("agents")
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
			h, err := skillslock.Hash(dir)
			Expect(err).NotTo(HaveOccurred())
			return h
		}

		It("restores the skills it records and removes them from it", func() {
			writeShared(alphaHash())
			code, out, errOut := run("list", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`alpha\s+missing`))
			Expect(out).To(ContainSubstring(`run "faehigkeiten install --project`))

			code, out, errOut = run("install", "-p", project, "--frozen")
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("restored alpha (version 1.0.0) for claude-code, agents"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
			Expect(filepath.Join(project, ".agents", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
			f, err := skillslock.Load(shared, skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Skills["alpha"].ComputedHash).To(Equal(alphaHash()), "unchanged by the restore")

			code, out, _ = run("install", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("every skill in the lockfile is installed"))

			code, _, errOut = run("remove", "alpha", "-p", project)
			Expect(code).To(Equal(0), errOut)
			f, err = skillslock.Load(shared, skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Skills).To(BeEmpty())
		})

		It("refuses to restore skills that differ with --frozen", func() {
			writeShared("0000")
			code, _, errOut := run("install", "-p", project, "--frozen")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("alpha differs from the content recorded in skills-lock.json"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeADirectory())
		})

		It("keeps installs and removals that could not be recorded for the next run", func() {
			Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
			timeout := skillslock.AcquireTimeout
			skillslock.AcquireTimeout = 50 * time.Millisecond
			DeferCleanup(func() { skillslock.AcquireTimeout = timeout })
			mutex := shared + ".lock"
			busy := func() { Expect(os.WriteFile(mutex, nil, 0o644)).To(Succeed()) } // as if npx skills held it
			free := func() { Expect(os.Remove(mutex)).To(Succeed()) }
			recorded := func() map[string]skillslock.Entry {
				f, err := skillslock.Load(shared, skillslock.Project)
				Expect(err).NotTo(HaveOccurred())
				return f.Skills
			}

			busy()
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("locked by another process"))
			Expect(errOut).To(ContainSubstring("will be shared with the next one"))
			free()
			Expect(recorded()).To(BeEmpty())
			code, out, errOut := run("list", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`alpha\s`))
			Expect(errOut + out).To(ContainSubstring("1 change(s) not yet in skills-lock.json"))

			code, _, errOut = run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			Expect(recorded()).To(HaveKey("alpha"))

			busy()
			code, _, _ = run("remove", "alpha", "-p", project)
			Expect(code).To(Equal(1))
			free()
			Expect(recorded()).To(HaveKey("alpha"))
			code, out, errOut = run("install", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("every skill in the lockfile is installed"))
			Expect(recorded()).To(BeEmpty())
			Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeADirectory())
		})

		It("lists what it adopted when the skills lockfile is busy", func() {
			Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			})).To(Succeed())
			timeout := skillslock.AcquireTimeout
			skillslock.AcquireTimeout = 50 * time.Millisecond
			DeferCleanup(func() { skillslock.AcquireTimeout = timeout })
			Expect(os.WriteFile(shared+".lock", nil, 0o644)).To(Succeed())

			code, out, errOut := run("adopt", "alpha", "-p", project, "--from", origin)
			Expect(code).To(Equal(1))
			Expect(out).To(ContainSubstring("adopted alpha"))
			Expect(errOut).To(ContainSubstring("will be shared with the next one"))
			_, out, _ = run("list", "-p", project)
			Expect(out).NotTo(ContainSubstring("not managed"))
		})

		It("lists the tracking it changed when the skills lockfile is busy", func() {
			Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
			code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			timeout := skillslock.AcquireTimeout
			skillslock.AcquireTimeout = 50 * time.Millisecond
			DeferCleanup(func() { skillslock.AcquireTimeout = timeout })
			Expect(os.WriteFile(shared+".lock", nil, 0o644)).To(Succeed())

			code, out, errOut := run("track", "hash", "alpha", "-p", project)
			Expect(code).To(Equal(1))
			Expect(out).To(MatchRegexp(`alpha: version 1.0.0 → hash [0-9a-f]+`))
			Expect(errOut).To(ContainSubstring("will be shared with the next one"))
			lf, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			alpha, _ := lf.Get("alpha")
			Expect(alpha.Tracking).To(Equal(lock.TrackHash))
		})

		It("rejects install options that need a source", func() {
			code, _, errOut := run("install", "-p", project, "--all")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("without a source"))
			code, _, errOut = run("install", origin, "alpha", "-p", project, "--frozen")
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("--frozen is only used without a source"))
		})

		It("is created with init --skills-lock and gets the installed skills", func() {
			code, _, errOut := run("install", origin, "beta", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			code, out, errOut := run("init", "--skills-lock", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("created " + shared))
			Expect(filepath.Join(project, ".agents", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())
			f, err := skillslock.Load(shared, skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Skills["beta"].SkillPath).To(Equal("skills/beta/SKILL.md"))
			Expect(f.Skills["beta"].SourceType).To(Equal(skillslock.TypeLocal))

			code, out, _ = run("init", "--skills-lock", "-p", project)
			Expect(code).To(Equal(0))
			Expect(out).To(ContainSubstring("already exists"))
			Expect(out).NotTo(ContainSubstring("recorded"))
		})

		It("shares skills installed before the skills CLI joined with init --skills-lock", func() {
			code, _, errOut := run("install", origin, "beta", "-p", project, "-a", "claude-code")
			Expect(code).To(Equal(0), errOut)
			Expect(skillslock.Create(shared, skillslock.Project)).To(Succeed())
			code, out, errOut := run("init", "--skills-lock", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(ContainSubstring("already exists"))
			Expect(out).To(ContainSubstring("recorded 1 skill(s) in skills-lock.json"))
			f, err := skillslock.Load(shared, skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Skills).To(HaveKey("beta"))
		})

		It("lists skills it cannot manage", func() {
			Expect(os.WriteFile(shared, []byte(`{"version":2,"skills":{"docs":{"source":"https://example.com","sourceType":"well-known","computedHash":"x"}}}`), 0o644)).To(Succeed())
			code, out, errOut := run("list", "-p", project)
			Expect(code).To(Equal(0), errOut)
			Expect(out).To(MatchRegexp(`docs\s+skills CLI only`))
		})

		It("refuses lockfiles of a newer skills CLI", func() {
			Expect(os.WriteFile(shared, []byte(`{"version":9,"skills":{}}`), 0o644)).To(Succeed())
			code, _, errOut := run("list", "-p", project)
			Expect(code).To(Equal(1))
			Expect(errOut).To(ContainSubstring("please upgrade faehigkeiten"))
		})
	})

	It("rejects unknown agents", func() {
		code, _, errOut := run("install", origin, "alpha", "-p", project, "-a", "vim")
		Expect(code).To(Equal(1))
		Expect(errOut).To(ContainSubstring(`unknown agent "vim"`))
	})
})
