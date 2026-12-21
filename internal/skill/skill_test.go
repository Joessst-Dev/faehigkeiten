package skill_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Parse", func() {
	It("reads name, description and top-level version", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: pdf\ndescription: Work with PDFs\nversion: 1.2.0\n---\nbody"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Name).To(Equal("pdf"))
		Expect(parsed.Description).To(Equal("Work with PDFs"))
		Expect(parsed.Version).To(Equal("1.2.0"))
		Expect(parsed.HasVersion()).To(BeTrue())
		Expect(parsed.Lenient).To(BeEmpty())
	})

	It("strips terminal escape sequences and bidi overrides", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: \"pdf\\e[2J\"\ndescription: \"safe\\u202Eevil\\nline\"\nversion: \"1.0\\a\"\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Name).To(Equal("pdf [2J"))
		Expect(parsed.Description).To(Equal("safeevil line"))
		Expect(parsed.Version).To(Equal("1.0"))
	})

	It("falls back to metadata.version", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\nmetadata:\n  author: me\n  version: \"2.0.1\"\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Version).To(Equal("2.0.1"))
	})

	It("stringifies numeric versions", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\nversion: 3\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Version).To(Equal("3"))
	})

	It("reports skills without version", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.HasVersion()).To(BeFalse())
	})

	It("fails without frontmatter", func() {
		// when
		_, err := skill.Parse([]byte("# just markdown"))

		// then
		Expect(err).To(MatchError(skill.ErrNoFrontmatter))
	})

	It("reads frontmatter with an unquoted colon in a value leniently", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: setup\ndescription: Use when integrating a library: installing the CLI, GinkgoT()/GinkgoTB().\nversion: 1.2.0\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Name).To(Equal("setup"))
		Expect(parsed.Description).To(Equal("Use when integrating a library: installing the CLI, GinkgoT()/GinkgoTB()."))
		Expect(parsed.Version).To(Equal("1.2.0"))
		Expect(parsed.Lenient).To(Equal("yaml: line 2: mapping values are not allowed in this context"))
	})

	It("keeps quotes and backslashes of a value read leniently", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\ndescription: Say \"hi\": C:\\tmp\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Description).To(Equal(`Say "hi": C:\tmp`))
	})

	It("leaves block scalars and nested maps alone when reading leniently", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\ndescription: a: b\nnotes: >\n  folded: text\nmetadata:\n  version: \"2.0.1\"\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Description).To(Equal("a: b"))
		Expect(parsed.Version).To(Equal("2.0.1"))
		Expect(parsed.Lenient).NotTo(BeEmpty())
	})

	It("keeps trailing comments out of values that need no quotes when reading leniently", func() {
		// when
		parsed, err := skill.Parse([]byte("---\nname: x\ndescription: a: b # kept\nversion: 1.2.0 # bumped, see: notes\nlicense: MIT # SPDX\n---\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Description).To(Equal("a: b # kept"))
		Expect(parsed.Version).To(Equal("1.2.0"))
		Expect(parsed.License.ID).To(Equal("MIT"))
	})

	DescribeTable("reads values that start with a reserved indicator leniently",
		func(description string) {
			// when
			parsed, err := skill.Parse([]byte("---\nname: x\ndescription: " + description + "\n---\n"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.Description).To(Equal(description))
			Expect(parsed.Lenient).NotTo(BeEmpty())
		},
		Entry("a backtick", "`fgk` installs skills"),
		Entry("an at sign", "@team owns it"),
		Entry("a percent sign", "%d placeholders"),
		Entry("bold text", "**Important**: read first"),
	)

	It("reads CRLF frontmatter leniently", func() {
		// when
		parsed, err := skill.Parse([]byte("---\r\nname: x\r\ndescription: a: b\r\n---\r\n"))

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Description).To(Equal("a: b"))
	})

	It("fails on frontmatter that stays invalid when read leniently", func() {
		// when
		_, err := skill.Parse([]byte("---\nname: [unclosed\n---\n"))

		// then
		var invalid *skill.FrontmatterError
		Expect(errors.As(err, &invalid)).To(BeTrue())
		Expect(err).To(MatchError("invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
	})

	It("reports a parse error on one line", func() {
		// when
		_, err := skill.Parse([]byte("---\nname: {a: b}\n---\n"))

		// then
		var invalid *skill.FrontmatterError
		Expect(errors.As(err, &invalid)).To(BeTrue())
		Expect(invalid.Reason).To(ContainSubstring("cannot unmarshal !!map into string"))
		Expect(invalid.Reason).NotTo(ContainSubstring("\n"))
	})

	It("describes a skill read leniently", func() {
		// given
		parsed, err := skill.Parse([]byte("---\nname: x\ndescription: a: b\n---\n"))
		Expect(err).NotTo(HaveOccurred())

		// when
		warning := parsed.LenientWarning("skills/x/SKILL.md")

		// then
		Expect(warning).To(Equal("skills/x/SKILL.md is not valid YAML (yaml: line 2: mapping values are not allowed in this context): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill"))
		Expect(skill.Skill{}.LenientWarning("SKILL.md")).To(BeEmpty())
	})
})

var _ = Describe("Discover", func() {
	var root string

	BeforeEach(func() {
		root = GinkgoT().TempDir()
		Expect(testutil.WriteFiles(root, map[string]string{
			"README.md":                   "repo",
			"skills/pdf/SKILL.md":         testutil.SkillMD("pdf", "PDFs", "1.0.0"),
			"skills/pdf/nested/SKILL.md":  testutil.SkillMD("inner", "ignored", ""),
			"skills/docx/SKILL.md":        "# no frontmatter",
			".git/skills/hidden/SKILL.md": testutil.SkillMD("hidden", "", ""),
			"other/deep/web/SKILL.md":     testutil.SkillMD("web", "Web", ""),
			"node_modules/dep/x/SKILL.md": testutil.SkillMD("dep", "", ""),
			"skills/broken/SKILL.md":      "---\nname: [unclosed\n---\n",
		})).To(Succeed())
	})

	It("finds all skill directories sorted by path", func() {
		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).To(HaveExactElements(
			HaveField("Path", "other/deep/web"),
			HaveField("Path", "skills/docx"),
			HaveField("Path", "skills/pdf"),
		))
	})

	It("falls back to the directory name", func() {
		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills[1].Name).To(Equal("docx"), "name falls back to the directory")
	})

	It("reads the version and directory of each skill", func() {
		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills[2].Version).To(Equal("1.0.0"))
		Expect(found.Skills[2].Dir).To(Equal(filepath.Join(root, "skills", "pdf")))
	})

	It("ignores symlinked SKILL.md files", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		secret := filepath.Join(GinkgoT().TempDir(), "secret")
		Expect(os.WriteFile(secret, []byte("---\nname: leaked\n---\n"), 0o644)).To(Succeed())
		Expect(os.MkdirAll(filepath.Join(root, "evil"), 0o755)).To(Succeed())
		Expect(os.Symlink(secret, filepath.Join(root, "evil", "SKILL.md"))).To(Succeed())

		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).NotTo(ContainElement(HaveField("Name", "leaked")))
	})

	It("skips skills whose path contains control characters", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("control characters are not allowed in Windows file names")
		}
		Expect(testutil.WriteFiles(root, map[string]string{
			"evil\x1b[2J/SKILL.md":  testutil.SkillMD("evil", "", ""),
			"worse\x1b[2J/SKILL.md": "---\nname: [unclosed\n---\n",
		})).To(Succeed())

		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).NotTo(ContainElement(HaveField("Name", "evil")))
		Expect(found.Invalid).NotTo(ContainElement(HaveField("Path", ContainSubstring("worse"))))
	})

	It("treats a root SKILL.md as a single skill", func() {
		// given
		single := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(single, map[string]string{"SKILL.md": testutil.SkillMD("solo", "", "")})).To(Succeed())

		// when
		found, err := skill.Discover(single)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).To(HaveLen(1))
		Expect(found.Skills[0].Path).To(Equal("."))
	})

	It("reports skills whose frontmatter cannot be parsed", func() {
		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Invalid).To(HaveExactElements(SatisfyAll(
			HaveField("Path", "skills/broken"),
			HaveField("Dir", filepath.Join(root, "skills", "broken")),
		)))
		Expect(found.Invalid[0].String()).To(Equal("skills/broken/SKILL.md: invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
	})

	It("finds skills nested in a skill whose SKILL.md cannot be parsed", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{"skills/broken/examples/SKILL.md": testutil.SkillMD("example", "", "")})).To(Succeed())

		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).To(ContainElement(HaveField("Path", "skills/broken/examples")))
		Expect(found.Invalid).To(ContainElement(HaveField("Path", "skills/broken")))
	})

	It("finds skills read leniently", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{"skills/colon/SKILL.md": "---\nname: colon\ndescription: Use when wiring: install it.\n---\n"})).To(Succeed())

		// when
		found, err := skill.Discover(root)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).To(ContainElement(SatisfyAll(HaveField("Path", "skills/colon"), HaveField("Lenient", Not(BeEmpty())))))
		Expect(found.Invalid).To(HaveLen(1))
	})

	It("names the SKILL.md of an invalid root skill", func() {
		// given
		single := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(single, map[string]string{"SKILL.md": "---\nname: [unclosed\n---\n"})).To(Succeed())

		// when
		found, err := skill.Discover(single)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Invalid).To(HaveLen(1))
		Expect(found.Invalid[0].File()).To(Equal("SKILL.md"))
	})
})

var _ = Describe("Hash", func() {
	var firstDir, secondDir string

	BeforeEach(func() {
		firstDir, secondDir = GinkgoT().TempDir(), GinkgoT().TempDir()
		files := map[string]string{"SKILL.md": "x", "scripts/run.sh": "echo hi"}
		Expect(testutil.WriteFiles(firstDir, files)).To(Succeed())
		Expect(testutil.WriteFiles(secondDir, files)).To(Succeed())
	})

	It("is deterministic for identical content", func() {
		// given
		firstHash, err := skill.Hash(firstDir)
		Expect(err).NotTo(HaveOccurred())

		// when
		secondHash, err := skill.Hash(secondDir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(firstHash).To(Equal(secondHash))
	})

	It("starts with the hash prefix", func() {
		// when
		hash, err := skill.Hash(firstDir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(hash).To(HavePrefix(skill.HashPrefix))
	})

	It("changes when content changes", func() {
		// given
		before, _ := skill.Hash(firstDir)
		Expect(os.WriteFile(filepath.Join(firstDir, "scripts", "run.sh"), []byte("echo bye"), 0o644)).To(Succeed())

		// when
		after, _ := skill.Hash(firstDir)

		// then
		Expect(after).NotTo(Equal(before))
	})

	It("changes when a file is renamed", func() {
		// given
		before, _ := skill.Hash(firstDir)
		Expect(os.Rename(filepath.Join(firstDir, "scripts", "run.sh"), filepath.Join(firstDir, "scripts", "go.sh"))).To(Succeed())

		// when
		after, _ := skill.Hash(firstDir)

		// then
		Expect(after).NotTo(Equal(before))
	})

	It("follows a symlinked skill directory", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		link := filepath.Join(GinkgoT().TempDir(), "link")
		Expect(os.Symlink(firstDir, link)).To(Succeed())
		want, _ := skill.Hash(firstDir)

		// when
		linked, err := skill.Hash(link)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(linked).To(Equal(want))
	})

	It("fails for missing directories", func() {
		// when
		_, err := skill.Hash(filepath.Join(firstDir, "missing"))

		// then
		Expect(err).To(HaveOccurred())
	})

	It("ignores .git directories", func() {
		// given
		before, _ := skill.Hash(firstDir)
		Expect(testutil.WriteFiles(firstDir, map[string]string{".git/HEAD": "ref"})).To(Succeed())

		// when
		after, _ := skill.Hash(firstDir)

		// then
		Expect(after).To(Equal(before))
	})
})
