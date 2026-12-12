package config_test

import (
	"os"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("Bundles", func() {
	const url = "https://example.com/a.git"
	var cfg *config.Config

	BeforeEach(func() {
		GinkgoT().Setenv(config.EnvConfigDir, GinkgoT().TempDir())
		cfg = &config.Config{}
	})

	pdf := config.BundleSkill{Name: "pdf", URL: url, Path: "skills/pdf"}

	It("creates a bundle when a skill is added and reports changes", func() {
		Expect(cfg.AddToBundle("go-starter", pdf)).To(Equal(config.BundleAdded))
		Expect(cfg.AddToBundle("Go-Starter", pdf)).To(Equal(config.BundleUnchanged))
		pinned := pdf
		pinned.Version = "1.2.0"
		Expect(cfg.AddToBundle("go-starter", pinned)).To(Equal(config.BundleUpdated))
		b, ok := cfg.Bundle("GO-STARTER")
		Expect(ok).To(BeTrue())
		Expect(b.Name).To(Equal("go-starter"))
		Expect(b.Skills).To(Equal([]config.BundleSkill{pinned}))
	})

	It("matches skill URLs ignoring case", func() {
		Expect(cfg.AddToBundle("b", pdf)).To(Equal(config.BundleAdded))
		Expect(cfg.RemoveFromBundle("b", "https://EXAMPLE.com/a.git", "skills/pdf")).To(BeTrue())
		Expect(cfg.RemoveFromBundle("b", url, "skills/pdf")).To(BeFalse())
		b, _ := cfg.Bundle("b")
		Expect(b.Skills).To(BeEmpty())
	})

	It("rejects invalid names", func() {
		_, err := cfg.AddToBundle("no spaces", pdf)
		Expect(err).To(MatchError(ContainSubstring("invalid bundle name")))
		Expect(cfg.CreateBundle(config.Bundle{Name: "-x"})).NotTo(Succeed())
		Expect(cfg.CreateBundle(config.Bundle{Name: "ok"})).To(Succeed())
		Expect(cfg.RenameBundle("ok", "a/b")).NotTo(Succeed())
	})

	It("creates, renames, describes and deletes bundles", func() {
		Expect(cfg.CreateBundle(config.Bundle{Name: "a"})).To(Succeed())
		Expect(cfg.CreateBundle(config.Bundle{Name: "A"})).To(MatchError(config.ErrBundleExists))
		Expect(cfg.CreateBundle(config.Bundle{Name: "b"})).To(Succeed())
		Expect(cfg.RenameBundle("a", "b")).To(MatchError(config.ErrBundleExists))
		Expect(cfg.RenameBundle("missing", "c")).To(MatchError(config.ErrBundleNotFound))
		Expect(cfg.RenameBundle("a", "A")).To(Succeed())
		Expect(cfg.SetBundleDescription("a", "my skills")).To(Succeed())
		Expect(cfg.SetBundleDescription("x", "")).To(MatchError(config.ErrBundleNotFound))
		b, _ := cfg.Bundle("a")
		Expect(b).To(Equal(config.Bundle{Name: "A", Description: "my skills"}))
		Expect(cfg.DeleteBundle("a")).To(BeTrue())
		Expect(cfg.DeleteBundle("a")).To(BeFalse())
		Expect(cfg.BundleList()).To(HaveLen(1))
	})

	It("replaces a bundle with PutBundle", func() {
		Expect(cfg.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))
		Expect(cfg.PutBundle(config.Bundle{Name: "A", Description: "new"})).To(Succeed())
		Expect(cfg.BundleList()).To(Equal([]config.Bundle{{Name: "A", Description: "new"}}))
	})

	It("returns copies that do not share skills", func() {
		Expect(cfg.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))
		list := cfg.BundleList()
		list[0].Skills[0].Name = "changed"
		other := &config.Config{}
		other.Replace(cfg)
		b, _ := cfg.Bundle("a")
		b.Skills[0].Name = "changed too"
		Expect(other.BundleList()[0].Skills[0].Name).To(Equal("pdf"))
		Expect(cfg.BundleList()[0].Skills[0].Name).To(Equal("pdf"))
	})

	It("saves and loads bundles", func() {
		pinned := config.BundleSkill{Name: "docx", URL: url, Ref: "main", Path: "skills/docx", Version: "1.0.0"}
		Expect(cfg.AddToBundle("go-starter", pdf)).To(Equal(config.BundleAdded))
		Expect(cfg.AddToBundle("go-starter", pinned)).To(Equal(config.BundleAdded))
		Expect(cfg.SetBundleDescription("go-starter", "Go projects")).To(Succeed())
		Expect(cfg.Save()).To(Succeed())
		p, _ := config.Path()
		data, err := os.ReadFile(p)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal(`bundles:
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
		loaded, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.BundleList()).To(Equal(cfg.BundleList()))
	})

	It("sorts bundles and their skills", func() {
		bs := []config.Bundle{{Name: "b"}, {Name: "A"}}
		config.SortBundles(bs)
		Expect(bs[0].Name).To(Equal("A"))
		ss := []config.BundleSkill{{Name: "z"}, {Name: "a", URL: "y"}, {Name: "a", URL: "x"}}
		config.SortBundleSkills(ss)
		Expect(ss).To(Equal([]config.BundleSkill{{Name: "a", URL: "x"}, {Name: "a", URL: "y"}, {Name: "z"}}))
	})

	Describe("export and import", func() {
		It("round-trips a bundle", func() {
			b := config.Bundle{Name: "go", Skills: []config.BundleSkill{pdf}}
			data, err := config.MarshalBundle(b)
			Expect(err).NotTo(HaveOccurred())
			Expect(config.ParseBundle(data)).To(Equal(b))
		})

		It("writes an empty skill list", func() {
			data, err := config.MarshalBundle(config.Bundle{Name: "go"})
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: go\nskills: []\n"))
		})

		It("normalises paths", func() {
			b, err := config.ParseBundle([]byte("name: go\nskills:\n  - {name: a, url: x, path: /skills/a/}\n  - {name: r, url: x}\n"))
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Skills[0].Path).To(Equal("skills/a"))
			Expect(b.Skills[1].Path).To(Equal("."))
		})

		DescribeTable("rejects invalid bundles",
			func(doc, msg string) {
				_, err := config.ParseBundle([]byte(doc))
				Expect(err).To(MatchError(ContainSubstring(msg)))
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

		It("round-trips them through export files", func() {
			data, err := config.MarshalBundle(linked)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("name: team\ndescription: Ours\nsource: " + url + "\nref: main\n"))
			Expect(config.ParseBundle(data)).To(Equal(linked))
			b, err := config.ParseBundle([]byte("name: t\nsource: owner/repo\n"))
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Source).To(Equal("https://github.com/owner/repo"))
			_, err = config.ParseBundle([]byte("name: t\nsource: owner/repo\nskills:\n  - {name: x, url: u}\n"))
			Expect(err).To(MatchError(ContainSubstring("has a source and skills")))
		})

		It("cannot be changed skill by skill", func() {
			Expect(cfg.PutBundle(linked)).To(Succeed())
			_, err := cfg.AddToBundle("TEAM", pdf)
			Expect(err).To(MatchError(config.ErrBundleLinked))
			Expect(err).To(MatchError(ContainSubstring("linked bundle team comes from a: change its skills")))
			Expect(cfg.CreateBundle(config.Bundle{Name: "x", Source: url, Skills: []config.BundleSkill{pdf}})).NotTo(Succeed())
			b, _ := cfg.Bundle("team")
			Expect(b).To(Equal(linked))
		})
	})

	Describe("bundle files", func() {
		It("reads skills of the repository itself, the source alias and JSON", func() {
			f, err := config.ParseBundleFile([]byte(`{"description": "D", "skills": [
				{"name": "ours", "path": "skills/ours/"},
				{"name": "pdf", "source": "owner/repo", "path": "skills/pdf", "ref": "v1", "version": "1.0.0"}]}`), "my-bundle")
			Expect(err).NotTo(HaveOccurred())
			Expect(f).To(Equal(config.BundleFile{Bundles: []config.Bundle{{Name: "my-bundle", Description: "D", Skills: []config.BundleSkill{
				{Name: "ours", Path: "skills/ours"},
				{Name: "pdf", URL: "owner/repo", Path: "skills/pdf", Ref: "v1", Version: "1.0.0"},
			}}}}))
			f, err = config.ParseBundleFile([]byte("name: team\n"), "my-bundle")
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Names()).To(Equal([]string{"team"}))
		})

		It("reads several bundles", func() {
			f, err := config.ParseBundleFile([]byte(`bundles:
  - name: go
    description: Go
    skills:
      - {name: ours, path: skills/ours}
  - name: web
    skills: []
`), "fallback")
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Multi).To(BeTrue())
			Expect(f.Names()).To(Equal([]string{"go", "web"}))
			b, ok := f.Find("GO")
			Expect(ok).To(BeTrue())
			Expect(b).To(Equal(config.Bundle{Name: "go", Description: "Go", Skills: []config.BundleSkill{{Name: "ours", Path: "skills/ours"}}}))
			_, ok = f.Find("rust")
			Expect(ok).To(BeFalse())
		})

		DescribeTable("rejects invalid bundle files",
			func(doc, msg string) {
				_, err := config.ParseBundleFile([]byte(doc), "fallback")
				Expect(err).To(MatchError(ContainSubstring(msg)))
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

		It("names a bundle without a name after its repository, as a valid name", func() {
			for repo, name := range map[string]string{".github": "github", "Team Bundle": "Team-Bundle", "...": "bundle", "ok_1.x": "ok_1.x"} {
				f, err := config.ParseBundleFile([]byte("skills: []"), repo)
				Expect(err).NotTo(HaveOccurred(), repo)
				Expect(f.Names()).To(Equal([]string{name}), repo)
				Expect(config.ValidateBundleName(name)).To(Succeed())
			}
		})
	})

	It("checks the bundle a linked bundle uses", func() {
		Expect(cfg.PutBundle(config.Bundle{Name: "a", Source: url, RepoBundle: "go"})).To(Succeed())
		Expect(cfg.PutBundle(config.Bundle{Name: "b", RepoBundle: "go"})).To(MatchError(ContainSubstring("has no source")))
		Expect(cfg.PutBundle(config.Bundle{Name: "c", Source: url, RepoBundle: "a b"})).To(MatchError(ContainSubstring("invalid bundle name")))
		data, err := config.MarshalBundle(config.Bundle{Name: "a", Source: url, RepoBundle: "go"})
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal("name: a\nsource: " + url + "\nbundle: go\n"))
	})

	It("keeps bundles when other settings change through a reloaded file", func() {
		Expect(cfg.AddToBundle("a", pdf)).To(Equal(config.BundleAdded))
		Expect(cfg.Save()).To(Succeed())
		loaded, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		loaded.SetDefaultAgents([]string{"codex"})
		Expect(loaded.Save()).To(Succeed())
		again, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(again.BundleList()).To(HaveLen(1))
	})
})
