package app_test

import (
	"context"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/go-git/go-git/v5"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Bundle inheritance", func() {
	var (
		a                  *app.App
		base, one, other   string
		alpha, beta, gamma config.BundleSkill
		ctx                = context.Background()
	)

	BeforeEach(func() {
		base = GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		one, other = filepath.Join(base, "one"), filepath.Join(base, "other")
		_, err := testutil.InitRepo(one, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "A", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "B", ""),
		})
		Expect(err).NotTo(HaveOccurred())
		_, err = testutil.InitRepo(other, map[string]string{"gamma/SKILL.md": testutil.SkillMD("gamma", "G", "")})
		Expect(err).NotTo(HaveOccurred())
		u1, u2 := testutil.FileURL(one), testutil.FileURL(other)
		alpha = config.BundleSkill{Name: "alpha", URL: u1, Path: "skills/alpha"}
		beta = config.BundleSkill{Name: "beta", URL: u1, Path: "skills/beta"}
		gamma = config.BundleSkill{Name: "gamma", URL: u2, Path: "gamma"}
		a, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	put := func(b config.Bundle) {
		GinkgoHelper()
		Expect(a.Config.PutBundle(b)).To(Succeed())
	}
	names := func(items []app.BundleItem) []string {
		var out []string
		for _, it := range items {
			s := it.Entry.Name + "<" + it.From
			if it.Excluded {
				s += " excluded"
			}
			Expect(it.Err).NotTo(HaveOccurred(), it.Entry.Name)
			out = append(out, s)
		}
		return out
	}

	It("merges the skills of saved parents in order, with exclusions and overrides", func() {
		put(config.Bundle{Name: "base", Skills: []config.BundleSkill{alpha, gamma}})
		put(config.Bundle{Name: "mid", Skills: []config.BundleSkill{beta}})
		pinned := alpha
		pinned.Version = "1.0.0"
		b := config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "base"}, {Bundle: "mid"}},
			Exclude: []config.BundleExclude{{Name: "gamma"}, {Name: "zeta"}}, Skills: []config.BundleSkill{pinned}}
		put(b)

		ex, err := a.ExpandBundle(ctx, b, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(ex.Bundle.Skills).To(Equal([]config.BundleSkill{beta, pinned}))
		Expect(ex.From).To(Equal([]string{"mid", ""}))
		Expect(ex.Excluded).To(Equal([]app.ExpandedSkill{{Skill: gamma, From: "base"}}))
		Expect(ex.Unmatched).To(Equal([]config.BundleExclude{{Name: "zeta"}}))

		got, items, err := a.LoadBundle(ctx, b, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(got.Skills).To(Equal(ex.Bundle.Skills))
		Expect(names(items)).To(Equal([]string{"beta<mid", "alpha<", "gamma<base excluded"}))
		Expect(items[1].Selector()).To(Equal(app.Selector{Version: "1.0.0"}), "its own version wins")
	})

	It("lets a later parent win and collapses diamonds", func() {
		pinned := alpha
		pinned.Version = "1.0.0"
		put(config.Bundle{Name: "core", Skills: []config.BundleSkill{alpha, beta}})
		put(config.Bundle{Name: "b", Extends: []config.BundleRef{{Bundle: "core"}}, Skills: []config.BundleSkill{pinned}})
		put(config.Bundle{Name: "c", Extends: []config.BundleRef{{Bundle: "core"}}})
		ex, err := a.ExpandBundle(ctx, config.Bundle{Name: "top", Extends: []config.BundleRef{{Bundle: "b"}, {Bundle: "c"}}}, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(ex.Bundle.Skills).To(Equal([]config.BundleSkill{beta, alpha}), "c replaces the pinned alpha of b")
		Expect(ex.From).To(Equal([]string{"core", "core"}))
	})

	It("keys fetched sources ignoring the case of remote URLs only", func() {
		Expect(app.SourceKeyOf("Owner/Repo")).To(Equal(app.SourceKeyOf("https://github.com/owner/repo")))
		Expect(app.SourceKeyOf(one)).NotTo(Equal(app.SourceKeyOf(filepath.Join(base, "ONE"))), "paths may differ in case")
	})

	It("reports missing parents", func() {
		put(config.Bundle{Name: "mid", Extends: []config.BundleRef{{Bundle: "nope"}}})
		_, _, err := a.LoadBundle(ctx, config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "mid"}}}, false)
		Expect(err).To(MatchError(config.ErrBundleNotFound))
		Expect(err).To(MatchError(ContainSubstring("mid extends nope: bundle not found: nope")))
	})

	Describe("bundle repositories", func() {
		var teamDir, webDir string

		BeforeEach(func() {
			teamDir, webDir = filepath.Join(base, "team"), filepath.Join(base, "web")
			_, err := testutil.InitRepo(webDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: web, skills: [{name: gamma, url: " + testutil.FileURL(other) + ", path: gamma}, {name: site, path: site}]}\n" +
					"  - {name: other, skills: []}\n",
				"site/SKILL.md": testutil.SkillMD("site", "S", ""),
			})
			Expect(err).NotTo(HaveOccurred())
			_, err = testutil.InitRepo(teamDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: base, skills: [{name: ours, path: skills/ours}]}\n" +
					"  - name: go\n    extends: [base, '" + testutil.FileURL(webDir) + "#web']\n    exclude: [gamma]\n" +
					"    skills: [{name: alpha, url: " + testutil.FileURL(one) + ", path: skills/alpha}]\n",
				"skills/ours/SKILL.md": testutil.SkillMD("ours", "O", ""),
			})
			Expect(err).NotTo(HaveOccurred())
		})

		It("expands bundles of the same file and of other repositories", func() {
			b := config.Bundle{Name: "mine", Source: testutil.FileURL(teamDir), RepoBundle: "go"}
			got, items, err := a.LoadBundle(ctx, b, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Name).To(Equal("mine"))
			web := source.DisplayName(testutil.FileURL(webDir)) + "#web"
			Expect(names(items)).To(Equal([]string{"ours<base", "site<" + web, "alpha<", "gamma<" + web + " excluded"}))
			Expect(items[0].Checkout.URL).To(Equal(testutil.FileURL(teamDir)), "skills of a repository come from its checkout")
			Expect(items[1].Checkout.URL).To(Equal(testutil.FileURL(webDir)))
		})

		It("expands saved bundles that extend linked bundles and repositories", func() {
			put(config.Bundle{Name: "team", Source: testutil.FileURL(teamDir), RepoBundle: "base"})
			b := config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "team"}, {Source: testutil.FileURL(webDir), Bundle: "web"}},
				Exclude: []config.BundleExclude{{Name: "site"}}}
			_, items, err := a.LoadBundle(ctx, b, false)
			Expect(err).NotTo(HaveOccurred())
			web := source.DisplayName(testutil.FileURL(webDir)) + "#web"
			Expect(names(items)).To(Equal([]string{"ours<team", "gamma<" + web, "site<" + web + " excluded"}))
		})

		It("finds bundles of several repositories that extend each other", func() {
			Expect(testutil.WriteFiles(webDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: web, extends: ['" + testutil.FileURL(teamDir) + "#go']}\n  - {name: other}\n",
			})).To(Succeed())
			repo, err := git.PlainOpen(webDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, webDir, map[string]string{}, "cycle")).To(Succeed())
			_, err = a.ExpandBundle(ctx, config.Bundle{Name: "x", Extends: []config.BundleRef{{Source: testutil.FileURL(teamDir), Bundle: "go"}}}, false)
			Expect(err).To(MatchError(config.ErrBundleCycle))
		})

		It("reads an exclusion by path without a url as a skill of the same repository", func() {
			u2 := testutil.FileURL(other)
			Expect(testutil.WriteFiles(teamDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: base, skills: [{name: review, path: skills/review}, {name: review, url: " + u2 + ", path: skills/review}]}\n" +
					"  - {name: go, extends: [base], exclude: [{name: review, path: skills/review}]}\n",
			})).To(Succeed())
			repo, err := git.PlainOpen(teamDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, teamDir, map[string]string{}, "review")).To(Succeed())
			team := testutil.FileURL(teamDir)
			ex, err := a.ExpandBundle(ctx, config.Bundle{Name: "mine", Source: team, RepoBundle: "go"}, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(ex.Bundle.Skills).To(Equal([]config.BundleSkill{{Name: "review", URL: u2, Path: "skills/review"}}), "the other repository's review stays")
			Expect(ex.Excluded).To(HaveLen(1))
			Expect(ex.Excluded[0].Skill.URL).To(Equal(team))
			Expect(ex.Unmatched).To(BeEmpty())
		})

		It("refuses local parents in bundles fetched from elsewhere", func() {
			co := &source.Checkout{URL: "https://example.com/bundles", Dir: teamDir}
			Expect(testutil.WriteFiles(teamDir, map[string]string{".bundle.yaml": "extends: ['" + absDir + "#x']\n"})).To(Succeed())
			_, err := app.ReadBundleFile(co, "")
			Expect(err).To(MatchError(ContainSubstring("refusing local source")))
			Expect(testutil.WriteFiles(teamDir, map[string]string{".bundle.yaml": "extends: [owner/repo#x]\nexclude: [{name: a, url: owner/skills}]\n"})).To(Succeed())
			f, err := app.ReadBundleFile(co, "")
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Bundles[0].Extends).To(Equal([]config.BundleRef{{Source: "https://github.com/owner/repo", Bundle: "x"}}))
			Expect(f.Bundles[0].Exclude).To(Equal([]config.BundleExclude{{Name: "a", URL: "https://github.com/owner/skills"}}))
		})

		It("checks the parents and exclusions of a bundle repository", func() {
			dir := filepath.Join(base, "plain")
			Expect(testutil.WriteFiles(dir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: base, skills: [{name: alpha, url: ../one, path: skills/alpha}]}\n" +
					"  - {name: go, extends: [base], exclude: [alpha, zeta]}\n" +
					"  - {name: broken, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n",
			})).To(Succeed())
			d, err := app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())
			_, problems, err := a.CheckBundleDir(ctx, d, false)
			Expect(err).NotTo(HaveOccurred())
			var msgs []string
			for _, p := range problems {
				msgs = append(msgs, p.Error())
			}
			Expect(msgs).To(ContainElement("bundle go: excludes zeta, which it does not inherit"))
			Expect(msgs).To(ContainElement(ContainSubstring("bundle broken: broken extends")))

			_, problems, err = a.CheckBundleDir(ctx, d, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(problems).To(BeEmpty(), "offline, other repositories are not read")
			Expect(os.RemoveAll(dir)).To(Succeed())
		})

		It("fetches each repository once to check bundles that share parents", func() {
			team, web := testutil.FileURL(teamDir), testutil.FileURL(webDir)
			dir := filepath.Join(base, "plain")
			Expect(testutil.WriteFiles(dir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: a, extends: ['" + team + "#go']}\n" +
					"  - {name: b, extends: ['" + team + "#go'], exclude: [alpha]}\n" +
					"  - name: c\n    extends: ['" + team + "#base', '" + web + "#web']\n" +
					"    skills: [{name: ours, url: " + team + ", path: skills/ours}]\n",
			})).To(Succeed())
			d, err := app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())
			problems, fetched, err := a.CheckBundleDirFetches(ctx, d, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(problems).To(BeEmpty())
			Expect(fetched).To(Equal(2), "team and web, once each")

			Expect(testutil.WriteFiles(dir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: a, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n" +
					"  - {name: b, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n",
			})).To(Succeed())
			problems, fetched, err = a.CheckBundleDirFetches(ctx, d, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(problems).To(HaveLen(2), "the failure is reported for each bundle")
			Expect(problems[0].Error()).To(HavePrefix("bundle a: a extends"))
			Expect(problems[1].Error()).To(HavePrefix("bundle b: b extends"))
			Expect(fetched).To(Equal(1), "a failed fetch is not tried again")
		})
	})
})
