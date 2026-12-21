package install_test

import (
	"os"
	"path/filepath"
	"runtime"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Installer", func() {
	var (
		repoDir, project string
		registry         *agent.Registry
		lockfile         *lock.File
		installer        *install.Installer
		checkout         *source.Checkout
		versioned, plain skill.Skill
		claude, codex    agent.Agent
	)

	find := func(name string) skill.Skill {
		found, err := skill.Discover(repoDir)
		Expect(err).NotTo(HaveOccurred())
		for _, discovered := range found.Skills {
			if discovered.Name == name {
				return discovered
			}
		}
		Fail("skill not found: " + name)
		return skill.Skill{}
	}
	// mustInstall installs as request asks and expects it to succeed.
	mustInstall := func(request install.Request) lock.Entry {
		GinkgoHelper()
		entry, err := installer.Install(request)
		Expect(err).NotTo(HaveOccurred())
		return entry
	}
	// recorded returns the lockfile entry of name, which must exist.
	recorded := func(name string) lock.Entry {
		GinkgoHelper()
		entry, ok := lockfile.Get(name)
		Expect(ok).To(BeTrue(), "%s is recorded", name)
		return entry
	}

	BeforeEach(func() {
		repoDir = GinkgoT().TempDir()
		project = GinkgoT().TempDir()
		Expect(testutil.WriteFiles(repoDir, map[string]string{
			"skills/pdf/SKILL.md":       testutil.SkillMD("pdf", "PDF", "1.0.0"),
			"skills/pdf/scripts/run.sh": "echo",
			"skills/web/SKILL.md":       testutil.SkillMD("web", "Web", ""),
			"skills/web/.git/HEAD":      "ignored",
		})).To(Succeed())
		registry = agent.NewRegistry(nil)
		claude, _ = registry.Get("claude-code")
		codex, _ = registry.Get("codex")
		var err error
		lockfile, err = lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		installer = &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lockfile, Registry: registry}
		checkout = &source.Checkout{URL: "https://example.com/skills", Ref: "main", Commit: "abc"}
		versioned, plain = find("pdf"), find("web")
	})

	It("copies the skill into every agent directory and records it", func() {
		// given
		want, _ := skill.Hash(versioned.Dir)

		// when
		entry, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(project, ".claude", "skills", "pdf", "scripts", "run.sh")).To(BeAnExistingFile())
		Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
		Expect(entry.Tracking).To(Equal(lock.TrackVersion))
		Expect(entry.Version).To(Equal("1.0.0"))
		Expect(entry.Hash).To(Equal(want), "the installed content is recorded to detect local edits")
		Expect(entry.Agents).To(Equal([]string{"claude-code", "codex"}))
		Expect(entry.Path).To(Equal("skills/pdf"))
		Expect(entry.Commit).To(Equal("abc"))
		Expect(lockfile.Skills).To(ContainElement(HaveField("Name", "pdf")))
	})

	Describe("bundles", func() {
		var agents []agent.Agent

		BeforeEach(func() {
			agents = []agent.Agent{claude}
		})

		It("records the bundle a skill was installed from", func() {
			// when
			entry, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "go"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Bundles).To(Equal([]string{"go"}))
		})

		It("adds the bundles of later installs", func() {
			// given
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "go"})

			// when
			entry, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "web"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Bundles).To(Equal([]string{"go", "web"}))
		})

		It("compares bundle names ignoring case", func() {
			// given
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "go"})
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "web"})

			// when
			entry, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "GO"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Bundles).To(Equal([]string{"go", "web"}), "names are compared ignoring case")
		})

		It("keeps them when the skill is installed again from its source", func() {
			// given
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "go"})
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "web"})

			// when
			entry, err := installer.Install(install.Request{Skill: versioned, Checkout: &source.Checkout{URL: checkout.URL, Commit: "def"}, Agents: agents})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Bundles).To(Equal([]string{"go", "web"}))
			Expect(recorded("pdf").Bundles).To(Equal([]string{"go", "web"}))
		})

		It("drops them when the skill is replaced from another source", func() {
			// given
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "go"})
			mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: agents, Bundle: "web"})

			// when
			entry, err := installer.Install(install.Request{Skill: versioned, Checkout: &source.Checkout{URL: "https://example.com/other"}, Agents: agents, Force: true})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Bundles).To(BeEmpty())
		})
	})

	It("records the license", func() {
		// given
		Expect(testutil.WriteFiles(repoDir, map[string]string{"LICENSE": "Permission is hereby granted, free of charge\nThe above copyright notice and this permission notice shall be included"})).To(Succeed())
		licensed := find("pdf")

		// when
		entry, err := installer.Install(install.Request{Skill: licensed, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(install.License(entry)).To(Equal(skill.License{ID: "MIT", File: "LICENSE"}))
		Expect(entry.LicenseFile).To(Equal("LICENSE"))
	})

	It("stores a content hash when hash tracking is chosen", func() {
		// given
		want, _ := skill.Hash(plain.Dir)

		// when
		entry, err := installer.Install(install.Request{Skill: plain, Checkout: checkout, Agents: []agent.Agent{claude}, Tracking: lock.TrackHash})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(entry.Hash).To(Equal(want))
		Expect(entry.Version).To(BeEmpty())
	})

	It("leaves .git directories out of the copy", func() {
		// when
		_, err := installer.Install(install.Request{Skill: plain, Checkout: checkout, Agents: []agent.Agent{claude}, Tracking: lock.TrackHash})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(project, ".claude", "skills", "web", ".git")).NotTo(BeAnExistingFile())
	})

	It("records untracked skills without version or hash", func() {
		// when
		entry, err := installer.Install(install.Request{Skill: plain, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(entry.Tracking).To(Equal(lock.TrackNone))
		Expect(entry.Hash).To(BeEmpty())
	})

	It("rejects version tracking for skills without a version", func() {
		// when
		_, err := installer.Install(install.Request{Skill: plain, Checkout: checkout, Agents: []agent.Agent{claude}, Tracking: lock.TrackVersion})

		// then
		Expect(err).To(MatchError(ContainSubstring("no version")))
	})

	It("refuses to overwrite unmanaged directories", func() {
		// given
		Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/pdf/SKILL.md": "mine"})).To(Succeed())

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).To(MatchError(install.ErrConflict))
	})

	It("overwrites unmanaged directories when forced", func() {
		// given
		Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/pdf/SKILL.md": "mine"})).To(Succeed())

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}, Force: true})

		// then
		Expect(err).NotTo(HaveOccurred())
	})

	It("refuses to replace a skill from a different source", func() {
		// given
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})
		other := &source.Checkout{URL: "https://example.com/other"}

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: other, Agents: []agent.Agent{claude}})

		// then
		Expect(err).To(MatchError(install.ErrConflict))
	})

	It("reinstalls managed skills and drops deselected agents", func() {
		// given
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(project, ".agents", "skills", "pdf")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(project, ".claude", "skills", "pdf")).To(BeADirectory())
	})

	It("uninstalls from all agents and the lockfile", func() {
		// given
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})

		// when
		err := installer.Uninstall("pdf")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(project, ".claude", "skills", "pdf")).NotTo(BeAnExistingFile())
		Expect(filepath.Join(project, ".agents", "skills", "pdf")).NotTo(BeAnExistingFile())
		Expect(lockfile.Skills).To(BeEmpty())
	})

	It("fails to uninstall a skill that is no longer installed", func() {
		// given
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})
		Expect(installer.Uninstall("pdf")).To(Succeed())

		// when
		err := installer.Uninstall("pdf")

		// then
		Expect(err).To(HaveOccurred())
	})

	It("installs globally below the home directory", func() {
		// given
		home := GinkgoT().TempDir()
		installer.Target = install.Target{Scope: agent.ScopeGlobal, Home: home}

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(home, ".claude", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
	})

	It("deduplicates agents sharing a directory", func() {
		// given
		universal, _ := registry.Get("agents")

		// when
		dirs, err := installer.Target.Dirs([]agent.Agent{codex, universal})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(dirs).To(HaveLen(1))
	})

	It("requires at least one agent", func() {
		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout})

		// then
		Expect(err).To(HaveOccurred())
	})

	DescribeTable("DirName",
		func(input, want string) {
			// when
			dirName := install.DirName(input)

			// then
			Expect(dirName).To(Equal(want))
		},
		Entry("plain", "pdf", "pdf"),
		Entry("spaces and case", "My Cool Skill", "my-cool-skill"),
		Entry("path traversal", "../../etc", "etc"),
		Entry("empty", "  ", "skill"),
	)

	It("offers version tracking for skills with a version", func() {
		// when
		modes := install.AvailableTracking(versioned)

		// then
		Expect(modes).To(ContainElement(lock.TrackVersion))
	})

	It("offers no version tracking for skills without a version", func() {
		// when
		modes := install.AvailableTracking(plain)

		// then
		Expect(modes).NotTo(ContainElement(lock.TrackVersion))
	})

	It("keeps executable permissions", func() {
		// given
		Expect(os.Chmod(filepath.Join(versioned.Dir, "scripts", "run.sh"), 0o755)).To(Succeed())
		// Windows has no executable bit: there the copy only has to exist.
		executable := func(info os.FileInfo) bool { return filepath.Separator != '/' || info.Mode().Perm()&0o100 != 0 }

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(os.Stat(filepath.Join(project, ".claude", "skills", "pdf", "scripts", "run.sh"))).To(WithTransform(executable, BeTrue()))
	})

	Describe("Modified", func() {
		It("reports unedited copies as unmodified", func() {
			// given
			entry := mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})

			// when
			modified, err := installer.Modified(entry)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(modified).To(BeFalse())
		})

		It("detects local edits in any agent copy", func() {
			// given
			entry := mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}})
			Expect(os.WriteFile(filepath.Join(project, ".agents", "skills", "pdf", "notes.md"), []byte("mine"), 0o644)).To(Succeed())

			// when
			modified, err := installer.Modified(entry)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(modified).To(BeTrue())
		})

		It("ignores untracked skills", func() {
			// given
			entry := mustInstall(install.Request{Skill: plain, Checkout: checkout, Agents: []agent.Agent{claude}})

			// when
			modified, err := installer.Modified(entry)

			// then
			Expect(entry.Hash).To(BeEmpty())
			Expect(err).NotTo(HaveOccurred())
			Expect(modified).To(BeFalse())
		})

		It("ignores missing copies", func() {
			// given
			entry := mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})
			Expect(os.RemoveAll(filepath.Join(project, ".claude", "skills", "pdf"))).To(Succeed())

			// when
			modified, err := installer.Modified(entry)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(modified).To(BeFalse())
		})
	})

	It("uses an explicit directory name", func() {
		// when
		entry, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}, Name: "My PDF"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(entry.Name).To(Equal("My PDF"))
		Expect(filepath.Join(project, ".claude", "skills", "My PDF", "SKILL.md")).To(BeAnExistingFile())
	})

	DescribeTable("rejects unsafe directory names",
		func(name string) {
			// when
			_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}, Name: name})

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid skill name")))
		},
		Entry("a path out of the skill directory", "../escape"),
		Entry("a hidden directory", ".ssh"),
	)

	Describe("symlinked skill directories in a project", func() {
		var victim string

		BeforeEach(func() {
			if runtime.GOOS == "windows" {
				Skip("symlinks need privileges on Windows")
			}
			// A cloned repository can commit .claude/skills -> anywhere.
			victim = GinkgoT().TempDir()
			Expect(testutil.WriteFiles(victim, map[string]string{"pdf/data.txt": "keep"})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(project, ".claude"), 0o755)).To(Succeed())
			Expect(os.Symlink(victim, filepath.Join(project, ".claude", "skills"))).To(Succeed())
		})

		It("refuses to install through them", func() {
			// when
			_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}, Force: true})

			// then
			Expect(err).To(MatchError(ContainSubstring("symlink")))
			Expect(filepath.Join(victim, "pdf", "data.txt")).To(BeAnExistingFile())
		})

		It("refuses to uninstall through them", func() {
			// given
			lockfile.Upsert(lock.Entry{Name: "pdf", Agents: []string{"claude-code"}, Tracking: lock.TrackNone})

			// when
			err := installer.Uninstall("pdf")

			// then
			Expect(err).To(MatchError(ContainSubstring("symlink")))
			Expect(filepath.Join(victim, "pdf", "data.txt")).To(BeAnExistingFile())
		})

		It("does not report their content as unmanaged skills", func() {
			// given
			Expect(testutil.WriteFiles(victim, map[string]string{"other/SKILL.md": testutil.SkillMD("other", "x", "")})).To(Succeed())

			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(BeEmpty())
		})
	})

	It("skips agents that no longer support the scope when uninstalling", func() {
		// given
		appConfig := &config.Config{}
		appConfig.SetAgent("only-global", config.AgentOverride{GlobalDir: ".x/skills"})
		registry = agent.NewRegistry(appConfig)
		installer.Registry = registry
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})
		entry := recorded("pdf")
		entry.Agents = append(entry.Agents, "only-global")
		lockfile.Upsert(entry)

		// when
		err := installer.Uninstall("pdf")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(filepath.Join(project, ".claude", "skills", "pdf")).NotTo(BeAnExistingFile())
	})

	It("leaves every copy untouched when one of them cannot be written", func() {
		// given
		mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})
		Expect(os.WriteFile(filepath.Join(project, ".claude", "skills", "pdf", "marker"), []byte("old copy"), 0o644)).To(Succeed())
		// A file where the codex skills directory should be makes that copy fail.
		Expect(os.WriteFile(filepath.Join(project, ".agents"), []byte("not a dir"), 0o644)).To(Succeed())

		// when
		_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude, codex}, Force: true})

		// then
		Expect(err).To(HaveOccurred())
		Expect(filepath.Join(project, ".claude", "skills", "pdf", "marker")).To(BeAnExistingFile(), "first copy was not replaced")
		Expect(recorded("pdf").Agents).To(Equal([]string{"claude-code"}), "lockfile unchanged")
		Expect(filepath.Glob(filepath.Join(project, ".claude", "skills", ".pdf.tmp-*"))).To(BeEmpty())
	})

	Describe("Unmanaged", func() {
		Context("with skills copied by hand next to a managed one", func() {
			BeforeEach(func() {
				mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/manual/SKILL.md":  testutil.SkillMD("manual", "Copied by hand", "0.1.0"),
					".agents/skills/manual/SKILL.md":  testutil.SkillMD("manual", "Copied by hand", "0.1.0"),
					".agents/skills/other/SKILL.md":   testutil.SkillMD("other", "", ""),
					".agents/skills/other/LICENSE":    "GNU General Public License\nVersion 3",
					".agents/skills/pdf/SKILL.md":     testutil.SkillMD("pdf", "unmanaged copy for another agent", ""),
					".claude/skills/notes.txt":        "not a skill",
					".claude/skills/empty/readme.md":  "no SKILL.md",
					".claude/skills/.hidden/SKILL.md": testutil.SkillMD("hidden", "", ""),
				})).To(Succeed())
			})

			It("finds skills in agent directories that are not in the lockfile", func() {
				// when
				unmanaged := installer.Unmanaged()

				// then
				Expect(unmanaged).To(HaveExactElements(
					HaveField("Name", "manual"),
					HaveField("Name", "other"),
					HaveField("Name", "pdf"),
				))
			})

			It("records every agent and directory holding a copy", func() {
				// when
				unmanaged := installer.Unmanaged()

				// then
				manual := unmanaged[0]
				Expect(manual.Agents).To(ContainElements("claude-code", "codex", "agents"))
				Expect(manual.Dirs).To(ConsistOf(
					filepath.Join(project, ".claude", "skills", "manual"),
					filepath.Join(project, ".agents", "skills", "manual"),
				))
				Expect(manual.Version).To(Equal("0.1.0"))
			})

			It("reports no license for a copy without one", func() {
				// given
				manual := installer.Unmanaged()[0]

				// when
				license := manual.License()

				// then
				Expect(license.Label()).To(BeEmpty())
			})

			It("detects the license of a copy", func() {
				// given
				other := installer.Unmanaged()[1]

				// when
				license := other.License()

				// then
				Expect(license).To(Equal(skill.License{ID: "GPL-3.0", File: "LICENSE"}))
			})

			It("leaves copies of managed skills out of the adoptable ones", func() {
				// when
				adoptable := installer.Adoptable()

				// then
				Expect(adoptable).To(HaveExactElements(
					HaveField("Name", "manual"),
					HaveField("Name", "other"),
				))
			})

			It("removes the directories of an unmanaged skill", func() {
				// given
				manual := installer.Unmanaged()[0]

				// when
				err := install.RemoveFound(manual)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(filepath.Join(project, ".claude", "skills", "manual")).NotTo(BeAnExistingFile())
				Expect(filepath.Join(project, ".claude", "skills", "pdf")).To(BeADirectory(), "managed skills are untouched")
			})
		})

		It("follows symlinked skill directories", func() {
			// given
			if filepath.Separator != '/' {
				Skip("symlinks need privileges on Windows")
			}
			Expect(testutil.WriteFiles(project, map[string]string{".agents/skills/linked/SKILL.md": testutil.SkillMD("linked", "", "")})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(project, ".claude", "skills"), 0o755)).To(Succeed())
			Expect(os.Symlink(filepath.Join(project, ".agents", "skills", "linked"), filepath.Join(project, ".claude", "skills", "linked"))).To(Succeed())

			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(HaveLen(1))
			Expect(unmanaged[0].Agents).To(ContainElement("claude-code"))
		})

		It("skips directories whose names cannot be managed", func() {
			// given
			if runtime.GOOS == "windows" {
				Skip("these names are not allowed on Windows")
			}
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/a:b/SKILL.md":      testutil.SkillMD("ab", "", ""),
				".claude/skills/x\x1b[2J/SKILL.md": testutil.SkillMD("x", "", ""),
				".claude/skills/fine/SKILL.md":     testutil.SkillMD("fine", "", ""),
			})).To(Succeed())

			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(HaveLen(1))
			Expect(unmanaged[0].Name).To(Equal("fine"))
		})

		It("returns nothing when agent directories do not exist", func() {
			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(BeEmpty())
		})
	})

	Describe("Adopt", func() {
		var found install.Found

		BeforeEach(func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/pdf/SKILL.md":       testutil.SkillMD("pdf", "PDF", "1.0.0"),
				".claude/skills/pdf/scripts/run.sh": "echo",
			})).To(Succeed())
			unmanaged := installer.Unmanaged()
			Expect(unmanaged).To(HaveLen(1))
			found = unmanaged[0]
		})

		It("records an identical copy with its commit and keeps the files", func() {
			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &versioned})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Source).To(Equal(checkout.URL))
			Expect(entry.Path).To(Equal("skills/pdf"))
			Expect(entry.Commit).To(Equal("abc"))
			Expect(entry.Tracking).To(Equal(lock.TrackVersion))
			Expect(entry.Version).To(Equal("1.0.0"))
			Expect(entry.Agents).To(Equal([]string{"claude-code"}))
			Expect(installer.Unmanaged()).To(BeEmpty())
			Expect(filepath.Join(project, ".claude", "skills", "pdf", "scripts", "run.sh")).To(BeAnExistingFile())
		})

		It("rejects names a lockfile cannot hold", func() {
			// given
			badName := install.Found{Name: "a:b", Agents: []string{"claude-code"}, Dirs: found.Dirs}

			// when
			_, err := installer.Adopt(install.AdoptRequest{Found: badName})

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid skill name")))
			Expect(lockfile.Skills).To(BeEmpty())
		})

		It("hashes symlinked copies by their content", func() {
			// given
			if filepath.Separator != '/' {
				Skip("symlinks need privileges on Windows")
			}
			linkTarget := filepath.Join(project, ".agents", "skills", "pdf")
			Expect(os.MkdirAll(filepath.Dir(linkTarget), 0o755)).To(Succeed())
			Expect(os.Rename(found.Dirs[0], linkTarget)).To(Succeed())
			Expect(os.Symlink(linkTarget, found.Dirs[0])).To(Succeed())
			want, _ := skill.Hash(versioned.Dir)

			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &versioned, Tracking: lock.TrackHash})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Commit).To(Equal("abc"), "the linked copy is identical to upstream")
			Expect(entry.Hash).To(Equal(want))
		})

		It("stores the local hash and no commit when the copy differs", func() {
			// given
			Expect(os.WriteFile(filepath.Join(found.Dirs[0], "scripts", "run.sh"), []byte("local change"), 0o644)).To(Succeed())
			local, _ := skill.Hash(found.Dirs[0])

			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &versioned, Tracking: lock.TrackHash})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Hash).To(Equal(local))
			Expect(entry.Commit).To(BeEmpty())
		})

		It("uses 0.0.0 when the local copy has no version", func() {
			// given
			Expect(os.WriteFile(filepath.Join(found.Dirs[0], "SKILL.md"), []byte(testutil.SkillMD("pdf", "", "")), 0o644)).To(Succeed())
			found = installer.Unmanaged()[0]

			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &versioned, Tracking: lock.TrackVersion})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Version).To(Equal("0.0.0"))
		})

		It("tracks the content hash by default when upstream has no version", func() {
			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &plain})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Tracking).To(Equal(lock.TrackHash))
		})

		It("adopts several skills, saves once and reports failures", func() {
			// when
			adoption, err := installer.AdoptAll([]install.AdoptRequest{{Found: found}, {Found: found}})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(adoption.Entries).To(HaveLen(1))
			Expect(adoption.Errors).To(HaveLen(1))
			Expect(adoption.Errors[0]).To(MatchError(install.ErrConflict))
			Expect(installer.Lock.Path()).To(BeAnExistingFile())
		})

		It("rejects version tracking when upstream has no version", func() {
			// when
			_, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &plain, Tracking: lock.TrackVersion})

			// then
			Expect(err).To(MatchError(ContainSubstring("no version")))
		})

		It("adopts local-only skills without tracking", func() {
			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Source).To(BeEmpty())
			Expect(entry.Tracking).To(Equal(lock.TrackNone))
		})

		It("refuses to adopt a skill that is already managed", func() {
			// given
			Expect(installer.Adopt(install.AdoptRequest{Found: found})).Error().NotTo(HaveOccurred())

			// when
			_, err := installer.Adopt(install.AdoptRequest{Found: found})

			// then
			Expect(err).To(MatchError(install.ErrConflict))
		})

		It("lets a later install from any source take over a local-only skill", func() {
			// given
			Expect(installer.Adopt(install.AdoptRequest{Found: found})).Error().NotTo(HaveOccurred())

			// when
			_, err := installer.Install(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}})

			// then
			Expect(err).NotTo(HaveOccurred())
		})

		It("refuses tracking for local-only skills", func() {
			// when
			_, err := installer.Adopt(install.AdoptRequest{Found: found, Tracking: lock.TrackHash})

			// then
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("Retracked", func() {
		installAs := func(candidate skill.Skill, tracking lock.Tracking) lock.Entry {
			GinkgoHelper()
			return mustInstall(install.Request{Skill: candidate, Checkout: checkout, Agents: []agent.Agent{claude}, Tracking: tracking})
		}
		retracked := func(entry lock.Entry, tracking lock.Tracking) (lock.Entry, error) {
			GinkgoHelper()
			choice := installer.Retracked(entry, tracking)
			Expect(choice.Tracking).To(Equal(tracking))
			Expect(choice.NeedsUpstream).To(BeFalse())
			return choice.Entry, choice.Err
		}
		// retrack switches the named entry and records it, as callers do.
		retrack := func(name string, tracking lock.Tracking) (lock.Entry, error) {
			GinkgoHelper()
			next, err := retracked(recorded(name), tracking)
			if err == nil {
				lockfile.Upsert(next)
			}
			return next, err
		}

		It("keeps the version and the content hash when switching to hash tracking", func() {
			// given
			installed := installAs(versioned, lock.TrackVersion)

			// when
			entry, err := retrack("pdf", lock.TrackHash)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Tracking).To(Equal(lock.TrackHash))
			Expect(entry.Version).To(Equal("1.0.0"), "kept to restore version tracking")
			Expect(entry.Hash).To(Equal(installed.Hash))
			Expect(entry.InstalledAt).To(Equal(installed.InstalledAt))
		})

		It("switches back to version tracking and keeps the content hash", func() {
			// given
			installed := installAs(versioned, lock.TrackVersion)
			Expect(retrack("pdf", lock.TrackHash)).Error().NotTo(HaveOccurred())

			// when
			entry, err := retrack("pdf", lock.TrackVersion)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Version).To(Equal("1.0.0"))
			Expect(entry.Hash).To(Equal(installed.Hash))
		})

		It("changes nothing when switching to the current mode", func() {
			// given
			installAs(versioned, lock.TrackVersion)
			Expect(retrack("pdf", lock.TrackHash)).Error().NotTo(HaveOccurred())
			current, err := retrack("pdf", lock.TrackVersion)
			Expect(err).NotTo(HaveOccurred())

			// when
			same, err := retracked(current, lock.TrackVersion)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(same).To(Equal(current))
		})

		It("restores the recorded version rather than reading the installed copy", func() {
			// given
			installed := installAs(plain, lock.TrackHash)
			installed.Version = install.UnknownVersion // as adopting a copy without a version records it
			lockfile.Upsert(installed)

			// when
			entry, err := retrack("web", lock.TrackVersion)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Version).To(Equal(install.UnknownVersion))
		})

		It("reads the version from the installed copy when none is recorded", func() {
			// given
			installAs(versioned, lock.TrackHash)

			// when
			entry, err := retrack("pdf", lock.TrackVersion)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Version).To(Equal("1.0.0"))
		})

		It("keeps detecting local edits", func() {
			// given
			installAs(versioned, lock.TrackVersion)
			Expect(os.WriteFile(filepath.Join(project, ".claude", "skills", "pdf", "notes.md"), []byte("mine"), 0o644)).To(Succeed())

			// when
			entry, err := retrack("pdf", lock.TrackHash)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(installer.Modified(entry)).To(BeTrue())
		})

		It("hashes the installed copy when the skill was untracked", func() {
			// given
			installAs(plain, lock.TrackNone)
			want, _ := skill.Hash(plain.Dir)

			// when
			entry, err := retrack("web", lock.TrackHash)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Hash).To(Equal(want))
		})

		It("clears version and hash when tracking is turned off", func() {
			// given
			installAs(versioned, lock.TrackVersion)

			// when
			entry, err := retrack("pdf", lock.TrackNone)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Version).To(BeEmpty())
			Expect(entry.Hash).To(BeEmpty())
		})

		It("needs upstream to track a skill without a version by version", func() {
			// given
			installed := installAs(plain, lock.TrackHash)

			// when
			choice := installer.Retracked(installed, lock.TrackVersion)

			// then
			Expect(choice.Err).NotTo(HaveOccurred())
			Expect(choice.NeedsUpstream).To(BeTrue())
			Expect(choice.Entry.Tracking).To(Equal(lock.TrackVersion))
			Expect(choice.Entry.Version).To(Equal(install.UnknownVersion))
			Expect(choice.Entry.Hash).To(Equal(installed.Hash))
			Expect(recorded("web").Tracking).To(Equal(lock.TrackHash), "the lockfile is not changed")
		})

		It("rejects unknown tracking modes", func() {
			// given
			installed := installAs(versioned, lock.TrackVersion)

			// when
			_, err := retracked(installed, "fast")

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid tracking mode")))
		})

		Context("with a pinned entry", func() {
			var pinned lock.Entry

			BeforeEach(func() {
				mustInstall(install.Request{Skill: versioned, Checkout: checkout, Agents: []agent.Agent{claude}, Pinned: true})
				pinned = recorded("pdf")
			})

			It("keeps version tracking", func() {
				// when
				_, err := retracked(pinned, lock.TrackVersion)

				// then
				Expect(err).NotTo(HaveOccurred())
			})

			DescribeTable("explains that it must be unpinned first",
				func(tracking lock.Tracking) {
					// when
					_, err := retracked(pinned, tracking)

					// then
					Expect(err).To(MatchError(ContainSubstring("--unpin")))
				},
				Entry("for hash tracking", lock.TrackHash),
				Entry("for no tracking", lock.TrackNone),
			)
		})

		DescribeTable("explains that an entry without a source cannot be tracked",
			func(tracking lock.Tracking) {
				// given
				local := lock.Entry{Name: "mine", Agents: []string{"claude-code"}, Tracking: lock.TrackNone}

				// when
				_, err := retracked(local, tracking)

				// then
				Expect(err).To(MatchError(ContainSubstring("without a source")))
			},
			Entry("by version", lock.TrackVersion),
			Entry("by hash", lock.TrackHash),
		)

		It("lists the outcome of every mode", func() {
			// given
			installed := installAs(plain, lock.TrackNone)
			want, _ := skill.Hash(plain.Dir)

			// when
			choices := installer.Choices(installed)

			// then
			Expect(choices).To(HaveLen(3))
			Expect(choices[0].Tracking).To(Equal(lock.TrackVersion))
			Expect(choices[0].NeedsUpstream).To(BeTrue())
			Expect(choices[1].Tracking).To(Equal(lock.TrackHash))
			Expect(choices[1].Err).NotTo(HaveOccurred())
			Expect(choices[1].Entry.Hash).To(Equal(want))
			Expect(choices[2].Entry).To(Equal(installed), "the current mode")
		})

		It("reports a missing installed copy where it is needed", func() {
			// given
			installed := installAs(plain, lock.TrackNone)
			Expect(os.RemoveAll(filepath.Join(project, ".claude", "skills", "web"))).To(Succeed())

			// when
			choices := installer.Choices(installed)

			// then
			Expect(choices[1].Err).To(MatchError(ContainSubstring("not installed")))
			Expect(choices[2].Err).NotTo(HaveOccurred())
		})

		It("loads the installed copy", func() {
			// given
			installed := installAs(plain, lock.TrackHash)

			// when
			loaded, err := installer.InstalledSkill(installed)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Dir).To(Equal(filepath.Join(project, ".claude", "skills", "web")))
			Expect(loaded.Name).To(Equal("web"))
		})
	})
})
