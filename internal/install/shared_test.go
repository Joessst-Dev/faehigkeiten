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
		reg                          *agent.Registry
		claude                       agent.Agent
		co                           *source.Checkout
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
		f, err := skillslock.Load(sharedPath, skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		return f
	}

	// open loads both lockfiles like app.Installer does.
	open := func() *install.Installer {
		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		in := &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lf, Registry: reg, Now: func() time.Time { return now }}
		_, err = in.AttachShared(sharedPath, []string{"claude-code"})
		Expect(err).NotTo(HaveOccurred())
		return in
	}

	installed := func(name, content string, dirs ...string) {
		for _, d := range dirs {
			Expect(testutil.WriteFiles(filepath.Join(project, d, name), map[string]string{"SKILL.md": content})).To(Succeed())
		}
	}

	BeforeEach(func() {
		repoDir = GinkgoT().TempDir()
		project = GinkgoT().TempDir()
		sharedPath = filepath.Join(project, skillslock.ProjectFileName)
		Expect(testutil.WriteFiles(repoDir, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "PDF", "1.0.0"),
		})).To(Succeed())
		reg = agent.NewRegistry(nil)
		claude, _ = reg.Get("claude-code")
		co = &source.Checkout{URL: "https://github.com/o/r", Ref: "main", Commit: "c1", Dir: repoDir}
		skills, err := skill.Discover(repoDir)
		Expect(err).NotTo(HaveOccurred())
		pdf = skills[0]
	})

	It("is not attached without a skills CLI lockfile", func() {
		in := open()
		Expect(in.Shared).To(BeNil())
		Expect(in.Lock.OnSave).To(BeNil())
	})

	It("manages the skills it records that are on disk", func() {
		installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills")
		writeShared(map[string]map[string]string{"pdf": {
			"source": "o/r", "sourceType": "github", "commit": "c1", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x",
		}})
		in := open()
		e, ok := in.Lock.Get("pdf")
		Expect(ok).To(BeTrue())
		Expect(e.Source).To(Equal("https://github.com/o/r"))
		Expect(e.Path).To(Equal("skills/pdf"))
		Expect(e.Commit).To(Equal("c1"))
		Expect(e.Agents).To(Equal([]string{"claude-code"}))
		Expect(e.Tracking).To(Equal(lock.TrackVersion))
		Expect(e.Version).To(Equal("1.0.0"))
		Expect(e.Hash).NotTo(BeEmpty())
		Expect(e.SkillsLock).NotTo(BeEmpty())
		Expect(in.Unmanaged()).To(BeEmpty())
		Expect(in.Missing(e)).To(BeFalse())
		Expect(in.Lock.Changed()).To(BeEmpty(), "taken from the shared lockfile, so not written back")
	})

	It("records missing skills for the default agents and the canonical copy", func() {
		writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "computedHash": "x"}})
		in := open()
		e, _ := in.Lock.Get("pdf")
		Expect(in.Missing(e)).To(BeTrue())
		Expect(e.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
		Expect(install.RestoreTracking(e, pdf)).To(Equal(lock.TrackVersion))
	})

	It("lists skills of unsupported sources as foreign and leaves them alone", func() {
		installed("docs", testutil.SkillMD("docs", "Docs", ""), ".claude/skills")
		writeShared(map[string]map[string]string{"docs": {"source": "https://docs.example.com", "sourceType": "well-known", "computedHash": "x"}})
		in := open()
		Expect(in.Lock.Skills).To(BeEmpty())
		Expect(in.Lock.Foreign).To(HaveLen(1))
		Expect(in.Lock.Foreign[0].Name).To(Equal("docs"))
		Expect(in.Unmanaged()).To(BeEmpty())
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}, Name: "docs"})
		Expect(err).To(MatchError(install.ErrConflict))
		before, _ := os.ReadFile(sharedPath)
		Expect(in.Lock.Save()).To(Succeed())
		Expect(os.ReadFile(sharedPath)).To(Equal(before))
	})

	It("writes installs to the shared lockfile with a canonical copy", func() {
		writeShared(map[string]map[string]string{})
		in := open()
		e, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
		canonical := filepath.Join(project, ".agents", "skills", "pdf")
		Expect(filepath.Join(canonical, "SKILL.md")).To(BeAnExistingFile())
		Expect(in.Lock.Save()).To(Succeed())

		se := readShared().Skills["pdf"]
		Expect(se.Source).To(Equal("o/r"))
		Expect(se.SourceType).To(Equal(skillslock.TypeGitHub))
		Expect(se.Ref).To(Equal("main"))
		Expect(se.Commit).To(Equal("c1"))
		Expect(se.SkillPath).To(Equal("skills/pdf/SKILL.md"))
		want, _ := skillslock.Hash(canonical)
		Expect(se.ComputedHash).To(Equal(want))

		e, _ = in.Lock.Get("pdf")
		Expect(e.SkillsLock).To(Equal(se.Fingerprint(skillslock.Project)))
		got, _ := open().Lock.Get("pdf")
		Expect(got).To(Equal(e), "nothing changed since the last sync")
	})

	It("removes uninstalled skills from the shared lockfile", func() {
		writeShared(map[string]map[string]string{})
		in := open()
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())
		Expect(in.Uninstall("pdf")).To(Succeed())
		Expect(in.Lock.Save()).To(Succeed())
		Expect(readShared().Skills).To(BeEmpty())
	})

	It("forgets skills the skills CLI removed", func() {
		writeShared(map[string]map[string]string{})
		in := open()
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())
		writeShared(map[string]map[string]string{})
		in = open()
		Expect(in.Lock.Skills).To(BeEmpty())
		Expect(in.Lock.Changed()).To(BeEmpty())
	})

	It("shares skills installed before the shared lockfile existed", func() {
		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		plain := &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lf, Registry: reg}
		_, err = plain.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(lf.Save()).To(Succeed())

		Expect(skillslock.Create(sharedPath, skillslock.Project)).To(Succeed())
		in := open()
		Expect(in.Lock.Changed()).To(Equal([]string{"pdf"}))
		Expect(in.Lock.Save()).To(Succeed())
		Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
		se, ok := readShared().Skills["pdf"]
		Expect(ok).To(BeTrue())
		Expect(se.ComputedHash).NotTo(BeEmpty())
		e, _ := in.Lock.Get("pdf")
		Expect(e.Agents).To(ContainElement(install.CanonicalAgent))
		Expect(e.SkillsLock).To(Equal(se.Fingerprint(skillslock.Project)))
	})

	It("takes over updates made by the skills CLI", func() {
		writeShared(map[string]map[string]string{})
		in := open()
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}, Bundle: "starter"})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())

		// The skills CLI updates the skill to 2.0.0.
		updated := testutil.SkillMD("pdf", "PDF", "2.0.0")
		installed("pdf", updated, ".claude/skills", ".agents/skills")
		Expect(skillslock.Update(sharedPath, skillslock.Project, func(f *skillslock.File) error {
			se := f.Skills["pdf"]
			se.Commit = "c2"
			se.ComputedHash, _ = skillslock.Hash(filepath.Join(project, ".agents", "skills", "pdf"))
			f.Set("pdf", se)
			return nil
		})).To(Succeed())

		in = open()
		e, _ := in.Lock.Get("pdf")
		Expect(e.Commit).To(Equal("c2"))
		Expect(e.Version).To(Equal("2.0.0"))
		Expect(in.Modified(e)).To(BeFalse(), "the new content is not a local edit")
		Expect(e.Bundles).To(Equal([]string{"starter"}), "updated from the same source")
		Expect(in.Lock.Changed()).To(BeEmpty())
	})

	It("drops bundles when the skills CLI moves a skill to another source", func() {
		writeShared(map[string]map[string]string{})
		in := open()
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}, Bundle: "starter"})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())

		Expect(skillslock.Update(sharedPath, skillslock.Project, func(f *skillslock.File) error {
			se := f.Skills["pdf"]
			se.Source, se.Commit = "o/other", "c2"
			f.Set("pdf", se)
			return nil
		})).To(Succeed())

		in = open()
		e, _ := in.Lock.Get("pdf")
		Expect(e.Source).To(Equal("https://github.com/o/other"))
		Expect(e.Bundles).To(BeEmpty(), "as when installing from another source")
	})

	It("adopts skills into the canonical directory", func() {
		writeShared(map[string]map[string]string{})
		installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills")
		in := open()
		found := in.Adoptable()
		Expect(found).To(HaveLen(1))
		e, err := in.Adopt(install.AdoptRequest{Found: found[0], Checkout: co, Upstream: &pdf})
		Expect(err).NotTo(HaveOccurred())
		Expect(e.Agents).To(Equal([]string{"claude-code", install.CanonicalAgent}))
		Expect(filepath.Join(project, ".agents", "skills", "pdf", "SKILL.md")).To(BeAnExistingFile())
		Expect(in.Lock.Save()).To(Succeed())
		Expect(readShared().Skills).To(HaveKey("pdf"))
	})

	It("keeps the default branch of entries without a ref", func() {
		installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".agents/skills")
		writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "commit": "c0", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x"}})
		in := open()
		_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}, Force: true})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())
		se := readShared().Skills["pdf"]
		Expect(se.Ref).To(BeEmpty())
		Expect(se.Commit).To(Equal("c1"))
	})

	It("records local sources relative to the project", func() {
		local := filepath.Join(project, "my-skills")
		Expect(testutil.WriteFiles(local, map[string]string{"mine/SKILL.md": testutil.SkillMD("mine", "Mine", "")})).To(Succeed())
		skills, err := skill.Discover(local)
		Expect(err).NotTo(HaveOccurred())
		writeShared(map[string]map[string]string{})
		in := open()
		_, err = in.Install(install.Request{Skill: skills[0], Checkout: &source.Checkout{URL: local, Dir: local}, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())
		se := readShared().Skills["mine"]
		Expect(se.Source).To(Equal("./my-skills"))
		Expect(se.SourceType).To(Equal(skillslock.TypeLocal))
		got, _ := open().Lock.Get("mine")
		Expect(got.Source).To(Equal(local))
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
			want, err := skillslock.HashSkillFile(restored)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.WriteFiles(restored, map[string]string{"extra.md": "more\n"})).To(Succeed())
			writeShared(map[string]map[string]string{"pdf": {
				"source": "o/r", "sourceType": "github", "computedHash": want, "computedHashScope": skillslock.ScopeSkillFile,
			}})
			in := open()
			matches, recorded := in.Shared.MatchesRecorded("pdf", restored)
			Expect(recorded).To(BeTrue())
			Expect(matches).To(BeTrue())
		})

		It("checks a version 1 hash against the restored folder", func() {
			sum := sha256.Sum256([]byte("SKILL.md" + content))
			doc := map[string]any{"version": 1, "skills": map[string]any{"pdf": map[string]string{
				"source": "o/r", "sourceType": "github", "computedHash": hex.EncodeToString(sum[:]),
			}}}
			data, err := json.Marshal(doc)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(sharedPath, data, 0o644)).To(Succeed())
			in := open()
			Expect(filepath.Join(project, ".agents", "skills", "pdf")).NotTo(BeADirectory())
			matches, recorded := in.Shared.MatchesRecorded("pdf", restored)
			Expect(recorded).To(BeTrue())
			Expect(matches).To(BeTrue())

			Expect(testutil.WriteFiles(restored, map[string]string{"SKILL.md": content + "changed\n"})).To(Succeed())
			matches, recorded = in.Shared.MatchesRecorded("pdf", restored)
			Expect(recorded).To(BeTrue())
			Expect(matches).To(BeFalse())
		})

		It("reports other content and names it does not record", func() {
			writeShared(map[string]map[string]string{"pdf": {"source": "o/r", "sourceType": "github", "computedHash": "0000"}})
			in := open()
			matches, recorded := in.Shared.MatchesRecorded("pdf", restored)
			Expect(recorded).To(BeTrue())
			Expect(matches).To(BeFalse())
			_, recorded = in.Shared.MatchesRecorded("other", restored)
			Expect(recorded).To(BeFalse())
		})
	})

	Describe("when the shared lockfile cannot be written", func() {
		var good []byte
		fail := func() {
			var err error
			good, err = os.ReadFile(sharedPath)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(sharedPath, []byte("{not json"), 0o644)).To(Succeed())
		}
		repair := func() { Expect(os.WriteFile(sharedPath, good, 0o644)).To(Succeed()) }

		It("saves an install and shares it in a later run", func() {
			writeShared(map[string]map[string]string{})
			in := open()
			_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			fail()
			Expect(in.Lock.Save()).To(MatchError(lock.ErrNotShared))
			repair()

			in = open()
			e, ok := in.Lock.Get("pdf")
			Expect(ok).To(BeTrue())
			Expect(in.Missing(e)).To(BeFalse())
			Expect(in.Lock.Changed()).To(Equal([]string{"pdf"}))
			Expect(in.Lock.Save()).To(Succeed())
			Expect(readShared().Skills["pdf"].Source).To(Equal("o/r"))
			Expect(open().Lock.Changed()).To(BeEmpty())
		})

		It("saves a removal and shares it in a later run", func() {
			writeShared(map[string]map[string]string{})
			in := open()
			_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			Expect(in.Lock.Save()).To(Succeed())
			Expect(in.Uninstall("pdf")).To(Succeed())
			fail()
			Expect(in.Lock.Save()).To(MatchError(lock.ErrNotShared))
			repair()
			Expect(readShared().Has("pdf")).To(BeTrue())

			in = open()
			_, ok := in.Lock.Get("pdf")
			Expect(ok).To(BeFalse(), "not restored from the shared lockfile")
			Expect(in.Lock.Save()).To(Succeed())
			Expect(readShared().Has("pdf")).To(BeFalse())
		})

		It("saves the removal of the only skill before faehigkeiten had a lockfile", func() {
			installed("pdf", testutil.SkillMD("pdf", "PDF", "1.0.0"), ".claude/skills", ".agents/skills")
			writeShared(map[string]map[string]string{"pdf": {
				"source": "o/r", "sourceType": "github", "commit": "c1", "skillPath": "skills/pdf/SKILL.md", "computedHash": "x",
			}})
			in := open()
			Expect(filepath.Join(project, lock.FileName)).NotTo(BeAnExistingFile())
			Expect(in.Uninstall("pdf")).To(Succeed())
			fail()
			Expect(in.Lock.Save()).To(MatchError(lock.ErrNotShared))
			repair()
			Expect(filepath.Join(project, lock.FileName)).To(BeAnExistingFile())

			in = open()
			_, ok := in.Lock.Get("pdf")
			Expect(ok).To(BeFalse(), "not restored from the shared lockfile")
			Expect(in.Lock.Save()).To(Succeed())
			Expect(readShared().Has("pdf")).To(BeFalse())
		})

		It("keeps an update over the shared entry it replaces", func() {
			writeShared(map[string]map[string]string{})
			in := open()
			_, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			Expect(in.Lock.Save()).To(Succeed())
			co2 := *co
			co2.Commit = "c2"
			_, err = in.Install(install.Request{Skill: pdf, Checkout: &co2, Agents: []agent.Agent{claude}, Force: true})
			Expect(err).NotTo(HaveOccurred())
			fail()
			Expect(in.Lock.Save()).To(MatchError(lock.ErrNotShared))
			repair()

			in = open()
			e, _ := in.Lock.Get("pdf")
			Expect(e.Commit).To(Equal("c2"))
			Expect(in.Lock.Save()).To(Succeed())
			Expect(readShared().Skills["pdf"].Commit).To(Equal("c2"))
		})
	})

	Describe("global lockfile", func() {
		It("records tree hashes and timestamps", func() {
			home := GinkgoT().TempDir()
			GinkgoT().Setenv("XDG_STATE_HOME", "")
			path := skillslock.GlobalPath(home)
			Expect(skillslock.Create(path, skillslock.Global)).To(Succeed())
			lf, err := lock.Load(filepath.Join(GinkgoT().TempDir(), lock.GlobalFileName))
			Expect(err).NotTo(HaveOccurred())
			t := install.Target{Scope: agent.ScopeGlobal, Home: home}
			Expect(install.SharedPath(t)).To(Equal(path))
			in := &install.Installer{Target: t, Lock: lf, Registry: reg, Now: func() time.Time { return now }}
			sh, err := in.AttachShared(path, nil)
			Expect(err).NotTo(HaveOccurred())
			sh.TreeHash = func(*source.Checkout, string) string { return "0123456789abcdef0123456789abcdef01234567" }
			e, err := in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			Expect(e.Agents).To(Equal([]string{"claude-code"}), "global installs need no canonical copy")
			Expect(lf.Save()).To(Succeed())
			f, err := skillslock.Load(path, skillslock.Global)
			Expect(err).NotTo(HaveOccurred())
			se := f.Skills["pdf"]
			Expect(se.SourceURL).To(Equal("https://github.com/o/r.git"))
			Expect(se.SkillFolderHash).To(Equal("0123456789abcdef0123456789abcdef01234567"))
			Expect(se.InstalledAt).To(Equal("2026-12-01T10:00:00.000Z"))
			Expect(se.UpdatedAt).To(Equal("2026-12-01T10:00:00.000Z"))
		})

		It("computes the tree hash of an install shared in a later run", func() {
			home := GinkgoT().TempDir()
			GinkgoT().Setenv("XDG_STATE_HOME", "")
			path := skillslock.GlobalPath(home)
			Expect(skillslock.Create(path, skillslock.Global)).To(Succeed())
			good, err := os.ReadFile(path)
			Expect(err).NotTo(HaveOccurred())
			lfPath := filepath.Join(GinkgoT().TempDir(), lock.GlobalFileName)
			t := install.Target{Scope: agent.ScopeGlobal, Home: home}
			const tree = "0123456789abcdef0123456789abcdef01234567"
			openGlobal := func() *install.Installer {
				lf, err := lock.Load(lfPath)
				Expect(err).NotTo(HaveOccurred())
				in := &install.Installer{Target: t, Lock: lf, Registry: reg, Now: func() time.Time { return now }}
				sh, err := in.AttachShared(path, nil)
				Expect(err).NotTo(HaveOccurred())
				sh.TreeHash = func(c *source.Checkout, skillPath string) string {
					if c.URL == co.URL && c.Commit == co.Commit && skillPath == "skills/pdf" {
						return tree
					}
					return ""
				}
				return in
			}

			in := openGlobal()
			_, err = in.Install(install.Request{Skill: pdf, Checkout: co, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(path, []byte("{not json"), 0o644)).To(Succeed())
			Expect(in.Lock.Save()).To(MatchError(lock.ErrNotShared))
			Expect(os.WriteFile(path, good, 0o644)).To(Succeed())

			in = openGlobal()
			Expect(in.Lock.Save()).To(Succeed())
			f, err := skillslock.Load(path, skillslock.Global)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Skills["pdf"].SkillFolderHash).To(Equal(tree))
		})
	})
})
