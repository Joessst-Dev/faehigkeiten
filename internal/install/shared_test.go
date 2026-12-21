package install_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Shared skills CLI lockfile", func() {
	var (
		repoDir, project, sharedPath string
		registry                     *agent.Registry
		claude                       agent.Agent
		checkout                     *source.Checkout
		pdf                          skill.Skill
	)

	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	writeShared := func(skills map[string]map[string]string) {
		doc := map[string]any{"version": 2, "skills": skills}
		data, err := json.Marshal(doc)
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(sharedPath, data, 0o644)).To(Succeed())
	}

	readShared := func() *skillslock.File {
		GinkgoHelper()
		sharedFile, err := skillslock.Load(sharedPath, skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		return sharedFile
	}

	// open loads both lockfiles like app.Installer does.
	open := func() *install.Installer {
		GinkgoHelper()
		lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		installer := &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lockfile, Registry: registry, Now: func() time.Time { return now }}
		_, err = installer.AttachShared(sharedPath, []string{"claude-code"})
		Expect(err).NotTo(HaveOccurred())
		return installer
	}

	// mustInstall installs pdf for claude as request asks and expects it to
	// succeed.
	mustInstall := func(installer *install.Installer, request install.Request) lock.Entry {
		GinkgoHelper()
		request.Skill, request.Agents = pdf, []agent.Agent{claude}
		if request.Checkout == nil {
			request.Checkout = checkout
		}
		entry, err := installer.Install(request)
		Expect(err).NotTo(HaveOccurred())
		return entry
	}

	// entryOf returns the lockfile entry of name, which must exist.
	entryOf := func(installer *install.Installer, name string) lock.Entry {
		GinkgoHelper()
		entry, ok := installer.Lock.Get(name)
		Expect(ok).To(BeTrue(), "%s is recorded", name)
		return entry
	}

	installed := func(name, content string, dirs ...string) {
		for _, dir := range dirs {
			Expect(testutil.WriteFiles(filepath.Join(project, dir, name), map[string]string{"SKILL.md": content})).To(Succeed())
		}
	}

	BeforeEach(func() {
		repoDir = GinkgoT().TempDir()
		project = GinkgoT().TempDir()
		sharedPath = filepath.Join(project, skillslock.ProjectFileName)
		Expect(testutil.WriteFiles(repoDir, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "PDF", "1.0.0"),
		})).To(Succeed())
		registry = agent.NewRegistry(nil)
		claude, _ = registry.Get("claude-code")
		checkout = &source.Checkout{URL: "https://github.com/o/r", Ref: "main", Commit: "c1", Dir: repoDir}
		found, err := skill.Discover(repoDir)
		Expect(err).NotTo(HaveOccurred())
		pdf = found.Skills[0]
	})

	It("is not attached without a skills CLI lockfile", func() {
		// when
		installer := open()

		// then
		Expect(installer.Shared).To(BeNil())
		Expect(installer.Lock.OnSave).To(BeNil())
	})

	Context("with a skill it records that is on disk", func() {
		BeforeEach(func() {
			installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills")
			writeShared(map[string]map[string]string{"pdf": {
				"source": "o/r", "sourceType": "github", "commit": "c1", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x",
			}})
		})

		It("manages the skill with its source and its copy on disk", func() {
			// when
			installer := open()

			// then
			entry := entryOf(installer, "pdf")
			Expect(entry.Source).To(Equal("https://github.com/o/r"))
			Expect(entry.Path).To(Equal("skills/pdf"))
			Expect(entry.Commit).To(Equal("c1"))
			Expect(entry.Agents).To(Equal([]string{"claude-code"}))
			Expect(entry.Tracking).To(Equal(lock.TrackVersion))
			Expect(entry.Version).To(Equal("1.0.0"))
			Expect(entry.Hash).NotTo(BeEmpty())
			Expect(entry.SkillsLock).NotTo(BeEmpty())
		})

		It("no longer lists the skill as unmanaged", func() {
			// given
			installer := open()

			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(BeEmpty())
		})

		It("does not report the skill as missing", func() {
			// given
			installer := open()

			// when
			missing := installer.Missing(entryOf(installer, "pdf"))

			// then
			Expect(missing).To(BeFalse())
		})

		It("does not write the skill back", func() {
			// when
			installer := open()

			// then
			Expect(installer.Lock.Changed()).To(BeEmpty(), "taken from the shared lockfile, so not written back")
		})
	})

	Context("with a skill it records that is missing", func() {
		BeforeEach(func() {
			writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "computedHash": "x"}})
		})

		It("records the skill for the default agents and the canonical copy", func() {
			// when
			installer := open()

			// then
			entry := entryOf(installer, "pdf")
			Expect(installer.Missing(entry)).To(BeTrue())
			Expect(entry.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
		})

		It("restores the skill with the default tracking mode", func() {
			// given
			entry := entryOf(open(), "pdf")

			// when
			tracking := install.RestoreTracking(entry, pdf)

			// then
			Expect(tracking).To(Equal(lock.TrackVersion))
		})
	})

	Context("with a skill of an unsupported source", func() {
		BeforeEach(func() {
			installed("docs", testutil.SkillMD("docs", "Docs", ""), ".claude/skills")
			writeShared(map[string]map[string]string{"docs": {"source": "https://docs.example.com", "sourceType": "well-known", "computedHash": "x"}})
		})

		It("lists the skill as foreign", func() {
			// when
			installer := open()

			// then
			Expect(installer.Lock.Skills).To(BeEmpty())
			Expect(installer.Lock.Foreign).To(HaveLen(1))
			Expect(installer.Lock.Foreign[0].Name).To(Equal("docs"))
		})

		It("does not list the skill as unmanaged", func() {
			// given
			installer := open()

			// when
			unmanaged := installer.Unmanaged()

			// then
			Expect(unmanaged).To(BeEmpty())
		})

		It("refuses to install over the skill", func() {
			// given
			installer := open()

			// when
			_, err := installer.Install(install.Request{Skill: pdf, Checkout: checkout, Agents: []agent.Agent{claude}, Name: "docs"})

			// then
			Expect(err).To(MatchError(install.ErrConflict))
		})

		It("leaves the skill's shared entry alone", func() {
			// given
			installer := open()
			_, err := installer.Install(install.Request{Skill: pdf, Checkout: checkout, Agents: []agent.Agent{claude}, Name: "docs"})
			Expect(err).To(MatchError(install.ErrConflict))
			before, _ := os.ReadFile(sharedPath)

			// when
			err = installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(os.ReadFile(sharedPath)).To(Equal(before))
		})
	})

	Describe("installs", func() {
		var installer *install.Installer

		BeforeEach(func() {
			writeShared(map[string]map[string]string{})
			installer = open()
		})

		It("installs a canonical copy", func() {
			// when
			entry, err := installer.Install(install.Request{Skill: pdf, Checkout: checkout, Agents: []agent.Agent{claude}})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
			Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
		})

		It("writes them to the shared lockfile, hashing the canonical copy", func() {
			// given
			mustInstall(installer, install.Request{})
			want, _ := skillslock.Hash(filepath.Join(project, ".agents", "skills", "pdf"))

			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			written := readShared().Skills["pdf"]
			Expect(written.Source).To(Equal("o/r"))
			Expect(written.SourceType).To(Equal(skillslock.TypeGitHub))
			Expect(written.Ref).To(Equal("main"))
			Expect(written.Commit).To(Equal("c1"))
			Expect(written.SkillPath).To(Equal("skills/pdf/SKILL.md"))
			Expect(written.ComputedHash).To(Equal(want))
		})

		It("records the fingerprint of the shared entry they wrote", func() {
			// given
			mustInstall(installer, install.Request{})

			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entryOf(installer, "pdf").SkillsLock).To(Equal(readShared().Skills["pdf"].Fingerprint(skillslock.Project)))
		})

		It("takes nothing from the shared lockfile they wrote", func() {
			// given
			mustInstall(installer, install.Request{})
			Expect(installer.Lock.Save()).To(Succeed())

			// when
			reopened := open()

			// then
			Expect(entryOf(reopened, "pdf")).To(Equal(entryOf(installer, "pdf")), "nothing changed since the last sync")
		})

		It("removes uninstalled skills from the shared lockfile", func() {
			// given
			mustInstall(installer, install.Request{})
			Expect(installer.Lock.Save()).To(Succeed())
			Expect(installer.Uninstall("pdf")).To(Succeed())

			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(readShared().Skills).To(BeEmpty())
		})

		It("forgets skills the skills CLI removed", func() {
			// given
			mustInstall(installer, install.Request{})
			Expect(installer.Lock.Save()).To(Succeed())
			writeShared(map[string]map[string]string{})

			// when
			reopened := open()

			// then
			Expect(reopened.Lock.Skills).To(BeEmpty())
			Expect(reopened.Lock.Changed()).To(BeEmpty())
		})

		It("takes over updates made by the skills CLI", func() {
			// given
			mustInstall(installer, install.Request{Bundle: "starter"})
			Expect(installer.Lock.Save()).To(Succeed())
			// The skills CLI updates the skill to 2.0.0.
			installed("pdf", testutil.SkillMD("pdf", "PDF", "2.0.0"), ".claude/skills", ".agents/skills")
			Expect(skillslock.Update(sharedPath, skillslock.Project, func(sharedFile *skillslock.File) error {
				sharedEntry := sharedFile.Skills["pdf"]
				sharedEntry.Commit = "c2"
				sharedEntry.ComputedHash, _ = skillslock.Hash(filepath.Join(project, ".agents", "skills", "pdf"))
				sharedFile.Set("pdf", sharedEntry)
				return nil
			})).To(Succeed())

			// when
			reopened := open()

			// then
			entry := entryOf(reopened, "pdf")
			Expect(entry.Commit).To(Equal("c2"))
			Expect(entry.Version).To(Equal("2.0.0"))
			Expect(reopened.Modified(entry)).To(BeFalse(), "the new content is not a local edit")
			Expect(entry.Bundles).To(Equal([]string{"starter"}), "updated from the same source")
			Expect(reopened.Lock.Changed()).To(BeEmpty())
		})

		It("drops bundles when the skills CLI moves a skill to another source", func() {
			// given
			mustInstall(installer, install.Request{Bundle: "starter"})
			Expect(installer.Lock.Save()).To(Succeed())
			Expect(skillslock.Update(sharedPath, skillslock.Project, func(sharedFile *skillslock.File) error {
				sharedEntry := sharedFile.Skills["pdf"]
				sharedEntry.Source, sharedEntry.Commit = "o/other", "c2"
				sharedFile.Set("pdf", sharedEntry)
				return nil
			})).To(Succeed())

			// when
			reopened := open()

			// then
			entry := entryOf(reopened, "pdf")
			Expect(entry.Source).To(Equal("https://github.com/o/other"))
			Expect(entry.Bundles).To(BeEmpty(), "as when installing from another source")
		})
	})

	Context("with a skill installed before the shared lockfile existed", func() {
		BeforeEach(func() {
			lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
			Expect(err).NotTo(HaveOccurred())
			unshared := &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lockfile, Registry: registry}
			mustInstall(unshared, install.Request{})
			Expect(lockfile.Save()).To(Succeed())
			Expect(skillslock.Create(sharedPath, skillslock.Project)).To(Succeed())
		})

		It("marks the skill to be shared", func() {
			// when
			installer := open()

			// then
			Expect(installer.Lock.Changed()).To(Equal([]string{"pdf"}))
		})

		It("shares the skill with a canonical copy on the next save", func() {
			// given
			installer := open()

			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
			Expect(readShared().Skills).To(HaveKey("pdf"))
			written := readShared().Skills["pdf"]
			Expect(written.ComputedHash).NotTo(BeEmpty())
			entry := entryOf(installer, "pdf")
			Expect(entry.Agents).To(ContainElement(install.CanonicalAgent))
			Expect(entry.SkillsLock).To(Equal(written.Fingerprint(skillslock.Project)))
		})
	})

	Context("adopting a skill", func() {
		var (
			installer *install.Installer
			found     install.Found
		)

		BeforeEach(func() {
			writeShared(map[string]map[string]string{})
			installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills")
			installer = open()
			adoptable := installer.Adoptable()
			Expect(adoptable).To(HaveLen(1))
			found = adoptable[0]
		})

		It("copies the skill into the canonical directory", func() {
			// when
			entry, err := installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &pdf})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
			Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
		})

		It("shares the adopted skill on the next save", func() {
			// given
			Expect(installer.Adopt(install.AdoptRequest{Found: found, Checkout: checkout, Upstream: &pdf})).Error().NotTo(HaveOccurred())

			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(readShared().Skills).To(HaveKey("pdf"))
		})
	})

	It("keeps the default branch of entries without a ref", func() {
		// given
		installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".agents/skills")
		writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "commit": "c0", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x"}})
		installer := open()
		mustInstall(installer, install.Request{Force: true})

		// when
		err := installer.Lock.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
		written := readShared().Skills["pdf"]
		Expect(written.Ref).To(BeEmpty())
		Expect(written.Commit).To(Equal("c1"))
	})

	Context("with a skill from a local source in the project", func() {
		var (
			local     string
			installer *install.Installer
		)

		BeforeEach(func() {
			local = filepath.Join(project, "my-skills")
			Expect(testutil.WriteFiles(local, map[string]string{"mine/SKILL.md": testutil.SkillMD("mine", "Mine", "")})).To(Succeed())
			found, err := skill.Discover(local)
			Expect(err).NotTo(HaveOccurred())
			writeShared(map[string]map[string]string{})
			installer = open()
			_, err = installer.Install(install.Request{Skill: found.Skills[0], Checkout: &source.Checkout{URL: local, Dir: local}, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
		})

		It("records the source relative to the project", func() {
			// when
			err := installer.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			written := readShared().Skills["mine"]
			Expect(written.Source).To(Equal("./my-skills"))
			Expect(written.SourceType).To(Equal(skillslock.TypeLocal))
		})

		It("reads the relative source back as the local path", func() {
			// given
			Expect(installer.Lock.Save()).To(Succeed())

			// when
			reopened := open()

			// then
			Expect(entryOf(reopened, "mine").Source).To(Equal(local))
		})
	})

	Describe("recorded content", func() {
		// The folder restored from the source, checked before it is copied
		// anywhere: the canonical copy does not exist yet.
		var restored string
		content := testutil.SkillMD("pdf", "PDF", "1.0.0")

		BeforeEach(func() {
			restored = filepath.Join(GinkgoT().TempDir(), "pdf")
			Expect(testutil.WriteFiles(restored, map[string]string{"SKILL.md": content})).To(Succeed())
		})

		It("hashes only SKILL.md for the skill-file scope", func() {
			// given
			want, err := skillslock.HashSkillFile(restored)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.WriteFiles(restored, map[string]string{"extra.md": "more\n"})).To(Succeed())
			writeShared(map[string]map[string]string{"pdf": {
				"source": "o/r", "sourceType": "github", "computedHash": want, "computedHashScope": skillslock.ScopeSkillFile,
			}})
			installer := open()

			// when
			matches, known := installer.Shared.MatchesRecorded("pdf", restored)

			// then
			Expect(known).To(BeTrue())
			Expect(matches).To(BeTrue())
		})

		Context("with a version 1 hash", func() {
			var installer *install.Installer

			BeforeEach(func() {
				sum := sha256.Sum256([]byte("SKILL.md" + content))
				doc := map[string]any{"version": 1, "skills": map[string]any{"pdf": map[string]string{
					"source": "o/r", "sourceType": "github", "computedHash": hex.EncodeToString(sum[:]),
				}}}
				data, err := json.Marshal(doc)
				Expect(err).NotTo(HaveOccurred())
				Expect(os.WriteFile(sharedPath, data, 0o644)).To(Succeed())
				installer = open()
			})

			It("checks the hash against the restored folder", func() {
				// when
				matches, known := installer.Shared.MatchesRecorded("pdf", restored)

				// then
				Expect(filepath.Join(project, ".agents", "skills", "pdf")).NotTo(BeADirectory())
				Expect(known).To(BeTrue())
				Expect(matches).To(BeTrue())
			})

			It("reports a changed restored folder", func() {
				// given
				Expect(testutil.WriteFiles(restored, map[string]string{"SKILL.md": content + "changed\n"})).To(Succeed())

				// when
				matches, known := installer.Shared.MatchesRecorded("pdf", restored)

				// then
				Expect(known).To(BeTrue())
				Expect(matches).To(BeFalse())
			})
		})

		Context("with other content recorded", func() {
			var installer *install.Installer

			BeforeEach(func() {
				writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "computedHash": "0000"}})
				installer = open()
			})

			It("reports other content", func() {
				// when
				matches, known := installer.Shared.MatchesRecorded("pdf", restored)

				// then
				Expect(known).To(BeTrue())
				Expect(matches).To(BeFalse())
			})

			It("reports names it does not record", func() {
				// when
				_, known := installer.Shared.MatchesRecorded("other", restored)

				// then
				Expect(known).To(BeFalse())
			})
		})
	})

	Describe("when the shared lockfile cannot be written", func() {
		var (
			intact    []byte
			installer *install.Installer
		)
		fail := func() {
			var err error
			intact, err = os.ReadFile(sharedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(sharedPath, []byte("{not json"), 0o644)).To(Succeed())
		}
		repair := func() { Expect(os.WriteFile(sharedPath, intact, 0o644)).To(Succeed()) }
		// saveUnshared saves the lockfile of installer while the shared
		// lockfile cannot be written, then repairs it.
		saveUnshared := func() {
			GinkgoHelper()
			Expect(installer.Lock.Save()).To(MatchError(lock.ErrNotShared))
			repair()
		}

		Context("after an install", func() {
			BeforeEach(func() {
				writeShared(map[string]map[string]string{})
				installer = open()
				mustInstall(installer, install.Request{})
				fail()
			})

			It("saves the install without sharing it", func() {
				// when
				err := installer.Lock.Save()

				// then
				Expect(err).To(MatchError(lock.ErrNotShared))
			})

			It("keeps the install for a later run", func() {
				// given
				saveUnshared()

				// when
				reopened := open()

				// then
				Expect(reopened.Missing(entryOf(reopened, "pdf"))).To(BeFalse())
				Expect(reopened.Lock.Changed()).To(Equal([]string{"pdf"}))
			})

			It("shares the install with the next save", func() {
				// given
				saveUnshared()
				reopened := open()

				// when
				err := reopened.Lock.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readShared().Skills["pdf"].Source).To(Equal("o/r"))
				Expect(open().Lock.Changed()).To(BeEmpty())
			})
		})

		Context("after a removal", func() {
			BeforeEach(func() {
				writeShared(map[string]map[string]string{})
				installer = open()
				mustInstall(installer, install.Request{})
				Expect(installer.Lock.Save()).To(Succeed())
				Expect(installer.Uninstall("pdf")).To(Succeed())
				fail()
			})

			It("saves the removal without sharing it", func() {
				// when
				err := installer.Lock.Save()

				// then
				Expect(err).To(MatchError(lock.ErrNotShared))
			})

			It("keeps the shared entry until the removal is shared", func() {
				// given
				saveUnshared()

				// when
				sharedFile := readShared()

				// then
				Expect(sharedFile.Has("pdf")).To(BeTrue())
			})

			It("does not restore the skill from the shared lockfile in a later run", func() {
				// given
				saveUnshared()

				// when
				reopened := open()

				// then
				Expect(reopened.Lock.Skills).NotTo(ContainElement(HaveField("Name", "pdf")), "not restored from the shared lockfile")
			})

			It("shares the removal with the next save", func() {
				// given
				saveUnshared()
				reopened := open()

				// when
				err := reopened.Lock.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readShared().Has("pdf")).To(BeFalse())
			})
		})

		Context("after removing the only skill before faehigkeiten had a lockfile", func() {
			BeforeEach(func() {
				installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills", ".agents/skills")
				writeShared(map[string]map[string]string{"pdf": {
					"source": "o/r", "sourceType": "github", "commit": "c1", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x",
				}})
				installer = open()
				Expect(filepath.Join(project, lock.FileName)).NotTo(BeAnExistingFile())
				Expect(installer.Uninstall("pdf")).To(Succeed())
				fail()
			})

			It("saves the removal to a new lockfile without sharing it", func() {
				// when
				err := installer.Lock.Save()

				// then
				Expect(err).To(MatchError(lock.ErrNotShared))
				Expect(filepath.Join(project, lock.FileName)).To(BeAnExistingFile())
			})

			It("does not restore the skill from the shared lockfile in a later run", func() {
				// given
				saveUnshared()

				// when
				reopened := open()

				// then
				Expect(reopened.Lock.Skills).NotTo(ContainElement(HaveField("Name", "pdf")), "not restored from the shared lockfile")
			})

			It("shares the removal with the next save", func() {
				// given
				saveUnshared()
				reopened := open()

				// when
				err := reopened.Lock.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readShared().Has("pdf")).To(BeFalse())
			})
		})

		Context("after an update", func() {
			BeforeEach(func() {
				writeShared(map[string]map[string]string{})
				installer = open()
				mustInstall(installer, install.Request{})
				Expect(installer.Lock.Save()).To(Succeed())
				updated := *checkout
				updated.Commit = "c2"
				mustInstall(installer, install.Request{Checkout: &updated, Force: true})
				fail()
			})

			It("saves the update without sharing it", func() {
				// when
				err := installer.Lock.Save()

				// then
				Expect(err).To(MatchError(lock.ErrNotShared))
			})

			It("keeps the update over the shared entry it replaces in a later run", func() {
				// given
				saveUnshared()

				// when
				reopened := open()

				// then
				Expect(entryOf(reopened, "pdf").Commit).To(Equal("c2"))
			})

			It("shares the update with the next save", func() {
				// given
				saveUnshared()
				reopened := open()

				// when
				err := reopened.Lock.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readShared().Skills["pdf"].Commit).To(Equal("c2"))
			})
		})
	})

	Describe("global lockfile", func() {
		const tree = "0123456789abcdef0123456789abcdef01234567"
		var (
			home, globalPath string
			target           install.Target
		)

		readGlobal := func() *skillslock.File {
			GinkgoHelper()
			sharedFile, err := skillslock.Load(globalPath, skillslock.Global)
			Expect(err).NotTo(HaveOccurred())
			return sharedFile
		}

		BeforeEach(func() {
			home = GinkgoT().TempDir()
			GinkgoT().Setenv("XDG_STATE_HOME", "")
			globalPath = skillslock.GlobalPath(home)
			Expect(skillslock.Create(globalPath, skillslock.Global)).To(Succeed())
			target = install.Target{Scope: agent.ScopeGlobal, Home: home}
		})

		It("is found below the home directory", func() {
			// when
			path := install.SharedPath(target)

			// then
			Expect(path).To(Equal(globalPath))
		})

		Context("with a tree hash for every checkout", func() {
			var (
				lockfile  *lock.File
				installer *install.Installer
			)

			BeforeEach(func() {
				var err error
				lockfile, err = lock.Load(filepath.Join(GinkgoT().TempDir(), lock.GlobalFileName))
				Expect(err).NotTo(HaveOccurred())
				installer = &install.Installer{Target: target, Lock: lockfile, Registry: registry, Now: func() time.Time { return now }}
				shared, err := installer.AttachShared(globalPath, nil)
				Expect(err).NotTo(HaveOccurred())
				shared.TreeHash = func(*source.Checkout, string) string { return tree }
			})

			It("installs without a canonical copy", func() {
				// when
				entry, err := installer.Install(install.Request{Skill: pdf, Checkout: checkout, Agents: []agent.Agent{claude}})

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(entry.Agents).To(Equal([]string{"claude-code"}), "global installs need no canonical copy")
			})

			It("records tree hashes and timestamps", func() {
				// given
				mustInstall(installer, install.Request{})

				// when
				err := lockfile.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				written := readGlobal().Skills["pdf"]
				Expect(written.SourceURL).To(Equal("https://github.com/o/r.git"))
				Expect(written.SkillFolderHash).To(Equal(tree))
				Expect(written.InstalledAt).To(Equal("2026-12-01T10:00:00.000Z"))
				Expect(written.UpdatedAt).To(Equal("2026-12-01T10:00:00.000Z"))
			})
		})

		It("computes the tree hash of an install shared in a later run", func() {
			// given
			intact, err := os.ReadFile(globalPath)
			Expect(err).NotTo(HaveOccurred())
			lockfilePath := filepath.Join(GinkgoT().TempDir(), lock.GlobalFileName)
			openGlobal := func() *install.Installer {
				lockfile, err := lock.Load(lockfilePath)
				Expect(err).NotTo(HaveOccurred())
				installer := &install.Installer{Target: target, Lock: lockfile, Registry: registry, Now: func() time.Time { return now }}
				shared, err := installer.AttachShared(globalPath, nil)
				Expect(err).NotTo(HaveOccurred())
				shared.TreeHash = func(requested *source.Checkout, skillPath string) string {
					if requested.URL == checkout.URL && requested.Commit == checkout.Commit && skillPath == "skills/pdf" {
						return tree
					}
					return ""
				}
				return installer
			}
			installer := openGlobal()
			mustInstall(installer, install.Request{})
			Expect(os.WriteFile(globalPath, []byte("{not json"), 0o644)).To(Succeed())
			Expect(installer.Lock.Save()).To(MatchError(lock.ErrNotShared))
			Expect(os.WriteFile(globalPath, intact, 0o644)).To(Succeed())
			reopened := openGlobal()

			// when
			err = reopened.Lock.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(readGlobal().Skills["pdf"].SkillFolderHash).To(Equal(tree))
		})
	})
})
