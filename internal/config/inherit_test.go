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
	var cfg *config.Config

	BeforeEach(func() {
		GinkgoT().Setenv(config.EnvConfigDir, GinkgoT().TempDir())
		cfg = &config.Config{}
	})

	DescribeTable("reads parents in short and full form",
		func(doc string, want config.BundleRef, again string) {
			var r config.BundleRef
			Expect(yaml.Unmarshal([]byte(doc), &r)).To(Succeed())
			Expect(r).To(Equal(want))
			data, err := yaml.Marshal(r)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal(again))
		},
		Entry("a saved bundle", "base", config.BundleRef{Bundle: "base"}, "base\n"),
		Entry("a repository", "owner/repo", config.BundleRef{Source: "owner/repo"}, "owner/repo\n"),
		Entry("a bundle of a repository", "owner/repo#go", config.BundleRef{Source: "owner/repo", Bundle: "go"}, "owner/repo#go\n"),
		Entry("with a ref", "{source: owner/repo, ref: v2, bundle: go}", config.BundleRef{Source: "owner/repo", Ref: "v2", Bundle: "go"},
			"source: owner/repo\nref: v2\nbundle: go\n"),
	)

	It("describes parents", func() {
		Expect(config.BundleRef{Source: "https://github.com/o/r", Ref: "v2", Bundle: "go"}.String()).To(Equal("o/r@v2#go"))
		Expect(config.BundleRef{Bundle: "base"}.String()).To(Equal("base"))
	})

	It("reads and matches exclusions", func() {
		var ex []config.BundleExclude
		Expect(yaml.Unmarshal([]byte("[pdf, {name: x, source: u, path: /p/}]"), &ex)).To(Succeed())
		Expect(ex).To(Equal([]config.BundleExclude{{Name: "pdf"}, {Name: "x", URL: "u", Path: "/p/"}}))
		Expect(ex[0].Matches(config.BundleSkill{Name: "PDF", URL: "a", Path: "b"})).To(BeTrue())
		Expect(ex[1].Matches(config.BundleSkill{Name: "x", URL: "U", Path: "p"})).To(BeTrue())
		Expect(ex[1].Matches(config.BundleSkill{Name: "x", URL: "v", Path: "p"})).To(BeFalse())
		data, err := yaml.Marshal(ex)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal("- pdf\n- name: x\n  url: u\n  path: /p/\n"))
	})

	It("excludes by source and path only when names clash", func() {
		a := config.BundleSkill{Name: "a", URL: "u", Path: "x"}
		b := config.BundleSkill{Name: "a", URL: "v", Path: "y"}
		Expect(config.ExcludeFor(a, []config.BundleSkill{a})).To(Equal(config.BundleExclude{Name: "a"}))
		Expect(config.ExcludeFor(a, []config.BundleSkill{a, b})).To(Equal(config.BundleExclude{Name: "a", URL: "u", Path: "x"}))
	})

	It("saves parents and exclusions and round-trips them through export files", func() {
		b := config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "base"}, {Source: "https://github.com/o/r", Bundle: "x"}},
			Exclude: []config.BundleExclude{{Name: "pdf"}}}
		Expect(cfg.CreateBundle(b)).To(Succeed())
		got, _ := cfg.Bundle("go")
		Expect(got).To(Equal(b))
		data, err := config.MarshalBundle(b)
		Expect(err).NotTo(HaveOccurred())
		Expect(string(data)).To(Equal("name: go\nextends:\n  - base\n  - https://github.com/o/r#x\nexclude:\n  - pdf\nskills: []\n"))
		parsed, err := config.ParseBundle([]byte("name: go\nextends: [base, o/r#x]\nexclude: [pdf]\n"))
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed).To(Equal(config.Bundle{Name: "go", Extends: b.Extends, Exclude: b.Exclude}))

		Expect(cfg.Save()).To(Succeed())
		loaded, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(loaded.BundleList()).To(Equal([]config.Bundle{b}))
	})

	It("normalizes the sources of exclusions it imports", func() {
		parsed, err := config.ParseBundle([]byte("name: go\nextends: [o/r#x]\nexclude:\n  - {name: pdf, url: anthropics/skills}\n"))
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed.Exclude).To(Equal([]config.BundleExclude{{Name: "pdf", URL: "https://github.com/anthropics/skills"}}))
		_, err = config.ParseBundle([]byte("name: go\nextends: [o/r#x]\nexclude:\n  - {name: pdf, url: \"http://example.com/o/r\"}\n"))
		Expect(err).To(MatchError(ContainSubstring("exclusion pdf from")))
	})

	DescribeTable("rejects invalid parents",
		func(b config.Bundle, msg string) {
			Expect(cfg.PutBundle(b)).To(MatchError(ContainSubstring(msg)))
		},
		Entry("itself", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "A"}}}, "cannot extend itself"),
		Entry("twice", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b"}, {Bundle: "B"}}}, "extends B twice"),
		Entry("ref without source", config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b", Ref: "v1"}}}, "has a ref but no source"),
		Entry("bad name", config.Bundle{Name: "a", Extends: []config.BundleRef{{Source: "o/r", Bundle: "a b"}}}, "invalid bundle name"),
		Entry("linked", config.Bundle{Name: "a", Source: "o/r", Extends: []config.BundleRef{{Bundle: "b"}}}, "what a linked bundle extends comes from its bundle file"),
		Entry("empty exclusion", config.Bundle{Name: "a", Exclude: []config.BundleExclude{{URL: "u"}}}, "neither a name nor a path"),
	)

	It("rejects cycles among saved bundles", func() {
		Expect(cfg.CreateBundle(config.Bundle{Name: "a", Extends: []config.BundleRef{{Bundle: "b"}}})).To(Succeed())
		Expect(cfg.CreateBundle(config.Bundle{Name: "b", Extends: []config.BundleRef{{Bundle: "c"}}})).To(Succeed())
		err := cfg.CreateBundle(config.Bundle{Name: "c", Extends: []config.BundleRef{{Bundle: "a"}}})
		Expect(err).To(MatchError(config.ErrBundleCycle))
		Expect(err).To(MatchError(ContainSubstring("c → a → b → c")))
		Expect(cfg.CreateBundle(config.Bundle{Name: "c"})).To(Succeed())
		Expect(cfg.SetBundleExtends("c", []config.BundleRef{{Bundle: "b"}})).To(MatchError(config.ErrBundleCycle))
		Expect(cfg.SetBundleExtends("c", []config.BundleRef{{Source: "o/r"}})).To(Succeed())
		Expect(cfg.SetBundleExtends("x", nil)).To(MatchError(config.ErrBundleNotFound))
	})

	It("follows renames and lists the bundles that extend one", func() {
		Expect(cfg.CreateBundle(config.Bundle{Name: "base"})).To(Succeed())
		Expect(cfg.CreateBundle(config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "Base"}, {Source: "o/r", Bundle: "base"}}})).To(Succeed())
		Expect(cfg.Extenders("BASE")).To(Equal([]string{"go"}))
		Expect(cfg.RenameBundle("base", "core")).To(Succeed())
		b, _ := cfg.Bundle("go")
		Expect(b.Extends).To(Equal([]config.BundleRef{{Bundle: "core"}, {Source: "o/r", Bundle: "base"}}), "only saved bundles are renamed")
		Expect(cfg.SetBundleExclude("go", []config.BundleExclude{{Name: "x", Path: "/p/"}})).To(Succeed())
		b, _ = cfg.Bundle("go")
		Expect(b.Exclude).To(Equal([]config.BundleExclude{{Name: "x", Path: "p"}}))
	})

	Describe("in bundle files", func() {
		It("reads parents of the same file and of other repositories", func() {
			f, err := config.ParseBundleFile([]byte(`bundles:
  - name: base
    skills: [{name: a, path: a}]
  - name: go
    extends: [base, owner/other#x]
    exclude: [a]
`), "r")
			Expect(err).NotTo(HaveOccurred())
			b, _ := f.Find("go")
			Expect(b.Extends).To(Equal([]config.BundleRef{{Bundle: "base"}, {Source: "owner/other", Bundle: "x"}}))
			Expect(b.Exclude).To(Equal([]config.BundleExclude{{Name: "a"}}))
		})

		DescribeTable("rejects invalid parents",
			func(doc, msg string) {
				_, err := config.ParseBundleFile([]byte(doc), "fallback")
				Expect(err).To(MatchError(ContainSubstring(msg)))
			},
			Entry("missing", "bundles:\n  - {name: a, extends: [b]}", "extends b, which the bundle file does not define (it has a)"),
			Entry("single", "extends: [base]", "defines no other bundle"),
			Entry("cycle", "bundles:\n  - {name: a, extends: [b]}\n  - {name: b, extends: [a]}", "a → b → a"),
			Entry("at the top", "extends: [a]\nbundles:\n  - {name: a}", "not both"),
		)

		It("edits parents and exclusions, following renames", func() {
			dir := filepath.Join(GinkgoT().TempDir(), "r")
			Expect(os.Mkdir(dir, 0o755)).To(Succeed())
			Expect(os.WriteFile(filepath.Join(dir, ".bundle.yaml"), []byte("bundles:\n  - name: base\n    skills: []\n  - name: go\n    description: Go\n    skills: []\n"), 0o644)).To(Succeed())
			f, err := config.OpenBundleFile(dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.SetExtends("go", []config.BundleRef{{Bundle: "base"}, {Source: "o/r", Ref: "v1"}})).To(Succeed())
			Expect(f.SetExclude("go", []config.BundleExclude{{Name: "a"}})).To(Succeed())
			Expect(f.Save()).To(Succeed())
			data, err := os.ReadFile(f.Path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("bundles:\n  - name: base\n    skills: []\n  - name: go\n    description: Go\n" +
				"    extends:\n      - base\n      - source: o/r\n        ref: v1\n    exclude:\n      - a\n    skills: []\n"))

			Expect(f.DeleteBundle("base")).To(MatchError(ContainSubstring("base is extended by go")))
			Expect(f.RenameBundle("base", "core")).To(Succeed())
			b, err := f.Bundle("go")
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Extends[0]).To(Equal(config.BundleRef{Bundle: "core"}))

			Expect(f.SetExtends("core", []config.BundleRef{{Bundle: "go"}})).To(Succeed())
			Expect(f.Save()).To(MatchError(ContainSubstring("not saving .bundle.yaml")))
			f, err = config.OpenBundleFile(dir)
			Expect(err).NotTo(HaveOccurred())
			Expect(f.RenameBundle("base", "core")).To(Succeed())
			Expect(f.SetExtends("go", nil)).To(Succeed())
			Expect(f.SetExclude("go", nil)).To(Succeed())
			Expect(f.Save()).To(Succeed())
			data, err = os.ReadFile(f.Path)
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(Equal("bundles:\n  - name: core\n    skills: []\n  - name: go\n    description: Go\n    skills: []\n"))
		})
	})
})
