package config_test

import (
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("Bundle inheritance", func() {
	var appConfig *config.Config

	BeforeEach(func() {
		GinkgoT().Setenv(config.EnvConfigDir, GinkgoT().TempDir())
		appConfig = &config.Config{}
	})

	// parentForms are parents as they are written, as they are read, and as
	// they are written again.
	parentForms := []TableEntry{
		Entry("a saved bundle", "base", config.BundleRef{Bundle: "base"}, "base\n"),
		Entry("a repository", "owner/repo", config.BundleRef{Source: "owner/repo"}, "owner/repo\n"),
		Entry("a bundle of a repository", "owner/repo#go", config.BundleRef{Source: "owner/repo", Bundle: "go"}, "owner/repo#go\n"),
		Entry("with a ref", "{source: owner/repo, ref: v2, bundle: go}", config.BundleRef{Source: "owner/repo", Ref: "v2", Bundle: "go"},
			"source: owner/repo\nref: v2\nbundle: go\n"),
	}

	DescribeTable("reads parents in short and full form",
		func(document string, want config.BundleRef, _ string) {
			// given
			var ref config.BundleRef

			// when
			err := yaml.Unmarshal([]byte(document), &ref)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(ref).To(Equal(want))
		},
		parentForms,
	)

	DescribeTable("writes parents in short form where it reads back the same",
		func(_ string, ref config.BundleRef, want string) {
			// when
			data, err := yaml.Marshal(ref)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal(want))
		},
		parentForms,
	)

	DescribeTable("describes parents",
		func(ref config.BundleRef, want string) {
			// when
			description := ref.String()

			// then
			Expect(description).To(Equal(want))
		},
		Entry("a bundle of a repository", config.BundleRef{Source: "https://github.com/o/r", Ref: "v2", Bundle: "go"}, "o/r@v2#go"),
		Entry("a saved bundle", config.BundleRef{Bundle: "base"}, "base"),
	)

	Describe("exclusions", func() {
		It("are read by name or as a mapping with a source", func() {
			// given
			var exclusions []config.BundleExclude

			// when
			err := yaml.Unmarshal([]byte("[pdf, {name: x, source: u, path: /p/}]"), &exclusions)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(exclusions).To(Equal([]config.BundleExclude{{Name: "pdf"}, {Name: "x", URL: "u", Path: "/p/"}}))
		})

		DescribeTable("match skills",
			func(exclusion config.BundleExclude, skill config.BundleSkill, want bool) {
				// when
				matches := exclusion.Matches(skill)

				// then
				Expect(matches).To(Equal(want))
			},
			Entry("by name, ignoring case", config.BundleExclude{Name: "pdf"}, config.BundleSkill{Name: "PDF", URL: "a", Path: "b"}, true),
			Entry("by source ignoring case, and by path without slashes", config.BundleExclude{Name: "x", URL: "u", Path: "/p/"}, config.BundleSkill{Name: "x", URL: "U", Path: "p"}, true),
			Entry("not of another source", config.BundleExclude{Name: "x", URL: "u", Path: "/p/"}, config.BundleSkill{Name: "x", URL: "v", Path: "p"}, false),
		)

		It("are written by name where they have nothing else", func() {
			// given
			exclusions := []config.BundleExclude{{Name: "pdf"}, {Name: "x", URL: "u", Path: "/p/"}}

			// when
			data, err := yaml.Marshal(exclusions)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("- pdf\n- name: x\n  url: u\n  path: /p/\n"))
		})
	})

	Describe("excluding a skill", func() {
		skill := config.BundleSkill{Name: "a", URL: "u", Path: "x"}
		sameName := config.BundleSkill{Name: "a", URL: "v", Path: "y"}

		It("excludes by name alone when no other skill has the name", func() {
			// when
			exclusion := config.ExcludeFor(skill, []config.BundleSkill{skill})

			// then
			Expect(exclusion).To(Equal(config.BundleExclude{Name: "a"}))
		})

		It("excludes by source and path too when names clash", func() {
			// when
			exclusion := config.ExcludeFor(skill, []config.BundleSkill{skill, sameName})

			// then
			Expect(exclusion).To(Equal(config.BundleExclude{Name: "a", URL: "u", Path: "x"}))
		})
	})

	Describe("parents and exclusions", func() {
		bundle := config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "base"}, {Source: "https://github.com/o/r", Bundle: "x"}},
			Exclude: []config.BundleExclude{{Name: "pdf"}}}

		It("are saved with a bundle", func() {
			// when
			err := appConfig.CreateBundle(bundle)

			// then
			Expect(err).NotTo(HaveOccurred())
			saved, _ := appConfig.Bundle("go")
			Expect(saved).To(Equal(bundle))
		})

		It("are exported in short form", func() {
			// when
			data, err := config.MarshalBundle(bundle)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: go\nextends:\n  - base\n  - https://github.com/o/r#x\nexclude:\n  - pdf\nskills: []\n"))
		})

		It("are imported with normalized sources", func() {
			// when
			parsed, err := config.ParseBundle([]byte("name: go\nextends: [base, o/r#x]\nexclude: [pdf]\n"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(Equal(config.Bundle{Name: "go", Extends: bundle.Extends, Exclude: bundle.Exclude}))
		})

		It("are loaded back from the config file", func() {
			// given
			Expect(appConfig.CreateBundle(bundle)).To(Succeed())
			Expect(appConfig.Save()).To(Succeed())

			// when
			loaded, err := config.Load()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.BundleList()).To(Equal([]config.Bundle{bundle}))
		})
	})

	Describe("the sources of exclusions it imports", func() {
		It("are normalized", func() {
			// when
			parsed, err := config.ParseBundle([]byte("name: go\nextends: [o/r#x]\nexclude:\n  - {name: pdf, url: anthropics/skills}\n"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed.Exclude).To(Equal([]config.BundleExclude{{Name: "pdf", URL: "https://github.com/anthropics/skills"}}))
		})

		It("are rejected when they are not valid sources", func() {
			// when
			_, err := config.ParseBundle([]byte("name: go\nextends: [o/r#x]\nexclude:\n  - {name: pdf, url: \"http://example.com/o/r\"}\n"))

			// then
			Expect(err).To(MatchError(ContainSubstring("exclusion pdf from")))
		})
	})

	DescribeTable("rejects invalid parents",
		func(bundle config.Bundle, message string) {
			// when
			err := appConfig.PutBundle(bundle)

			// then
			Expect(err).To(MatchError(ContainSubstring(message)))
		},
		Entry("itself", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "A"}}}, "cannot extend itself"),
		Entry("twice", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b"}, {Bundle: "B"}}}, "extends B twice"),
		Entry("ref without source", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b", Ref: "v1"}}}, "has a ref but no source"),
		Entry("bad name", config.Bundle{Name: "a", Extends: []config.BundleRef{{Source: "o/r", Bundle: "a b"}}}, "invalid bundle name"),
		Entry("linked", config.Bundle{Name: "a", Source: "o/r", Extends: []config.BundleRef{{Bundle: "b"}}}, "what a linked bundle extends comes from its bundle file"),
		Entry("empty exclusion", config.Bundle{Name: "a", Exclude: []config.BundleExclude{{URL: "u"}}}, "neither a name nor a path"),
	)

	Describe("cycles among saved bundles", func() {
		BeforeEach(func() {
			Expect(appConfig.CreateBundle(config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b"}}})).To(Succeed())
			Expect(appConfig.CreateBundle(config.Bundle{Name: "b", Extends: []config.BundleRef{{Bundle: "c"}}})).To(Succeed())
		})

		It("are rejected when a bundle is created", func() {
			// when
			err := appConfig.CreateBundle(config.Bundle{Name: "c", Extends: []config.BundleRef{{Bundle: "a"}}})

			// then
			Expect(err).To(MatchError(config.ErrBundleCycle))
			Expect(err).To(MatchError(ContainSubstring("c → a → b → c")))
			_, created := appConfig.Bundle("c")
			Expect(created).To(BeFalse())
		})

		It("are rejected when the parents of a bundle are set", func() {
			// given
			Expect(appConfig.CreateBundle(config.Bundle{Name: "c"})).To(Succeed())

			// when
			err := appConfig.SetBundleExtends("c", []config.BundleRef{{Bundle: "b"}})

			// then
			Expect(err).To(MatchError(config.ErrBundleCycle))
		})

		It("do not arise through a parent of another repository", func() {
			// given
			Expect(appConfig.CreateBundle(config.Bundle{Name: "c"})).To(Succeed())

			// when
			err := appConfig.SetBundleExtends("c", []config.BundleRef{{Source: "o/r"}})

			// then
			Expect(err).NotTo(HaveOccurred())
		})
	})

	It("does not set the parents of a missing bundle", func() {
		// when
		err := appConfig.SetBundleExtends("x", nil)

		// then
		Expect(err).To(MatchError(config.ErrBundleNotFound))
	})

	Describe("bundles that extend a saved one", func() {
		BeforeEach(func() {
			Expect(appConfig.CreateBundle(config.Bundle{Name: "base"})).To(Succeed())
			Expect(appConfig.CreateBundle(config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "Base"}, {Source: "o/r", Bundle: "base"}}})).To(Succeed())
		})

		It("are listed", func() {
			// when
			extenders := appConfig.Extenders("BASE")

			// then
			Expect(extenders).To(Equal([]string{"go"}))
		})

		It("follow renames", func() {
			// when
			err := appConfig.RenameBundle("base", "core")

			// then
			Expect(err).NotTo(HaveOccurred())
			bundle, _ := appConfig.Bundle("go")
			Expect(bundle.Extends).To(Equal([]config.BundleRef{{Bundle: "core"}, {Source: "o/r", Bundle: "base"}}), "only saved bundles are renamed")
		})

		It("get exclusions with normalized paths", func() {
			// when
			err := appConfig.SetBundleExclude("go", []config.BundleExclude{{Name: "x", Path: "/p/"}})

			// then
			Expect(err).NotTo(HaveOccurred())
			bundle, _ := appConfig.Bundle("go")
			Expect(bundle.Exclude).To(Equal([]config.BundleExclude{{Name: "x", Path: "p"}}))
		})
	})

	Describe("in bundle files", func() {
		It("reads parents of the same file and of other repositories", func() {
			// given
			document := []byte(`bundles:
  - name: base
    skills: [{name: a, path: a}]
  - name: go
    extends: [base, owner/other#x]
    exclude: [a]
`)

			// when
			file, err := config.ParseBundleFile(document, "r")

			// then
			Expect(err).NotTo(HaveOccurred())
			bundle, _ := file.Find("go")
			Expect(bundle.Extends).To(Equal([]config.BundleRef{{Bundle: "base"}, {Source: "owner/other", Bundle: "x"}}))
			Expect(bundle.Exclude).To(Equal([]config.BundleExclude{{Name: "a"}}))
		})

		DescribeTable("rejects invalid parents",
			func(document, message string) {
				// when
				_, err := config.ParseBundleFile([]byte(document), "fallback")

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			Entry("missing", "bundles:\n  - {name: a, extends: [b]}", "extends b, which the bundle file does not define (it has a)"),
			Entry("single", "extends: [base]", "defines no other bundle"),
			Entry("cycle", "bundles:\n  - {name: a, extends: [b]}\n  - {name: b, extends: [a]}", "a → b → a"),
			Entry("at the top", "extends: [a]\nbundles:\n  - {name: a}", "not both"),
		)

		Describe("editing parents and exclusions", func() {
			var dir string

			BeforeEach(func() {
				dir = filepath.Join(GinkgoT().TempDir(), "r")
				Expect(os.Mkdir(dir, 0o755)).To(Succeed())
				Expect(os.WriteFile(filepath.Join(dir, ".bundle.yaml"), []byte("bundles:\n  - name: base\n    skills: []\n  - name: go\n    description: Go\n    skills: []\n"), 0o644)).To(Succeed())
			})

			// openWithParents opens the bundle file with go extending base and
			// o/r@v1 and excluding a.
			openWithParents := func() *config.EditableBundleFile {
				GinkgoHelper()
				file, err := config.OpenBundleFile(dir)
				Expect(err).NotTo(HaveOccurred())
				Expect(file.SetExtends("go", []config.BundleRef{{Bundle: "base"}, {Source: "o/r", Ref: "v1"}})).To(Succeed())
				Expect(file.SetExclude("go", []config.BundleExclude{{Name: "a"}})).To(Succeed())
				return file
			}

			It("writes them before the skills", func() {
				// given
				file := openWithParents()

				// when
				err := file.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readFileContent(file.Path)).To(Equal("bundles:\n  - name: base\n    skills: []\n  - name: go\n    description: Go\n" +
					"    extends:\n      - base\n      - source: o/r\n        ref: v1\n    exclude:\n      - a\n    skills: []\n"))
			})

			It("does not delete a bundle another extends", func() {
				// given
				file := openWithParents()
				Expect(file.Save()).To(Succeed())

				// when
				err := file.DeleteBundle("base")

				// then
				Expect(err).To(MatchError(ContainSubstring("base is extended by go")))
			})

			It("follows renames of a parent", func() {
				// given
				file := openWithParents()
				Expect(file.Save()).To(Succeed())

				// when
				err := file.RenameBundle("base", "core")

				// then
				Expect(err).NotTo(HaveOccurred())
				bundle, err := file.Bundle("go")
				Expect(err).NotTo(HaveOccurred())
				Expect(bundle.Extends[0]).To(Equal(config.BundleRef{Bundle: "core"}))
			})

			It("does not save a cycle", func() {
				// given
				file := openWithParents()
				Expect(file.Save()).To(Succeed())
				Expect(file.RenameBundle("base", "core")).To(Succeed())
				Expect(file.SetExtends("core", []config.BundleRef{{Bundle: "go"}})).To(Succeed())
				before := readFileContent(file.Path)

				// when
				err := file.Save()

				// then
				Expect(err).To(MatchError(ContainSubstring("not saving .bundle.yaml")))
				Expect(readFileContent(file.Path)).To(Equal(before))
			})

			It("removes them when there are none", func() {
				// given
				Expect(openWithParents().Save()).To(Succeed())
				file, err := config.OpenBundleFile(dir)
				Expect(err).NotTo(HaveOccurred())
				Expect(file.RenameBundle("base", "core")).To(Succeed())
				Expect(file.SetExtends("go", nil)).To(Succeed())
				Expect(file.SetExclude("go", nil)).To(Succeed())

				// when
				err = file.Save()

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(readFileContent(file.Path)).To(Equal("bundles:\n  - name: core\n    skills: []\n  - name: go\n    description: Go\n    skills: []\n"))
			})
		})
	})
})
