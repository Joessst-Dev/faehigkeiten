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
		filePaths := make([]string, len(files))
		for i, file := range files {
			filePaths[i] = file.Path
		}
		return filePaths
	}

	unprintableDisplays := func(files []skill.File) []string {
		var shown []string
		for _, file := range files {
			if file.Unprintable() {
				shown = append(shown, file.Display())
			}
		}
		return shown
	}

	It("lists the files an install copies, SKILL.md first", func() {
		// when
		files, err := skill.Files(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(paths(files)).To(Equal([]string{"SKILL.md", "README.md", "a.txt", "node_modules/dep/index.js", "scripts/run.sh"}))
		Expect(files[2].Size).To(Equal(int64(5)))
	})

	It("keeps files with unprintable names and shows them escaped", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("Windows does not allow control characters in file names")
		}
		Expect(testutil.WriteFiles(dir, map[string]string{
			"scripts/\x01run.sh":  "hidden",
			"scripts/a\u202eb.sh": "bidi",
		})).To(Succeed())

		// when
		files, err := skill.Files(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(unprintableDisplays(files)).To(ConsistOf(`"scripts/\x01run.sh"`, "\"scripts/a\\u202eb.sh\""))
	})

	It("shows printable names as they are", func() {
		// given
		file := skill.File{Path: "scripts/run.sh"}

		// when
		shown := file.Display()

		// then
		Expect(shown).To(Equal("scripts/run.sh"))
	})

	It("leaves out symlinks", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		Expect(os.Symlink(filepath.Join(dir, "a.txt"), filepath.Join(dir, "link.txt"))).To(Succeed())

		// when
		files, err := skill.Files(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(paths(files)).NotTo(ContainElement("link.txt"))
	})
})

var _ = Describe("ReadText", func() {
	var dir string

	BeforeEach(func() { dir = GinkgoT().TempDir() })

	write := func(name string, data []byte) string {
		filePath := filepath.Join(dir, name)
		Expect(os.WriteFile(filePath, data, 0o644)).To(Succeed())
		return filePath
	}

	It("cleans control characters and expands tabs", func() {
		// given
		file := write("x.md", []byte("\xef\xbb\xbfa\x1b[2Jb\r\n\tc\u202ed\n"))

		// when
		text, err := skill.ReadText(file)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(text.Text).To(Equal("a [2Jb\n    cd\n"))
		Expect(text.Binary).To(BeFalse())
		Expect(text.Truncated).To(BeFalse())
	})

	It("detects binary files", func() {
		// given
		file := write("x.png", []byte("\x89PNG\r\n\x1a\n\x00\x00"))

		// when
		text, err := skill.ReadText(file)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(text.Binary).To(BeTrue())
		Expect(text.Text).To(BeEmpty())
		Expect(text.Size).To(Equal(int64(10)))
	})

	It("truncates large files", func() {
		// given
		big := strings.Repeat("é", skill.MaxPreviewSize) // two bytes each
		file := write("big.txt", []byte(big))

		// when
		text, err := skill.ReadText(file)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(text.Binary).To(BeFalse())
		Expect(text.Truncated).To(BeTrue())
		Expect(len(text.Text)).To(BeNumerically("<=", skill.MaxPreviewSize+1))
		Expect(text.Size).To(Equal(int64(2 * skill.MaxPreviewSize)))
	})

	It("refuses symlinks", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		target := write("t.txt", []byte("secret"))
		link := filepath.Join(dir, "l.txt")
		Expect(os.Symlink(target, link)).To(Succeed())

		// when
		_, err := skill.ReadText(link)

		// then
		Expect(err).To(MatchError(ContainSubstring("not a regular file")))
	})
})
