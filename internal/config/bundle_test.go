package config_test

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("Bundles", func() {
	const url = "https://example.com/a.git"
	var appConfig *config.Config

	BeforeEach(func() {
		GinkgoT().Setenv(config.EnvConfigDir, GinkgoT().TempDir())
		appConfig = &config.Config{}
	})

	pdf := config.BundleSkill{Name: "pdf", URL: url, Path: "skills/pdf"}

	Describe("adding skills", func() {
		It("creates a bundle when a skill is added", func() {
			// when
			change, err := appConfig.AddToBundle("go-starter", pdf)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleAdded))
		})

		It("reports a skill added again to the bundle, named in another case, as unchanged", func() {
			// given
			Expect(appConfig.AddToBundle("go-starter", pdf)).To(Equal(config.BundleAdded))

			// when
			change, err := appConfig.AddToBundle("Go-Starter", pdf)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleUnchanged))
		})

		It("updates a skill added again with another version", func() {
			// given
			Expect(appConfig.AddToBundle("go-starter", pdf)).To(Equal(config.BundleAdded))
			pinned := pdf
			pinned.Version = "1.2.0"

			// when
			change, err := appConfig.AddToBundle("go-starter", pinned)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleUpdated))
			bundle, ok := appConfig.Bundle("GO-STARTER")
			Expect(ok).To(BeTrue())
			Expect(bundle.Name).To(Equal("go-starter"))
			Expect(bundle.Skills).To(Equal([]config.BundleSkill{pinned}))
		})
	})

	Describe("removing skills", func() {
		BeforeEach(func() {
			Expect(appConfig.AddToBundle("b", pdf)).To(Equal(config.BundleAdded))
		})

		It("matches skill URLs ignoring case", func() {
			// when
			removed := appConfig.RemoveFromBundle("b", "https://EXAMPLE.com/a.git", "skills/pdf")

			// then
			Expect(removed).To(BeTrue())
			bundle, _ := appConfig.Bundle("b")
			Expect(bundle.Skills).To(BeEmpty())
		})

		It("reports a skill that is not in the bundle as not removed", func() {
			// given
			Expect(appConfig.RemoveFromBundle("b", url, "skills/pdf")).To(BeTrue())

			// when
			removed := appConfig.RemoveFromBundle("b", url, "skills/pdf")

			// then
			Expect(removed).To(BeFalse())
		})
	})

	Describe("invalid names", func() {
		It("are rejected when a skill is added", func() {
			// when
			_, err := appConfig.AddToBundle("no spaces", pdf)

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid bundle name")))
		})

		It("are rejected when a bundle is created", func() {
			// when
			err := appConfig.CreateBundle(config.Bundle{Name: "-x"})

			// then
			Expect(err).To(HaveOccurred())
		})

		It("are rejected when a bundle is renamed", func() {
			// given
			Expect(appConfig.CreateBundle(config.Bundle{Name: "ok"})).To(Succeed())

			// when
			err := appConfig.RenameBundle("ok", "a/b")

			// then
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("creating, renaming, describing and deleting bundles", func() {
		BeforeEach(func() {
			Expect(appConfig.CreateBundle(config.Bundle{Name: "a"})).To(Succeed())
		})

		It("does not create a bundle whose name differs only in case", func() {
			// when
			err := appConfig.CreateBundle(config.Bundle{Name: "A"})

			// then
			Expect(err).To(MatchError(config.ErrBundleExists))
			Expect(appConfig.BundleList()).To(Equal([]config.Bundle{{Name: "a"}}))
		})

		It("does not rename a bundle to the name of another", func() {
			// given
			Expect(appConfig.CreateBundle(config.Bundle{Name: "b"})).To(Succeed())

			// when
			err := appConfig.RenameBundle("a", "b")

			// then
			Expect(err).To(MatchError(config.ErrBundleExists))
			Expect(appConfig.BundleList()).To(Equal([]config.Bundle{{Name: "a"}, {Name: "b"}}))
		})

		It("does not rename a missing bundle", func() {
			// when
			err := appConfig.RenameBundle("missing", "c")

			// then
			Expect(err).To(MatchError(config.ErrBundleNotFound))
			Expect(appConfig.BundleList()).To(Equal([]config.Bundle{{Name: "a"}}))
		})

		It("renames a bundle to its name in another case", func() {
			// when
			err := appConfig.RenameBundle("a", "A")

			// then
			Expect(err).NotTo(HaveOccurred())
			bundle, ok := appConfig.Bundle("a")
			Expect(ok).To(BeTrue())
			Expect(bundle.Name).To(Equal("A"))
		})

		It("describes a bundle", func() {
			// given
			Expect(appConfig.RenameBundle("a", "A")).To(Succeed())

			// when
			err := appConfig.SetBundleDescription("a", "my skills")

			// then
			Expect(err).NotTo(HaveOccurred())
			bundle, _ := appConfig.Bundle("a")
			Expect(bundle).To(Equal(config.Bundle{Name: "A", Description: "my skills"}))
		})

		It("does not describe a missing bundle", func() {
			// when
			err := appConfig.SetBundleDescription("x", "")

			// then
			Expect(err).To(MatchError(config.ErrBundleNotFound))
		})

		It("deletes a bundle", func() {
			// given
			Expect(appConfig.CreateBundle(config.Bundle{Name: "b"})).To(Succeed())

			// when
			deleted := appConfig.DeleteBundle("a")

			// then
			Expect(deleted).To(BeTrue())
			Expect(appConfig.BundleList()).To(HaveLen(1))
		})

		It("reports a missing bundle as not deleted", func() {
			// given
			Expect(appConfig.DeleteBundle("a")).To(BeTrue())

			// when
			deleted := appConfig.DeleteBundle("a")

			// then
			Expect(deleted).To(BeFalse())
		})
	})

	It("replaces a bundle with PutBundle", func() {
		// given
		Expect(appConfig.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))

		// when
		err := appConfig.PutBundle(config.Bundle{Name: "A", Description: "new"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(appConfig.BundleList()).To(Equal([]config.Bundle{{Name: "A", Description: "new"}}))
	})

	Describe("copies", func() {
		BeforeEach(func() {
			Expect(appConfig.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))
		})

		It("returns a bundle list that does not share skills", func() {
			// given
			list := appConfig.BundleList()

			// when
			list[0].Skills[0].Name = "changed"

			// then
			Expect(appConfig.BundleList()[0].Skills[0].Name).To(Equal("pdf"))
		})

		It("returns a bundle that does not share skills", func() {
			// given
			bundle, _ := appConfig.Bundle("a")

			// when
			bundle.Skills[0].Name = "changed too"

			// then
			Expect(appConfig.BundleList()[0].Skills[0].Name).To(Equal("pdf"))
		})

		It("replaces the bundles of another config without sharing skills", func() {
			// given
			other := &config.Config{}
			other.Replace(appConfig)
			renamed := pdf
			renamed.Name = "changed"

			// when
			change, err := appConfig.AddToBundle("a", renamed)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(change).To(Equal(config.BundleUpdated))
			Expect(other.BundleList()[0].Skills[0].Name).To(Equal("pdf"))
		})
	})

	Describe("saving and loading", func() {
		BeforeEach(func() {
			pinned := config.BundleSkill{Name: "docx", URL: url, Ref: "main", Path: "skills/docx", Version: "1.0.0"}
			Expect(appConfig.AddToBundle("go-starter", pdf)).To(Equal(config.BundleAdded))
			Expect(appConfig.AddToBundle("go-starter", pinned)).To(Equal(config.BundleAdded))
			Expect(appConfig.SetBundleDescription("go-starter", "Go projects")).To(Succeed())
		})

		It("writes bundles to the config file", func() {
			// given
			path, err := config.Path()
			Expect(err).NotTo(HaveOccurred())

			// when
			saveErr := appConfig.Save()

			// then
			Expect(saveErr).NotTo(HaveOccurred())
			Expect(readFileContent(path)).To(Equal(`bundles:
  - name: go-starter
    description: Go projects
    skills:
      - name: pdf
        url: https://example.com/a.git
        path: skills/pdf
      - name: docx
        url: https://example.com/a.git
        ref: main
        path: skills/docx
        version: 1.0.0
`))
		})

		It("loads bundles back unchanged", func() {
			// given
			Expect(appConfig.Save()).To(Succeed())

			// when
			loaded, err := config.Load()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.BundleList()).To(Equal(appConfig.BundleList()))
		})
	})

	It("sorts bundles by name ignoring case", func() {
		// given
		bundles := []config.Bundle{{Name: "b"}, {Name: "A"}}

		// when
		config.SortBundles(bundles)

		// then
		Expect(bundles[0].Name).To(Equal("A"))
	})

	It("sorts the skills of a bundle by name, then by source", func() {
		// given
		skills := []config.BundleSkill{{Name: "z"}, {Name: "a", URL: "y"}, {Name: "a", URL: "x"}}

		// when
		config.SortBundleSkills(skills)

		// then
		Expect(skills).To(Equal([]config.BundleSkill{{Name: "a", URL: "x"}, {Name: "a", URL: "y"}, {Name: "z"}}))
	})

	Describe("export and import", func() {
		It("round-trips a bundle", func() {
			// given
			bundle := config.Bundle{Name: "go", Skills: []config.BundleSkill{pdf}}
			data, err := config.MarshalBundle(bundle)
			Expect(err).NotTo(HaveOccurred())

			// when
			parsed, err := config.ParseBundle(data)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(Equal(bundle))
		})

		It("writes an empty skill list", func() {
			// when
			data, err := config.MarshalBundle(config.Bundle{Name: "go"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: go\nskills: []\n"))
		})

		It("normalises paths", func() {
			// when
			bundle, err := config.ParseBundle([]byte("name: go\nskills:\n  - {name: a, url: x, path: /skills/a/}\n  - {name: r, url: x}\n"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(bundle.Skills[0].Path).To(Equal("skills/a"))
			Expect(bundle.Skills[1].Path).To(Equal("."))
		})

		DescribeTable("rejects invalid bundles",
			func(document, message string) {
				// when
				_, err := config.ParseBundle([]byte(document))

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			Entry("not YAML", "name: [", "parse bundle"),
			Entry("no name", "skills: []", "no name"),
			Entry("bad name", "name: a b", "invalid bundle name"),
			Entry("no url", "name: a\nskills:\n  - {name: x, path: p}", "has no url"),
			Entry("no skill name", "name: a\nskills:\n  - {url: u, path: p}", "has no name"),
			Entry("duplicate", "name: a\nskills:\n  - {name: x, url: u, path: p}\n  - {name: y, url: U, path: p/}", "listed twice"),
		)
	})

	Describe("linked bundles", func() {
		linked := config.Bundle{Name: "team", Description: "Ours", Source: url, Ref: "main"}

		It("are exported with their source and ref instead of skills", func() {
			// when
			data, err := config.MarshalBundle(linked)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: team\ndescription: Ours\nsource: " + url + "\nref: main\n"))
		})

		It("are imported back from export files", func() {
			// given
			data, err := config.MarshalBundle(linked)
			Expect(err).NotTo(HaveOccurred())

			// when
			parsed, err := config.ParseBundle(data)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(Equal(linked))
		})

		It("are imported with a normalized source", func() {
			// when
			bundle, err := config.ParseBundle([]byte("name: t\nsource: owner/repo\n"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(bundle.Source).To(Equal("https://github.com/owner/repo"))
		})

		It("are not imported with skills", func() {
			// when
			_, err := config.ParseBundle([]byte("name: t\nsource: owner/repo\nskills:\n  - {name: x, url: u}\n"))

			// then
			Expect(err).To(MatchError(ContainSubstring("has a source and skills")))
		})

		It("cannot be changed skill by skill", func() {
			// given
			Expect(appConfig.PutBundle(linked)).To(Succeed())

			// when
			_, err := appConfig.AddToBundle("TEAM", pdf)

			// then
			Expect(err).To(MatchError(config.ErrBundleLinked))
			Expect(err).To(MatchError(ContainSubstring("linked bundle team comes from a: change its skills")))
			bundle, _ := appConfig.Bundle("team")
			Expect(bundle).To(Equal(linked))
		})

		It("cannot be created with skills", func() {
			// when
			err := appConfig.CreateBundle(config.Bundle{Name: "x", Source: url, Skills: []config.BundleSkill{pdf}})

			// then
			Expect(err).To(HaveOccurred())
		})
	})

	Describe("bundle files", func() {
		It("reads skills of the repository itself, the source alias and JSON", func() {
			// given
			document := []byte(`{"description": "D", "skills": [
				{"name": "ours", "path": "skills/ours/"},
				{"name": "pdf", "source": "owner/repo", "path": "skills/pdf", "ref": "v1", "version": "1.0.0"}]}`)

			// when
			file, err := config.ParseBundleFile(document, "my-bundle")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(file).To(Equal(config.BundleFile{Bundles: []config.Bundle{{Name: "my-bundle", Description: "D", Skills: []config.BundleSkill{
				{Name: "ours", Path: "skills/ours"},
				{Name: "pdf", URL: "owner/repo", Path: "skills/pdf", Ref: "v1", Version: "1.0.0"},
			}}}}))
		})

		It("keeps the name a single bundle has in the file", func() {
			// when
			file, err := config.ParseBundleFile([]byte("name: team\n"), "my-bundle")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(file.Names()).To(Equal([]string{"team"}))
		})

		Describe("with several bundles", func() {
			var file config.BundleFile

			BeforeEach(func() {
				var err error
				file, err = config.ParseBundleFile([]byte(`bundles:
  - name: go
    description: Go
    skills:
      - {name: ours, path: skills/ours}
  - name: web
    skills: []
`), "fallback")
				Expect(err).NotTo(HaveOccurred())
			})

			It("reads all bundles, in order", func() {
				// when
				names := file.Names()

				// then
				Expect(file.Multi).To(BeTrue())
				Expect(names).To(Equal([]string{"go", "web"}))
			})

			It("finds a bundle by name ignoring case", func() {
				// when
				bundle, ok := file.Find("GO")

				// then
				Expect(ok).To(BeTrue())
				Expect(bundle).To(Equal(config.Bundle{Name: "go", Description: "Go", Skills: []config.BundleSkill{{Name: "ours", Path: "skills/ours"}}}))
			})

			It("does not find a bundle the file does not define", func() {
				// when
				_, ok := file.Find("rust")

				// then
				Expect(ok).To(BeFalse())
			})
		})

		DescribeTable("rejects invalid bundle files",
			func(document, message string) {
				// when
				_, err := config.ParseBundleFile([]byte(document), "fallback")

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			Entry("source", "source: owner/repo", "cannot link to a source"),
			Entry("bad name", "name: a b", "invalid bundle name"),
			Entry("url and source", "skills:\n  - {name: x, url: a, source: b}", "has both url and source"),
			Entry("ref without url", "skills:\n  - {name: x, path: p, ref: main}", "has a ref but no url"),
			Entry("duplicate", "skills:\n  - {name: x, path: p}\n  - {name: y, path: /p}", "listed twice"),
			Entry("skills and bundles", "skills: []\nbundles:\n  - {name: a}", "not both"),
			Entry("unnamed bundle", "bundles:\n  - {skills: []}", "bundle 1 has no name"),
			Entry("bundle twice", "bundles:\n  - {name: a}\n  - {name: A}", "bundle A is defined twice"),
			Entry("bad bundle", "bundles:\n  - {name: a, skills: [{path: p}]}", "bundle a: skill 1 has no name"),
			Entry("linked bundle", "bundles:\n  - {name: a, source: x}", "bundle a: a bundle file cannot link"),
			Entry("source and bundles", "source: owner/repo\nbundles:\n  - {name: a}", "not both"),
			Entry("bundle and bundles", "bundle: a\nbundles:\n  - {name: a}", "not both"),
			Entry("no bundles", "bundles: []", "the bundles list is empty"),
		)

		DescribeTable("names a bundle without a name after its repository, as a valid name",
			func(repoName, bundleName string) {
				// when
				file, err := config.ParseBundleFile([]byte("skills: []"), repoName)

				// then
				Expect(err).NotTo(HaveOccurred(), repoName)
				Expect(file.Names()).To(Equal([]string{bundleName}), repoName)
				Expect(config.ValidateBundleName(bundleName)).To(Succeed())
			},
			Entry("a hidden directory", ".github", "github"),
			Entry("a name with a space", "Team Bundle", "Team-Bundle"),
			Entry("a name of dots only", "...", "bundle"),
			Entry("a valid name", "ok_1.x", "ok_1.x"),
		)
	})

	Describe("the bundle a linked bundle uses", func() {
		It("is accepted with a source", func() {
			// when
			err := appConfig.PutBundle(config.Bundle{Name: "a", Source: url, RepoBundle: "go"})

			// then
			Expect(err).NotTo(HaveOccurred())
		})

		It("is rejected without a source", func() {
			// when
			err := appConfig.PutBundle(config.Bundle{Name: "b", RepoBundle: "go"})

			// then
			Expect(err).To(MatchError(ContainSubstring("has no source")))
		})

		It("is rejected with an invalid name", func() {
			// when
			err := appConfig.PutBundle(config.Bundle{Name: "c", Source: url, RepoBundle: "a b"})

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid bundle name")))
		})

		It("is exported as bundle", func() {
			// when
			data, err := config.MarshalBundle(config.Bundle{Name: "a", Source: url, RepoBundle: "go"})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: a\nsource: " + url + "\nbundle: go\n"))
		})
	})

	It("keeps bundles when other settings change through a reloaded file", func() {
		// given
		Expect(appConfig.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))
		Expect(appConfig.Save()).To(Succeed())
		loaded, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		loaded.SetDefaultAgents([]string{"codex"})
		Expect(loaded.Save()).To(Succeed())

		// when
		again, err := config.Load()

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(again.BundleList()).To(HaveLen(1))
	})
})
