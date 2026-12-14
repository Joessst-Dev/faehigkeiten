package config_test

import (
	"os"
	"path/filepath"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/types"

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
		return readFileContent(filepath.Join(dir, name))
	}
	open := func() *config.EditableBundleFile {
		GinkgoHelper()
		file, err := config.OpenBundleFile(dir)
		Expect(err).NotTo(HaveOccurred())
		return file
	}

	remote := config.BundleSkill{Name: "golang-cli", URL: "samber/cc-skills-golang", Path: "skills/golang-cli"}
	local := config.BundleSkill{Name: "ours", Path: "skills/ours"}

	Describe("a new bundle file", func() {
		It("is written with a header", func() {
			// given
			file, err := config.NewBundleFile(dir, config.Bundle{Name: "team", Description: "Our skills"})
			Expect(err).NotTo(HaveOccurred())

			// when
			saveErr := file.Save()

			// then
			Expect(saveErr).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("# Bundle file of a faehigkeiten bundle repository, see\n" +
				"# https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories\n\n" +
				"name: team\ndescription: Our skills\nskills: []\n"))
		})

		It("is not created where there is a bundle file", func() {
			// given
			file, err := config.NewBundleFile(dir, config.Bundle{Name: "team", Description: "Our skills"})
			Expect(err).NotTo(HaveOccurred())
			Expect(file.Save()).To(Succeed())

			// when
			_, err = config.NewBundleFile(dir, config.Bundle{Name: "other"})

			// then
			Expect(err).To(MatchError(ContainSubstring("already has a bundle file (.bundle.yaml)")))
		})
	})

	Describe("adding, changing and removing skills", func() {
		pinned := remote
		pinned.Version = "1.2.0"

		BeforeEach(func() {
			write(".bundle.yml", "# our bundle\ndescription: Go # inline\nskills:\n  # first\n  - path: skills/ours\n    name: ours\n")
		})

		It("keeps comments and order", func() {
			// given
			file := open()
			Expect(file.PutSkill("", local)).To(Equal(config.BundleUnchanged))
			Expect(file.PutSkill("team-bundle", remote)).To(Equal(config.BundleAdded))
			Expect(file.PutSkill("", pinned)).To(Equal(config.BundleUpdated))

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yml")).To(Equal("# our bundle\ndescription: Go # inline\nskills:\n" +
				"  # first\n  - path: skills/ours\n    name: ours\n" +
				"  - name: golang-cli\n    url: samber/cc-skills-golang\n    path: skills/golang-cli\n    version: 1.2.0\n"))
		})

		Describe("removing", func() {
			BeforeEach(func() {
				file := open()
				Expect(file.PutSkill("", pinned)).To(Equal(config.BundleAdded))
				Expect(file.Save()).To(Succeed())
			})

			It("removes a skill by its path, ignoring slashes", func() {
				// given
				file := open()

				// when
				removed, err := file.RemoveSkill("", "", "skills/ours/")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(removed).To(BeTrue())
			})

			It("reports a skill that is not there as not removed", func() {
				// given
				file := open()
				Expect(file.RemoveSkill("", "", "skills/ours/")).To(BeTrue())

				// when
				removed, err := file.RemoveSkill("", "", "skills/ours")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(removed).To(BeFalse())
			})

			It("keeps the other skills", func() {
				// given
				file := open()
				Expect(file.RemoveSkill("", "", "skills/ours/")).To(BeTrue())
				Expect(file.Save()).To(Succeed())

				// when
				bundle, err := open().Bundle("")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(bundle.Name).To(Equal("team-bundle"))
				Expect(bundle.Skills).To(Equal([]config.BundleSkill{pinned}))
			})
		})
	})

	It("keeps the source key a skill uses", func() {
		// given
		write(".bundle.yaml", "skills:\n  - name: golang-cli\n    source: samber/cc-skills-golang\n    path: skills/golang-cli\n")
		file := open()
		pinned := remote
		pinned.Version = "2.0.0"
		Expect(file.PutSkill("", pinned)).To(Equal(config.BundleUpdated))

		// when
		err := file.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(read(".bundle.yaml")).To(Equal("skills:\n  - name: golang-cli\n    source: samber/cc-skills-golang\n    path: skills/golang-cli\n    version: 2.0.0\n"))
	})

	Describe("creating a bundle in a file with a single one", func() {
		web := config.Bundle{Name: "web", Description: "Frontend"}

		BeforeEach(func() {
			write(".bundle.yaml", "# header\n\ndescription: Go\nskills:\n  - name: ours\n    path: skills/ours\n")
		})

		It("starts from a file that is not a list of bundles", func() {
			// given
			file := open()

			// when
			multi := file.Multi()

			// then
			Expect(multi).To(BeFalse())
		})

		It("turns the file into a list and reports it", func() {
			// given
			file := open()

			// when
			converted, err := file.CreateBundle(web)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(converted).To(BeTrue())
		})

		It("adds skills to the new bundle", func() {
			// given
			file := open()
			Expect(file.CreateBundle(web)).To(BeTrue())

			// when
			change, err := file.PutSkill("web", local)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleAdded))
		})

		It("needs a bundle name for skills once the file has several bundles", func() {
			// given
			file := open()
			Expect(file.CreateBundle(web)).To(BeTrue())
			before, err := file.Parse()
			Expect(err).NotTo(HaveOccurred())

			// when
			_, err = file.PutSkill("", local)

			// then
			Expect(err).To(MatchError(config.ErrBundleAmbiguous))
			Expect(file.Parse()).To(Equal(before))
		})

		It("does not create a bundle twice", func() {
			// given
			file := open()
			Expect(file.CreateBundle(web)).To(BeTrue())
			before, err := file.Parse()
			Expect(err).NotTo(HaveOccurred())

			// when
			_, err = file.CreateBundle(config.Bundle{Name: "WEB"})

			// then
			Expect(err).To(MatchError(config.ErrBundleExists))
			Expect(file.Parse()).To(Equal(before))
		})

		It("saves the list of bundles", func() {
			// given
			file := open()
			Expect(file.CreateBundle(web)).To(BeTrue())
			Expect(file.PutSkill("web", local)).To(Equal(config.BundleAdded))

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("# header\n\nbundles:\n" +
				"  - name: team-bundle\n    description: Go\n    skills:\n      - name: ours\n        path: skills/ours\n" +
				"  - name: web\n    description: Frontend\n    skills:\n      - name: ours\n        path: skills/ours\n"))
		})

		It("does not convert a file that is a list already", func() {
			// given
			file := open()
			Expect(file.CreateBundle(web)).To(BeTrue())
			Expect(file.Save()).To(Succeed())
			file = open()

			// when
			converted, err := file.CreateBundle(config.Bundle{Name: "docs"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(converted).To(BeFalse())
		})
	})

	It("keeps a comment at the top when a single bundle becomes a list", func() {
		// given
		write(".bundle.yaml", "# header\nname: go\nskills: []\n")
		file := open()
		Expect(file.CreateBundle(config.Bundle{Name: "web"})).To(BeTrue())

		// when
		err := file.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(read(".bundle.yaml")).To(Equal("# header\nbundles:\n  - name: go\n    skills: []\n  - name: web\n    skills: []\n"))
	})

	Describe("files with an empty bundles or skills key", func() {
		It("reads an empty bundles key as a single bundle", func() {
			// given
			write(".bundle.yaml", "bundles:\n")
			file := open()

			// when
			multi := file.Multi()

			// then
			Expect(multi).To(BeFalse())
		})

		It("adds skills to and renames the bundle of an empty bundles key", func() {
			// given
			write(".bundle.yaml", "bundles:\n")
			file := open()
			Expect(file.PutSkill("", local)).To(Equal(config.BundleAdded))
			Expect(file.RenameBundle("", "go")).To(Succeed())

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("name: go\nskills:\n  - name: ours\n    path: skills/ours\n"))
		})

		It("creates a bundle in a file with a null bundles key", func() {
			// given
			write(".bundle.yaml", "bundles: ~\nskills: []\n")
			file := open()
			_, err := file.CreateBundle(config.Bundle{Name: "web"})
			Expect(err).NotTo(HaveOccurred())
			Expect(file.Save()).To(Succeed())

			// when
			parsed, err := open().Parse()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.Bundles).To(HaveLen(2))
		})

		It("adds a skill to an empty skills key", func() {
			// given
			write(".bundle.yaml", "name: x\nskills:\n")
			file := open()
			Expect(file.PutSkill("", local)).To(Equal(config.BundleAdded))

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("name: x\nskills:\n  - name: ours\n    path: skills/ours\n"))
		})

		It("sets the skills of an empty skills key", func() {
			// given
			write(".bundle.yaml", "name: x\nskills:\n")
			file := open()
			Expect(file.SetSkills("x", []config.BundleSkill{local})).To(Succeed())

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("name: x\nskills:\n  - name: ours\n    path: skills/ours\n"))
		})
	})

	Describe("another spelling of a skill's source", func() {
		sameGitHubSource := func(first, second string) bool {
			key := func(source string) string {
				return strings.TrimSuffix(strings.TrimPrefix(source, "https://github.com/"), ".git")
			}
			return key(first) == key(second)
		}
		pinned := remote
		pinned.Version = "1.0.0"

		BeforeEach(func() {
			write(".bundle.yaml", "skills:\n  - {name: golang-cli, url: https://github.com/samber/cc-skills-golang.git, path: skills/golang-cli}\n")
		})

		It("is another source without SameSource", func() {
			// given
			file := open()

			// when
			change, err := file.PutSkill("", remote)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleAdded), "without SameSource, sources are compared as written")
		})

		It("finds the skill again to change it with SameSource", func() {
			// given
			file := open()
			file.SameSource = sameGitHubSource

			// when
			change, err := file.PutSkill("", pinned)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleUpdated))
			Expect(file.Bundle("")).To(HaveField("Skills", Equal([]config.BundleSkill{pinned})))
		})

		It("finds the skill again to remove it with SameSource", func() {
			// given
			file := open()
			file.SameSource = sameGitHubSource
			Expect(file.PutSkill("", pinned)).To(Equal(config.BundleUpdated))

			// when
			removed, err := file.RemoveSkill("", "https://github.com/samber/cc-skills-golang", "skills/golang-cli")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(removed).To(BeTrue())
		})
	})

	Describe("a file with a single bundle", func() {
		BeforeEach(func() {
			write(".bundle.yaml", "skills: []\n")
		})

		It("renames and describes the bundle", func() {
			// given
			file := open()
			Expect(file.RenameBundle("", "go")).To(Succeed())
			Expect(file.SetDescription("go", "Go services")).To(Succeed())

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("name: go\ndescription: Go services\nskills: []\n"))
		})

		It("does not delete its only bundle", func() {
			// given
			file := open()
			Expect(file.RenameBundle("", "go")).To(Succeed())
			before, err := file.Parse()
			Expect(err).NotTo(HaveOccurred())

			// when
			err = file.DeleteBundle("go")

			// then
			Expect(err).To(MatchError(ContainSubstring("only bundle")))
			Expect(file.Parse()).To(Equal(before))
		})
	})

	Describe("a file with several bundles", func() {
		var file *config.EditableBundleFile

		BeforeEach(func() {
			write(".bundle.yaml", "name: go\ndescription: Go services\nskills: []\n")
			file = open()
			_, err := file.CreateBundle(config.Bundle{Name: "web"})
			Expect(err).NotTo(HaveOccurred())
		})

		It("does not rename a bundle to the name of another", func() {
			// given
			before, err := file.Parse()
			Expect(err).NotTo(HaveOccurred())

			// when
			err = file.RenameBundle("web", "GO")

			// then
			Expect(err).To(MatchError(config.ErrBundleExists))
			Expect(file.Parse()).To(Equal(before))
		})

		It("does not rename a missing bundle", func() {
			// given
			before, err := file.Parse()
			Expect(err).NotTo(HaveOccurred())

			// when
			err = file.RenameBundle("missing", "x")

			// then
			Expect(err).To(MatchError(config.ErrBundleNotFound))
			Expect(file.Parse()).To(Equal(before))
		})

		It("removes a description and deletes a bundle", func() {
			// given
			Expect(file.SetDescription("go", "")).To(Succeed())
			Expect(file.DeleteBundle("Web")).To(Succeed())

			// when
			err := file.Save()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(read(".bundle.yaml")).To(Equal("bundles:\n  - name: go\n    skills: []\n"))
		})
	})

	It("replaces the skills of a bundle", func() {
		// given
		write(".bundle.yaml", "name: go\nskills:\n  - name: ours\n    path: skills/ours\n")
		file := open()

		// when
		err := file.SetSkills("go", []config.BundleSkill{remote})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(file.Bundle("go")).To(HaveField("Skills", Equal([]config.BundleSkill{remote})))
	})

	It("writes JSON files as JSON in their order", func() {
		// given
		write(".bundle.json", `{"skills": [{"path": "skills/ours", "name": "ours"}], "name": "go"}`)
		file := open()
		pinned := remote
		pinned.Version = "1.0"
		Expect(file.PutSkill("", pinned)).To(Equal(config.BundleAdded))

		// when
		err := file.Save()

		// then
		Expect(err).NotTo(HaveOccurred())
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
		Expect(open().Bundle("go")).To(HaveField("Skills", HaveLen(2)))
	})

	It("does not save a file consumers would reject", func() {
		// given
		write(".bundle.yaml", "name: go\nskills: []\n")
		file := open()
		Expect(file.PutSkill("", config.BundleSkill{Name: "x", Ref: "main", Path: "skills/x"})).To(Equal(config.BundleAdded))

		// when
		err := file.Save()

		// then
		Expect(err).To(MatchError(ContainSubstring("has a ref but no url")))
		Expect(read(".bundle.yaml")).To(Equal("name: go\nskills: []\n"))
	})

	Describe("opening", func() {
		It("reports a missing bundle file", func() {
			// when
			_, err := config.OpenBundleFile(dir)

			// then
			Expect(err).To(MatchError(config.ErrNoBundleFile))
		})

		It("reports an invalid bundle file", func() {
			// given
			write(".bundle.yaml", "name: go\nsource: owner/repo\n")

			// when
			_, err := config.OpenBundleFile(dir)

			// then
			Expect(err).To(HaveOccurred())
		})

		It("reports several bundle files", func() {
			// given
			write(".bundle.yaml", "name: go\nsource: owner/repo\n")
			write(".bundle.json", "{}")

			// when
			_, err := config.OpenBundleFile(dir)

			// then
			Expect(err).To(MatchError(ContainSubstring("several bundle files")))
		})
	})

	It("lists the bundle files of a directory", func() {
		// given
		write(".bundle.yaml", "name: go\nsource: owner/repo\n")
		write(".bundle.json", "{}")

		// when
		found := config.BundleFilesIn(dir)

		// then
		Expect(found).To(Equal([]string{".bundle.yaml", ".bundle.json"}))
	})

	DescribeTable("validates skill names",
		func(name string, matcher types.GomegaMatcher) {
			// when
			err := config.ValidateSkillName(name)

			// then
			Expect(err).To(matcher)
		},
		Entry("lowercase letters, digits and single hyphens", "our-conventions2", Succeed()),
		Entry("uppercase letters", "Our", HaveOccurred()),
		Entry("double hyphens", "a--b", HaveOccurred()),
		Entry("a leading hyphen", "-a", HaveOccurred()),
	)
})
