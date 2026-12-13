package config_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("EditableBundleFile", func() {
	var dir string

	BeforeEach(func() {
		dir = filepath.Join(GinkgoT().TempDir(), "team-bundle")
		Expect(os.Mkdir(dir, 0o755)).To(Succeed())
	})

	write := func(name, content string) {
		GinkgoHelper()
		Expect(os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644)).To(Succeed())
	}
	read := func(name string) string {
		GinkgoHelper()
		data, err := os.ReadFile(filepath.Join(dir, name))
		Expect(err).NotTo(HaveOccurred())
		return string(data)
	}
	open := func() *config.EditableBundleFile {
		GinkgoHelper()
		f, err := config.OpenBundleFile(dir)
		Expect(err).NotTo(HaveOccurred())
		return f
	}

	remote := config.BundleSkill{Name: "golang-cli", URL: "samber/cc-skills-golang", Path: "skills/golang-cli"}
	local := config.BundleSkill{Name: "ours", Path: "skills/ours"}

	It("creates a new bundle file", func() {
		f, err := config.NewBundleFile(dir, config.Bundle{Name: "team", Description: "Our skills"})
		Expect(err).NotTo(HaveOccurred())
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("# Bundle file of a faehigkeiten bundle repository, see\n" +
			"# https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories\n\n" +
			"name: team\ndescription: Our skills\nskills: []\n"))

		_, err = config.NewBundleFile(dir, config.Bundle{Name: "other"})
		Expect(err).To(MatchError(ContainSubstring("already has a bundle file (.bundle.yaml)")))
	})

	It("adds, changes and removes skills, keeping comments and order", func() {
		write(".bundle.yml", "# our bundle\ndescription: Go # inline\nskills:\n  # first\n  - path: skills/ours\n    name: ours\n")
		f := open()
		Expect(f.PutSkill("", local)).To(Equal(config.BundleUnchanged))
		Expect(f.PutSkill("team-bundle", remote)).To(Equal(config.BundleAdded))
		pinned := remote
		pinned.Version = "1.2.0"
		Expect(f.PutSkill("", pinned)).To(Equal(config.BundleUpdated))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yml")).To(Equal("# our bundle\ndescription: Go # inline\nskills:\n" +
			"  # first\n  - path: skills/ours\n    name: ours\n" +
			"  - name: golang-cli\n    url: samber/cc-skills-golang\n    path: skills/golang-cli\n    version: 1.2.0\n"))

		f = open()
		Expect(f.RemoveSkill("", "", "skills/ours/")).To(BeTrue())
		Expect(f.RemoveSkill("", "", "skills/ours")).To(BeFalse())
		Expect(f.Save()).To(Succeed())
		b, err := open().Bundle("")
		Expect(err).NotTo(HaveOccurred())
		Expect(b.Name).To(Equal("team-bundle"))
		Expect(b.Skills).To(Equal([]config.BundleSkill{pinned}))
	})

	It("keeps the source key a skill uses", func() {
		write(".bundle.yaml", "skills:\n  - name: golang-cli\n    source: samber/cc-skills-golang\n    path: skills/golang-cli\n")
		f := open()
		pinned := remote
		pinned.Version = "2.0.0"
		Expect(f.PutSkill("", pinned)).To(Equal(config.BundleUpdated))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("skills:\n  - name: golang-cli\n    source: samber/cc-skills-golang\n    path: skills/golang-cli\n    version: 2.0.0\n"))
	})

	It("turns a single bundle into a list when a bundle is created", func() {
		write(".bundle.yaml", "# header\n\ndescription: Go\nskills:\n  - name: ours\n    path: skills/ours\n")
		f := open()
		Expect(f.Multi()).To(BeFalse())
		converted, err := f.CreateBundle(config.Bundle{Name: "web", Description: "Frontend"})
		Expect(err).NotTo(HaveOccurred())
		Expect(converted).To(BeTrue())
		Expect(f.PutSkill("web", local)).To(Equal(config.BundleAdded))
		_, err = f.PutSkill("", local)
		Expect(err).To(MatchError(config.ErrBundleAmbiguous))
		_, err = f.CreateBundle(config.Bundle{Name: "WEB"})
		Expect(err).To(MatchError(config.ErrBundleExists))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("# header\n\nbundles:\n" +
			"  - name: team-bundle\n    description: Go\n    skills:\n      - name: ours\n        path: skills/ours\n" +
			"  - name: web\n    description: Frontend\n    skills:\n      - name: ours\n        path: skills/ours\n"))

		f = open()
		converted, err = f.CreateBundle(config.Bundle{Name: "docs"})
		Expect(err).NotTo(HaveOccurred())
		Expect(converted).To(BeFalse())
	})

	It("keeps a comment at the top when a single bundle becomes a list", func() {
		write(".bundle.yaml", "# header\nname: go\nskills: []\n")
		f := open()
		_, err := f.CreateBundle(config.Bundle{Name: "web"})
		Expect(err).NotTo(HaveOccurred())
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("# header\nbundles:\n  - name: go\n    skills: []\n  - name: web\n    skills: []\n"))
	})

	It("edits files with an empty bundles or skills key", func() {
		write(".bundle.yaml", "bundles:\n")
		f := open()
		Expect(f.Multi()).To(BeFalse())
		Expect(f.PutSkill("", local)).To(Equal(config.BundleAdded))
		Expect(f.RenameBundle("", "go")).To(Succeed())
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("name: go\nskills:\n  - name: ours\n    path: skills/ours\n"))

		write(".bundle.yaml", "bundles: ~\nskills: []\n")
		f = open()
		_, err := f.CreateBundle(config.Bundle{Name: "web"})
		Expect(err).NotTo(HaveOccurred())
		Expect(f.Save()).To(Succeed())
		Expect(open().Parse()).To(HaveField("Bundles", HaveLen(2)))

		write(".bundle.yaml", "name: x\nskills:\n")
		f = open()
		Expect(f.PutSkill("", local)).To(Equal(config.BundleAdded))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("name: x\nskills:\n  - name: ours\n    path: skills/ours\n"))

		write(".bundle.yaml", "name: x\nskills:\n")
		f = open()
		Expect(f.SetSkills("x", []config.BundleSkill{local})).To(Succeed())
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("name: x\nskills:\n  - name: ours\n    path: skills/ours\n"))
	})

	It("finds a skill again under another spelling of its source", func() {
		write(".bundle.yaml", "skills:\n  - {name: golang-cli, url: https://github.com/samber/cc-skills-golang.git, path: skills/golang-cli}\n")
		f := open()
		Expect(f.PutSkill("", remote)).To(Equal(config.BundleAdded), "without SameSource, sources are compared as written")
		f = open()
		f.SameSource = func(a, b string) bool {
			key := func(s string) string {
				s = strings.TrimSuffix(strings.TrimPrefix(s, "https://github.com/"), ".git")
				return s
			}
			return key(a) == key(b)
		}
		pinned := remote
		pinned.Version = "1.0.0"
		Expect(f.PutSkill("", pinned)).To(Equal(config.BundleUpdated))
		b, err := f.Bundle("")
		Expect(err).NotTo(HaveOccurred())
		Expect(b.Skills).To(Equal([]config.BundleSkill{pinned}))
		Expect(f.RemoveSkill("", "https://github.com/samber/cc-skills-golang", "skills/golang-cli")).To(BeTrue())
	})

	It("renames, describes and deletes bundles", func() {
		write(".bundle.yaml", "skills: []\n")
		f := open()
		Expect(f.RenameBundle("", "go")).To(Succeed())
		Expect(f.SetDescription("go", "Go services")).To(Succeed())
		Expect(f.DeleteBundle("go")).To(MatchError(ContainSubstring("only bundle")))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("name: go\ndescription: Go services\nskills: []\n"))

		f = open()
		_, err := f.CreateBundle(config.Bundle{Name: "web"})
		Expect(err).NotTo(HaveOccurred())
		Expect(f.RenameBundle("web", "GO")).To(MatchError(config.ErrBundleExists))
		Expect(f.RenameBundle("missing", "x")).To(MatchError(config.ErrBundleNotFound))
		Expect(f.SetDescription("go", "")).To(Succeed())
		Expect(f.DeleteBundle("Web")).To(Succeed())
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.yaml")).To(Equal("bundles:\n  - name: go\n    skills: []\n"))
	})

	It("replaces the skills of a bundle", func() {
		write(".bundle.yaml", "name: go\nskills:\n  - name: ours\n    path: skills/ours\n")
		f := open()
		Expect(f.SetSkills("go", []config.BundleSkill{remote})).To(Succeed())
		b, err := f.Bundle("go")
		Expect(err).NotTo(HaveOccurred())
		Expect(b.Skills).To(Equal([]config.BundleSkill{remote}))
	})

	It("writes JSON files as JSON in their order", func() {
		write(".bundle.json", `{"skills": [{"path": "skills/ours", "name": "ours"}], "name": "go"}`)
		f := open()
		pinned := remote
		pinned.Version = "1.0"
		Expect(f.PutSkill("", pinned)).To(Equal(config.BundleAdded))
		Expect(f.Save()).To(Succeed())
		Expect(read(".bundle.json")).To(Equal(`{
  "skills": [
    {
      "path": "skills/ours",
      "name": "ours"
    },
    {
      "name": "golang-cli",
      "url": "samber/cc-skills-golang",
      "path": "skills/golang-cli",
      "version": "1.0"
    }
  ],
  "name": "go"
}
`))
		b, err := open().Bundle("go")
		Expect(err).NotTo(HaveOccurred())
		Expect(b.Skills).To(HaveLen(2))
	})

	It("does not save a file consumers would reject", func() {
		write(".bundle.yaml", "name: go\nskills: []\n")
		f := open()
		Expect(f.PutSkill("", config.BundleSkill{Name: "x", Ref: "main", Path: "skills/x"})).To(Equal(config.BundleAdded))
		Expect(f.Save()).To(MatchError(ContainSubstring("has a ref but no url")))
		Expect(read(".bundle.yaml")).To(Equal("name: go\nskills: []\n"))
	})

	It("reports missing, invalid and duplicate bundle files", func() {
		_, err := config.OpenBundleFile(dir)
		Expect(err).To(MatchError(config.ErrNoBundleFile))
		write(".bundle.yaml", "name: go\nsource: owner/repo\n")
		_, err = config.OpenBundleFile(dir)
		Expect(err).To(HaveOccurred())
		write(".bundle.json", "{}")
		_, err = config.OpenBundleFile(dir)
		Expect(err).To(MatchError(ContainSubstring("several bundle files")))
		Expect(config.BundleFilesIn(dir)).To(Equal([]string{".bundle.yaml", ".bundle.json"}))
	})

	It("validates skill names", func() {
		Expect(config.ValidateSkillName("our-conventions2")).To(Succeed())
		Expect(config.ValidateSkillName("Our")).NotTo(Succeed())
		Expect(config.ValidateSkillName("a--b")).NotTo(Succeed())
		Expect(config.ValidateSkillName("-a")).NotTo(Succeed())
	})
})
