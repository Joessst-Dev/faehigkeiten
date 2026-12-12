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
		h, err := skillslock.Hash(dir)
		Expect(err).NotTo(HaveOccurred())
		return h
	}

	It("matches the test vectors of the skills CLI", func() {
		Expect(hash(nil)).To(Equal("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"))
		Expect(hash(map[string]string{"SKILL.md": "# hi\n"})).To(Equal("93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55"))
		Expect(hash(map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"})).To(Equal("b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24"))
	})

	It("leaves out what the skills CLI does not install and normalizes line endings", func() {
		base := hash(map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"})
		Expect(hash(map[string]string{
			"SKILL.md": "a\r\n", "docs/b.md": "b\n", "metadata.json": "{}",
			".git/HEAD": "x", "__pycache__/c.pyc": "x", "docs/metadata.json": "{}",
		})).To(Equal(base))
		Expect(hash(map[string]string{"SKILL.md": "a\r\n\x00"})).NotTo(Equal(hash(map[string]string{"SKILL.md": "a\n\x00"})))
	})

	It("follows symlinks inside the skill folder only", func() {
		if os.Getenv("GOOS") == "windows" {
			Skip("symlinks")
		}
		outside := GinkgoT().TempDir()
		Expect(os.WriteFile(filepath.Join(outside, "secret"), []byte("s"), 0o644)).To(Succeed())
		dir := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"})).To(Succeed())
		Expect(os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "leak"))).To(Succeed())
		Expect(os.Symlink("docs", filepath.Join(dir, "more"))).To(Succeed())
		h, err := skillslock.Hash(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(h).To(Equal(hash(map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n", "more/b.md": "b\n"})))
	})

	It("hashes the SKILL.md alone for the skill-file scope", func() {
		dir := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, map[string]string{"SKILL.md": "# hi\n", "other": "x"})).To(Succeed())
		Expect(skillslock.HashSkillFile(dir)).To(Equal("93c36952d8843b33e68ae970ebabcc03e1687c9bb0dd1ecaf357060318952f55"))
	})
})

var _ = Describe("Lockfile", func() {
	It("writes a project lockfile back byte for byte", func() {
		for _, c := range []struct {
			file string
			kind skillslock.Kind
		}{{"project.json", skillslock.Project}, {"global.json", skillslock.Global}} {
			data, err := os.ReadFile(filepath.Join("testdata", c.file))
			Expect(err).NotTo(HaveOccurred())
			f, err := skillslock.Parse(data, c.kind)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Marshal()).To(Equal(data), c.file)
		}
	})

	It("decodes the entries", func() {
		f, err := skillslock.Load(filepath.Join("testdata", "project.json"), skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		Expect(f.Version).To(Equal(2))
		pdf := f.Skills["pdf"]
		Expect(pdf.Source).To(Equal("anthropics/skills"))
		Expect(pdf.SourceType).To(Equal(skillslock.TypeGitHub))
		Expect(pdf.Commit).To(Equal("c82f95bc9d46711013adb11f692bcd915f559ce0"))
		Expect(pdf.SkillDir()).To(Equal("skills/pdf"))
		Expect(f.Skills["lab"].SkillDir()).To(Equal(""))
		Expect(f.Skills["lab"].ComputedHashScope).To(Equal(skillslock.ScopeSkillFile))

		g, err := skillslock.Load(filepath.Join("testdata", "global.json"), skillslock.Global)
		Expect(err).NotTo(HaveOccurred())
		b := g.Skills["brainstorming"]
		Expect(b.SourceURL).To(Equal("https://github.com/obra/superpowers.git"))
		Expect(b.InstalledAt).To(Equal("2026-12-12T18:35:16.539Z"))
	})

	It("keeps unknown fields of changed entries and sorts keys", func() {
		f, err := skillslock.Load(filepath.Join("testdata", "project.json"), skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		e := f.Skills["mine"]
		e.ComputedHash = "new"
		f.Set("mine", e)
		f.Set("new", skillslock.Entry{Source: "o/r", SourceType: "github", ComputedHash: "h", Ref: "main"})
		Expect(f.Delete("docs")).To(BeTrue())
		data, err := f.Marshal()
		Expect(err).NotTo(HaveOccurred())
		var doc struct {
			Skills map[string]map[string]any `json:"skills"`
		}
		Expect(json.Unmarshal(data, &doc)).To(Succeed())
		Expect(doc.Skills).NotTo(HaveKey("docs"))
		Expect(doc.Skills["mine"]).To(Equal(map[string]any{
			"computedHash": "new", "installMode": "copy", "skillPath": "mine/SKILL.md", "source": "./skills", "sourceType": "local",
		}))
		Expect(string(data)).To(ContainSubstring(`"new": {
      "computedHash": "h",
      "ref": "main",
      "source": "o/r",
      "sourceType": "github"
    },`))
	})

	It("refuses newer versions and invalid files", func() {
		_, err := skillslock.Parse([]byte(`{"version":3,"skills":{}}`), skillslock.Project)
		Expect(err).To(MatchError(skillslock.ErrUnsupportedVersion))
		_, err = skillslock.Parse([]byte(`{"skills":{}}`), skillslock.Project)
		Expect(err).To(HaveOccurred())
		_, err = skillslock.Parse([]byte(`{"version":2,"skills":`), skillslock.Project)
		Expect(err).To(HaveOccurred())
	})

	It("creates empty lockfiles like the skills CLI", func() {
		dir := GinkgoT().TempDir()
		p := filepath.Join(dir, skillslock.ProjectFileName)
		Expect(skillslock.Create(p, skillslock.Project)).To(Succeed())
		Expect(os.ReadFile(p)).To(BeEquivalentTo("{\n  \"skills\": {},\n  \"version\": 2\n}\n"))
		Expect(skillslock.Create(p, skillslock.Project)).To(MatchError(fs.ErrExist))
		g := filepath.Join(dir, "g", skillslock.GlobalFileName)
		Expect(skillslock.Create(g, skillslock.Global)).To(Succeed())
		Expect(os.ReadFile(g)).To(BeEquivalentTo("{\n  \"dismissed\": {},\n  \"skills\": {},\n  \"version\": 3\n}\n"))
	})

	It("keeps every entry when updated concurrently", func() {
		p := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)
		var wg sync.WaitGroup
		for i := range 8 {
			wg.Go(func() {
				defer GinkgoRecover()
				Expect(skillslock.Update(p, skillslock.Project, func(f *skillslock.File) error {
					f.Set(string(rune('a'+i)), skillslock.Entry{Source: "o/r", SourceType: "github"})
					return nil
				})).To(Succeed())
			})
		}
		wg.Wait()
		f, err := skillslock.Load(p, skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		Expect(f.Skills).To(HaveLen(8))
		entries, _ := os.ReadDir(filepath.Dir(p))
		Expect(entries).To(HaveLen(1))
	})

	It("breaks a stale mutex", func() {
		p := filepath.Join(GinkgoT().TempDir(), skillslock.ProjectFileName)
		Expect(os.WriteFile(p+".lock", nil, 0o644)).To(Succeed())
		old := time.Now().Add(-time.Minute)
		Expect(os.Chtimes(p+".lock", old, old)).To(Succeed())
		Expect(skillslock.Update(p, skillslock.Project, func(*skillslock.File) error { return nil })).To(Succeed())
		Expect(p + ".lock").NotTo(BeAnExistingFile())
	})

	It("changes the fingerprint with the content", func() {
		e := skillslock.Entry{Source: "o/r", SourceType: "github", ComputedHash: "a"}
		fp := e.Fingerprint(skillslock.Project)
		Expect(fp).NotTo(BeEmpty())
		Expect(e.Fingerprint(skillslock.Project)).To(Equal(fp))
		e.ComputedHash = "b"
		Expect(e.Fingerprint(skillslock.Project)).NotTo(Equal(fp))
	})

	It("formats timestamps like JavaScript", func() {
		Expect(skillslock.Timestamp(time.Date(2026, 1, 2, 3, 4, 5, 6e6, time.FixedZone("x", 3600)))).To(Equal("2026-01-02T02:04:05.006Z"))
	})

	It("finds the global lockfile", func() {
		GinkgoT().Setenv("XDG_STATE_HOME", "")
		Expect(skillslock.GlobalPath("/home/u")).To(Equal(filepath.Join("/home/u", ".agents", ".skill-lock.json")))
		GinkgoT().Setenv("XDG_STATE_HOME", "/state")
		Expect(skillslock.GlobalPath("/home/u")).To(Equal(filepath.Join("/state", "skills", ".skill-lock.json")))
	})
})

var _ = Describe("Upgrade", func() {
	legacy := func(files [][2]string) string {
		h := sha256.New()
		for _, f := range files {
			h.Write([]byte(f[0] + f[1]))
		}
		return hex.EncodeToString(h.Sum(nil))
	}

	It("keeps version 1 hashes that match the installed files", func() {
		project := GinkgoT().TempDir()
		files := map[string]string{"SKILL.md": "a\n", "docs/b.md": "b\n"}
		Expect(testutil.WriteFiles(filepath.Join(project, ".agents", "skills", "ok"), files)).To(Succeed())
		Expect(testutil.WriteFiles(filepath.Join(project, ".agents", "skills", "edited"), files)).To(Succeed())
		old := legacy([][2]string{{"docs/b.md", "b\n"}, {"SKILL.md", "a\n"}}) // localeCompare order
		f, err := skillslock.Parse([]byte(`{"version":1,"skills":{
			"ok":{"source":"o/r","sourceType":"github","computedHash":"`+old+`"},
			"edited":{"source":"o/r","sourceType":"github","computedHash":"0000"},
			"gone":{"source":"o/r","sourceType":"github","computedHash":"`+old+`"}}}`), skillslock.Project)
		Expect(err).NotTo(HaveOccurred())
		f.Upgrade(project)
		Expect(f.Version).To(Equal(2))
		Expect(f.Skills["ok"].ComputedHash).To(Equal("b22c4d22aa319d2924312fa18fcbfedc88fa89c74dbd8f298c683e1caf7b7f24"))
		Expect(f.Skills["edited"].ComputedHash).To(BeEmpty())
		Expect(f.Skills["gone"].ComputedHash).To(BeEmpty())
		data, err := f.Marshal()
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(ContainSubstring(`"version": 2`))
	})

	It("drops the content hash of global version 2 entries", func() {
		f, err := skillslock.Parse([]byte(`{"version":2,"skills":{"a":{"source":"o/r","sourceType":"github","sourceUrl":"","contentHash":"x","installedAt":"","updatedAt":""}}}`), skillslock.Global)
		Expect(err).NotTo(HaveOccurred())
		f.Upgrade("")
		data, err := f.Marshal()
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).NotTo(ContainSubstring("contentHash"))
		Expect(string(data)).To(ContainSubstring(`"skillFolderHash": ""`))
	})
})

var _ = Describe("Sources", func() {
	DescribeTable("maps sources of the skills CLI",
		func(e skillslock.Entry, want string) {
			Expect(e.SourceOf("/project")).To(Equal(filepath.FromSlash(want)))
		},
		Entry("github shorthand", skillslock.Entry{Source: "o/r", SourceType: "github"}, "https://github.com/o/r"),
		Entry("github URL", skillslock.Entry{Source: "o/r", SourceType: "github", SourceURL: "https://github.com/o/r.git"}, "https://github.com/o/r"),
		Entry("gitlab", skillslock.Entry{Source: "https://gitlab.com/g/r.git", SourceType: "gitlab", SourceURL: "https://gitlab.com/g/r.git"}, "https://gitlab.com/g/r.git"),
		Entry("ssh", skillslock.Entry{Source: "git@host:o/r.git", SourceType: "git"}, "git@host:o/r.git"),
		Entry("relative local", skillslock.Entry{Source: "./skills", SourceType: "local"}, "/project/skills"),
	)

	It("rejects unsupported sources", func() {
		_, err := skillslock.Entry{Source: "https://x", SourceType: "well-known"}.SourceOf("")
		Expect(err).To(MatchError(skillslock.ErrUnsupportedSource))
		Expect(skillslock.Supported("download")).To(BeFalse())
		Expect(skillslock.Supported("local")).To(BeTrue())
	})

	It("records faehigkeiten sources", func() {
		var e skillslock.Entry
		e.SetSource("https://github.com/o/r", "/p", skillslock.Project)
		Expect(fields(e)).To(Equal([3]string{"o/r", "github", ""}))
		e.SetSource("https://github.com/o/r", "/p", skillslock.Global)
		Expect(fields(e)).To(Equal([3]string{"o/r", "github", "https://github.com/o/r.git"}))
		e.SetSource("https://gitlab.com/g/r", "/p", skillslock.Project)
		Expect(fields(e)).To(Equal([3]string{"https://gitlab.com/g/r", "gitlab", "https://gitlab.com/g/r"}))
		e.SetSource("git@host:o/r.git", "/p", skillslock.Project)
		Expect(fields(e)).To(Equal([3]string{"git@host:o/r.git", "git", "git@host:o/r.git"}))
		local := filepath.Join(GinkgoT().TempDir(), "skills")
		e.SetSource(local, filepath.Dir(local), skillslock.Project)
		Expect(fields(e)).To(Equal([3]string{"./skills", "local", ""}))
		Expect(skillslock.SkillPathFor("skills/pdf")).To(Equal("skills/pdf/SKILL.md"))
		Expect(skillslock.SkillPathFor("")).To(Equal("SKILL.md"))
	})
})

// fields returns the source fields of an entry.
func fields(e skillslock.Entry) [3]string { return [3]string{e.Source, e.SourceType, e.SourceURL} }
