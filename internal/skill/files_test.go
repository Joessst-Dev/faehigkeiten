package skill_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Files", func() {
	var dir string

	BeforeEach(func() {
		dir = GinkgoT().TempDir()
		Expect(testutil.WriteFiles(dir, map[string]string{
			"SKILL.md":                  testutil.SkillMD("pdf", "PDFs", "1.0"),
			"README.md":                 "readme",
			"scripts/run.sh":            "echo hi",
			"node_modules/dep/index.js": "x",
			".git/config":               "[core]",
			"a.txt":                     "12345",
		})).To(Succeed())
	})

	paths := func(files []skill.File) []string {
		out := make([]string, len(files))
		for i, f := range files {
			out[i] = f.Path
		}
		return out
	}

	It("lists the files an install copies, SKILL.md first", func() {
		files, err := skill.Files(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(paths(files)).To(Equal([]string{"SKILL.md", "README.md", "a.txt", "node_modules/dep/index.js", "scripts/run.sh"}))
		Expect(files[2].Size).To(Equal(int64(5)))
	})

	It("keeps files with unprintable names and shows them escaped", func() {
		if runtime.GOOS == "windows" {
			Skip("Windows does not allow control characters in file names")
		}
		Expect(testutil.WriteFiles(dir, map[string]string{
			"scripts/\x01run.sh":  "hidden",
			"scripts/a\u202eb.sh": "bidi",
		})).To(Succeed())
		files, err := skill.Files(dir)
		Expect(err).NotTo(HaveOccurred())
		var shown []string
		for _, f := range files {
			if f.Unprintable() {
				shown = append(shown, f.Display())
			}
		}
		Expect(shown).To(ConsistOf(`"scripts/\x01run.sh"`, "\"scripts/a\\u202eb.sh\""))
		Expect(skill.File{Path: "scripts/run.sh"}.Display()).To(Equal("scripts/run.sh"))
	})

	It("leaves out symlinks", func() {
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		Expect(os.Symlink(filepath.Join(dir, "a.txt"), filepath.Join(dir, "link.txt"))).To(Succeed())
		files, err := skill.Files(dir)
		Expect(err).NotTo(HaveOccurred())
		Expect(paths(files)).NotTo(ContainElement("link.txt"))
	})
})

var _ = Describe("ReadText", func() {
	var dir string

	BeforeEach(func() { dir = GinkgoT().TempDir() })

	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		Expect(os.WriteFile(p, data, 0o644)).To(Succeed())
		return p
	}

	It("cleans control characters and expands tabs", func() {
		t, err := skill.ReadText(write("x.md", []byte("\xef\xbb\xbfa\x1b[2Jb\r\n\tc\u202ed\n")))
		Expect(err).NotTo(HaveOccurred())
		Expect(t.Text).To(Equal("a [2Jb\n    cd\n"))
		Expect(t.Binary).To(BeFalse())
		Expect(t.Truncated).To(BeFalse())
	})

	It("detects binary files", func() {
		t, err := skill.ReadText(write("x.png", []byte("\x89PNG\r\n\x1a\n\x00\x00")))
		Expect(err).NotTo(HaveOccurred())
		Expect(t.Binary).To(BeTrue())
		Expect(t.Text).To(BeEmpty())
		Expect(t.Size).To(Equal(int64(10)))
	})

	It("truncates large files", func() {
		big := strings.Repeat("é", skill.MaxPreviewSize) // two bytes each
		t, err := skill.ReadText(write("big.txt", []byte(big)))
		Expect(err).NotTo(HaveOccurred())
		Expect(t.Binary).To(BeFalse())
		Expect(t.Truncated).To(BeTrue())
		Expect(len(t.Text)).To(BeNumerically("<=", skill.MaxPreviewSize+1))
		Expect(t.Size).To(Equal(int64(2 * skill.MaxPreviewSize)))
	})

	It("refuses symlinks", func() {
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		target := write("t.txt", []byte("secret"))
		link := filepath.Join(dir, "l.txt")
		Expect(os.Symlink(target, link)).To(Succeed())
		_, err := skill.ReadText(link)
		Expect(err).To(MatchError(ContainSubstring("not a regular file")))
	})
})
