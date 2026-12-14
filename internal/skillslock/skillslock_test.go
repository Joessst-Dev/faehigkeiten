package skillslock_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

func TestSkillsLock(t *testing.T) {
	RegisterFailHandler(Fail)
	RunSpecs(t, "Skills Lock Suite")
}

var _ = Describe("Hash", func() {
	hash := func(files map[string]string) string {
		dir := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, files)).To(Succeed())
		hashed, err := skillslock.Hash(dir)
		Expect(err).NotTo(HaveOccurred())
		return hashed
	}

	DescribeTable("matches the test vectors of the skills CLI",
		func(files map[string]string, want string) {
			// when
			hashed := hash(files)

			// then
			Expect(hashed).To(Equal(want))
		},
		Entry("an empty folder", nil, "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"),
		Entry("a SKILL.md alone", map[string]string{"SKILL.md": "# hi\n"}, "93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55"),
		Entry("a SKILL.md and a nested file", map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"}, "b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24"),
	)

	It("leaves out what the skills CLI does not install and turns CRLF into LF in text files", func() {
		// given
		base := hash(map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"})

		// when
		hashed := hash(map[string]string{
			"SKILL.md": "a\r\n", "docs/b.md": "b\n", "metadata.json": "{}",
			".git/HEAD": "x", "__pycache__/c.pyc": "x", "docs/metadata.json": "{}",
		})

		// then
		Expect(hashed).To(Equal(base))
	})

	It("keeps CRLF in binary files", func() {
		// given
		withLF := hash(map[string]string{"SKILL.md": "a\n\x00"})

		// when
		withCRLF := hash(map[string]string{"SKILL.md": "a\r\n\x00"})

		// then
		Expect(withCRLF).NotTo(Equal(withLF))
	})

	It("follows symlinks inside the skill folder only", func() {
		// given
		if os.Getenv("GOOS") == "windows" {
			Skip("symlinks")
		}
		outside := GinkgoT().TempDir()
		Expect(os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)).To(Succeed())
		dir := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"})).To(Succeed())
		Expect(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "leak"))).To(Succeed())
		Expect(os.Symlink("docs", filepath.Join(dir, "more"))).To(Succeed())
		want := hash(map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n", "more/b.md": "b\n"})

		// when
		hashed, err := skillslock.Hash(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(hashed).To(Equal(want))
	})

	It("hashes the SKILL.md alone for the skill-file scope", func() {
		// given
		dir := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, map[string]string{"SKILL.md": "# hi\n", "other": "x"})).To(Succeed())

		// when
		hashed, err := skillslock.HashSkillFile(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(hashed).To(Equal("93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55"))
	})
})

var _ = Describe("Lockfile", func() {
	DescribeTable("writes a lockfile back byte for byte",
		func(fileName string, kind skillslock.Kind) {
			// given
			data, err := os.ReadFile(filepath.Join("testdata", fileName))
			Expect(err).NotTo(HaveOccurred())
			file, err := skillslock.Parse(data, kind)
			Expect(err).NotTo(HaveOccurred())

			// when
			marshalled, err := file.Marshal()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(marshalled).To(Equal(data), fileName)
		},
		Entry("a project lockfile", "project.json", skillslock.Project),
		Entry("a global lockfile", "global.json", skillslock.Global),
	)

	It("decodes the entries of a project lockfile", func() {
		// when
		file, err := skillslock.Load(filepath.Join("testdata", "project.json"), skillslock.Project)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(file.Version).To(Equal(2))
		pdf := file.Skills["pdf"]
		Expect(pdf.Source).To(Equal("anthropics/skills"))
		Expect(pdf.SourceType).To(Equal(skillslock.TypeGitHub))
		Expect(pdf.Commit).To(Equal("c82f95bc9d46711013adb11f692bcd915f559ce0"))
		Expect(file.Skills["lab"].ComputedHashScope).To(Equal(skillslock.ScopeSkillFile))
	})

	DescribeTable("derives the skill directory from the skill path",
		func(name, want string) {
			// given
			file, err := skillslock.Load(filepath.Join("testdata", "project.json"), skillslock.Project)
			Expect(err).NotTo(HaveOccurred())

			// when
			dir := file.Skills[name].SkillDir()

			// then
			Expect(dir).To(Equal(want))
		},
		Entry("a skill in a subdirectory", "pdf", "skills/pdf"),
		Entry("a skill at the source root", "lab", ""),
	)

	It("decodes the entries of a global lockfile", func() {
		// when
		file, err := skillslock.Load(filepath.Join("testdata", "global.json"), skillslock.Global)

		// then
		Expect(err).NotTo(HaveOccurred())
		brainstorming := file.Skills["brainstorming"]
		Expect(brainstorming.SourceURL).To(Equal("https://github.com/obra/superpowers.git"))
		Expect(brainstorming.InstalledAt).To(Equal("2026-12-12T18:35:16.539Z"))
	})

	Context("with changed, new and deleted entries", func() {
		var file *skillslock.File

		BeforeEach(func() {
			var err error
			file, err = skillslock.Load(filepath.Join("testdata", "project.json"), skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
			mine := file.Skills["mine"]
			mine.ComputedHash = "new"
			file.Set("mine", mine)
			file.Set("new", skillslock.Entry{Source: "o/r", SourceType: "github", ComputedHash: "h", Ref: "main"})
			Expect(file.Delete("docs")).To(BeTrue())
		})

		It("leaves the deleted entries out", func() {
			// when
			data, err := file.Marshal()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(decodeSkills(data)).NotTo(HaveKey("docs"))
		})

		It("keeps the unknown fields of changed entries", func() {
			// when
			data, err := file.Marshal()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(decodeSkills(data)["mine"]).To(Equal(map[string]any{
				"computedHash": "new", "installMode": "copy", "skillPath": "mine/SKILL.md", "source": "./skills", "sourceType": "local",
			}))
		})

		It("writes the keys of new entries sorted", func() {
			// when
			data, err := file.Marshal()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring(`"new": {
      "computedHash": "h",
      "ref": "main",
      "source": "o/r",
      "sourceType": "github"
    },`))
		})
	})

	It("refuses newer versions", func() {
		// when
		_, err := skillslock.Parse([]byte(`{"version":3,"skills":{}}`), skillslock.Project)

		// then
		Expect(err).To(MatchError(skillslock.ErrUnsupportedVersion))
	})

	DescribeTable("refuses invalid files",
		func(data string) {
			// when
			_, err := skillslock.Parse([]byte(data), skillslock.Project)

			// then
			Expect(err).To(HaveOccurred())
		},
		Entry("without a version", `{"skills":{}}`),
		Entry("with invalid JSON", `{"version":2,"skills":`),
	)

	It("creates an empty project lockfile like the skills CLI", func() {
		// given
		lockfilePath := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)

		// when
		err := skillslock.Create(lockfilePath, skillslock.Project)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(os.ReadFile(lockfilePath)).To(BeEquivalentTo("{\n  \"skills\": {},\n  \"version\": 2\n}\n"))
	})

	It("does not create a lockfile that exists", func() {
		// given
		lockfilePath := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)
		Expect(skillslock.Create(lockfilePath, skillslock.Project)).To(Succeed())

		// when
		err := skillslock.Create(lockfilePath, skillslock.Project)

		// then
		Expect(err).To(MatchError(fs.ErrExist))
	})

	It("creates an empty global lockfile and its directory like the skills CLI", func() {
		// given
		lockfilePath := filepath.Join(GinkgoT().TempDir(), "g", skillslock.GlobalFileName)

		// when
		err := skillslock.Create(lockfilePath, skillslock.Global)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(os.ReadFile(lockfilePath)).To(BeEquivalentTo("{\n  \"dismissed\": {},\n  \"skills\": {},\n  \"version\": 3\n}\n"))
	})

	It("keeps every entry when updated concurrently", func() {
		// given
		lockfilePath := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)

		// when
		updateConcurrently(lockfilePath, 8)

		// then
		Expect(skillslock.Load(lockfilePath, skillslock.Project)).To(HaveField("Skills", HaveLen(8)))
		Expect(os.ReadDir(filepath.Dir(lockfilePath))).To(HaveLen(1))
	})

	It("breaks a stale mutex", func() {
		// given
		lockfilePath := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)
		Expect(os.WriteFile(lockfilePath+".lock", nil, 0o644)).To(Succeed())
		old := time.Now().Add(-time.Minute)
		Expect(os.Chtimes(lockfilePath+".lock", old, old)).To(Succeed())

		// when
		err := skillslock.Update(lockfilePath, skillslock.Project, func(*skillslock.File) error { return nil })

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(lockfilePath + ".lock").NotTo(BeAnExistingFile())
	})

	It("gives the same content the same fingerprint", func() {
		// given
		entry := skillslock.Entry{Source: "o/r", SourceType: "github", ComputedHash: "a"}
		first := entry.Fingerprint(skillslock.Project)

		// when
		second := entry.Fingerprint(skillslock.Project)

		// then
		Expect(second).NotTo(BeEmpty())
		Expect(second).To(Equal(first))
	})

	It("changes the fingerprint with the content", func() {
		// given
		entry := skillslock.Entry{Source: "o/r", SourceType: "github", ComputedHash: "a"}
		before := entry.Fingerprint(skillslock.Project)
		entry.ComputedHash = "b"

		// when
		after := entry.Fingerprint(skillslock.Project)

		// then
		Expect(after).NotTo(Equal(before))
	})

	It("formats timestamps like JavaScript", func() {
		// given
		instant := time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.FixedZone("x", 3600))

		// when
		formatted := skillslock.Timestamp(instant)

		// then
		Expect(formatted).To(Equal("2026-01-02T02:04:05.006Z"))
	})

	DescribeTable("finds the global lockfile",
		func(stateHome, want string) {
			// given
			GinkgoT().Setenv("XDG_STATE_HOME", stateHome)

			// when
			globalPath := skillslock.GlobalPath("/home/u")

			// then
			Expect(globalPath).To(Equal(want))
		},
		Entry("in the home directory without XDG_STATE_HOME", "", filepath.Join("/home/u", ".agents", ".skill-lock.json")),
		Entry("in XDG_STATE_HOME when it is set", "/state", filepath.Join("/state", "skills", ".skill-lock.json")),
	)
})

var _ = Describe("Upgrade", func() {
	legacy := func(files [][2]string) string {
		hasher := sha256.New()
		for _, file := range files {
			hasher.Write([]byte(file[0] + file[1]))
		}
		return hex.EncodeToString(hasher.Sum(nil))
	}

	Context("of a version 1 project lockfile", func() {
		var (
			project string
			file    *skillslock.File
		)

		BeforeEach(func() {
			project = GinkgoT().TempDir()
			files := map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"}
			Expect(testutil.WriteFiles(filepath.Join(project, ".agents", "skills", "ok"), files)).To(Succeed())
			Expect(testutil.WriteFiles(filepath.Join(project, ".agents", "skills", "edited"), files)).To(Succeed())
			old := legacy([][2]string{{"docs/b.md", "b\n"}, {"SKILL.md", "a\n"}}) // localeCompare order
			var err error
			file, err = skillslock.Parse([]byte(`{"version":1,"skills":{
			"ok":{"source":"o/r","sourceType":"github","computedHash":"`+old+`"},
			"edited":{"source":"o/r","sourceType":"github","computedHash":"0000"},
			"gone":{"source":"o/r","sourceType":"github","computedHash":"`+old+`"}}}`), skillslock.Project)
			Expect(err).NotTo(HaveOccurred())
		})

		It("raises the version to 2", func() {
			// when
			file.Upgrade(project)

			// then
			Expect(file.Version).To(Equal(2))
		})

		It("keeps version 1 hashes that match the installed files", func() {
			// when
			file.Upgrade(project)

			// then
			Expect(file.Skills["ok"].ComputedHash).To(Equal("b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24"))
		})

		It("clears version 1 hashes of edited skills", func() {
			// when
			file.Upgrade(project)

			// then
			Expect(file.Skills["edited"].ComputedHash).To(BeEmpty())
		})

		It("clears version 1 hashes of skills that are not installed", func() {
			// when
			file.Upgrade(project)

			// then
			Expect(file.Skills["gone"].ComputedHash).To(BeEmpty())
		})

		It("writes the upgraded lockfile as version 2", func() {
			// given
			file.Upgrade(project)

			// when
			data, err := file.Marshal()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring(`"version": 2`))
		})
	})

	It("drops the content hash of global version 2 entries", func() {
		// given
		file, err := skillslock.Parse([]byte(`{"version":2,"skills":{"a":{"source":"o/r","sourceType":"github","sourceUrl":"","contentHash":"x","installedAt":"","updatedAt":""}}}`), skillslock.Global)
		Expect(err).NotTo(HaveOccurred())
		file.Upgrade("")

		// when
		data, err := file.Marshal()

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).NotTo(ContainSubstring("contentHash"))
		Expect(string(data)).To(ContainSubstring(`"skillFolderHash": ""`))
	})
})

var _ = Describe("Sources", func() {
	DescribeTable("maps sources of the skills CLI",
		func(entry skillslock.Entry, want string) {
			// when
			sourceURL, err := entry.SourceOf("/project")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(sourceURL).To(Equal(want))
		},
		Entry("github shorthand", skillslock.Entry{Source: "o/r", SourceType: "github"}, "https://github.com/o/r"),
		Entry("github URL", skillslock.Entry{Source: "o/r", SourceType: "github", SourceURL: "https://github.com/o/r.git"}, "https://github.com/o/r"),
		Entry("gitlab", skillslock.Entry{Source: "https://gitlab.com/g/r.git", SourceType: "gitlab", SourceURL: "https://gitlab.com/g/r.git"}, "https://gitlab.com/g/r.git"),
		Entry("ssh", skillslock.Entry{Source: "git@host:o/r.git", SourceType: "git"}, "git@host:o/r.git"),
		Entry("relative local", skillslock.Entry{Source: "./skills", SourceType: "local"}, filepath.FromSlash("/project/skills")),
	)

	It("rejects unsupported sources", func() {
		// given
		entry := skillslock.Entry{Source: "https://x", SourceType: "well-known"}

		// when
		_, err := entry.SourceOf("")

		// then
		Expect(err).To(MatchError(skillslock.ErrUnsupportedSource))
	})

	DescribeTable("tells the source types faehigkeiten supports",
		func(sourceType string, want bool) {
			// when
			supported := skillslock.Supported(sourceType)

			// then
			Expect(supported).To(Equal(want))
		},
		Entry("downloads are not supported", "download", false),
		Entry("local directories are supported", "local", true),
	)

	DescribeTable("records faehigkeiten sources",
		func(sourceURL string, kind skillslock.Kind, want [3]string) {
			// given
			var entry skillslock.Entry

			// when
			entry.SetSource(sourceURL, "/p", kind)

			// then
			Expect(fields(entry)).To(Equal(want))
		},
		Entry("a GitHub repository in a project lockfile", "https://github.com/o/r", skillslock.Project, [3]string{"o/r", "github", ""}),
		Entry("a GitHub repository in a global lockfile", "https://github.com/o/r", skillslock.Global, [3]string{"o/r", "github", "https://github.com/o/r.git"}),
		Entry("a GitLab repository", "https://gitlab.com/g/r", skillslock.Project, [3]string{"https://gitlab.com/g/r", "gitlab", "https://gitlab.com/g/r"}),
		Entry("another git repository", "git@host:o/r.git", skillslock.Project, [3]string{"git@host:o/r.git", "git", "git@host:o/r.git"}),
	)

	It("records local sources relative to the project", func() {
		// given
		local := filepath.Join(GinkgoT().TempDir(), "skills")
		var entry skillslock.Entry

		// when
		entry.SetSource(local, filepath.Dir(local), skillslock.Project)

		// then
		Expect(fields(entry)).To(Equal([3]string{"./skills", "local", ""}))
	})

	DescribeTable("names the SKILL.md of a skill directory",
		func(dir, want string) {
			// when
			skillPath := skillslock.SkillPathFor(dir)

			// then
			Expect(skillPath).To(Equal(want))
		},
		Entry("a subdirectory", "skills/pdf", "skills/pdf/SKILL.md"),
		Entry("the source root", "", "SKILL.md"),
	)
})

// fields returns the source fields of an entry.
func fields(entry skillslock.Entry) [3]string {
	return [3]string{entry.Source, entry.SourceType, entry.SourceURL}
}

// decodeSkills returns the skills of the marshalled lockfile data.
func decodeSkills(data []byte) map[string]map[string]any {
	GinkgoHelper()
	var doc struct {
		Skills map[string]map[string]any `json:"skills"`
	}
	Expect(json.Unmarshal(data, &doc)).To(Succeed())
	return doc.Skills
}

// updateConcurrently adds count entries to the project lockfile at
// lockfilePath, each from its own goroutine.
func updateConcurrently(lockfilePath string, count int) {
	GinkgoHelper()
	var group sync.WaitGroup
	for i := range count {
		group.Go(func() {
			defer GinkgoRecover()
			Expect(skillslock.Update(lockfilePath, skillslock.Project, func(file *skillslock.File) error {
				file.Set(string(rune('a'+i)), skillslock.Entry{Source: "o/r", SourceType: "github"})
				return nil
			})).To(Succeed())
		})
	}
	group.Wait()
}
