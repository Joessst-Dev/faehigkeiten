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
		application        *app.App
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
		oneURL, otherURL := testutil.FileURL(one), testutil.FileURL(other)
		alpha = config.BundleSkill{Name: "alpha", URL: oneURL, Path: "skills/alpha"}
		beta = config.BundleSkill{Name: "beta", URL: oneURL, Path: "skills/beta"}
		gamma = config.BundleSkill{Name: "gamma", URL: otherURL, Path: "gamma"}
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	put := func(bundle config.Bundle) {
		GinkgoHelper()
		Expect(application.Config.PutBundle(bundle)).To(Succeed())
	}
	names := func(items []app.BundleItem) []string {
		var described []string
		for _, item := range items {
			description := item.Entry.Name + "<" + item.From
			if item.Excluded {
				description += " excluded"
			}
			Expect(item.Err).NotTo(HaveOccurred(), item.Entry.Name)
			described = append(described, description)
		}
		return described
	}

	Describe("a bundle extending saved bundles", func() {
		var (
			bundle config.Bundle
			pinned config.BundleSkill
		)

		BeforeEach(func() {
			put(config.Bundle{Name: "base", Skills: []config.BundleSkill{alpha, gamma}})
			put(config.Bundle{Name: "mid", Skills: []config.BundleSkill{beta}})
			pinned = alpha
			pinned.Version = "1.0.0"
			bundle = config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "base"}, {Bundle: "mid"}},
				Exclude: []config.BundleExclude{{Name: "gamma"}, {Name: "zeta"}}, Skills: []config.BundleSkill{pinned}}
			put(bundle)
		})

		It("merges the skills of saved parents in order, with exclusions and overrides", func() {
			// when
			expanded, err := application.ExpandBundle(ctx, bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(expanded.Bundle.Skills).To(Equal([]config.BundleSkill{beta, pinned}))
			Expect(expanded.From).To(Equal([]string{"mid", ""}))
			Expect(expanded.Excluded).To(Equal([]app.ExpandedSkill{{Skill: gamma, From: "base"}}))
			Expect(expanded.Unmatched).To(Equal([]config.BundleExclude{{Name: "zeta"}}))
		})

		It("loads the inherited and own skills, then the excluded ones", func() {
			// when
			loaded, err := application.LoadBundle(ctx, bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Bundle.Skills).To(Equal([]config.BundleSkill{beta, pinned}))
			Expect(names(loaded.Items)).To(Equal([]string{"beta<mid", "alpha<", "gamma<base excluded"}))
			Expect(loaded.Items[1].Selector()).To(Equal(app.Selector{Version: "1.0.0"}), "its own version wins")
		})
	})

	It("lets a later parent win and collapses diamonds", func() {
		// given
		pinned := alpha
		pinned.Version = "1.0.0"
		put(config.Bundle{Name: "core", Skills: []config.BundleSkill{alpha, beta}})
		put(config.Bundle{Name: "b", Extends: []config.BundleRef{{Bundle: "core"}}, Skills: []config.BundleSkill{pinned}})
		put(config.Bundle{Name: "c", Extends: []config.BundleRef{{Bundle: "core"}}})

		// when
		expanded, err := application.ExpandBundle(ctx, config.Bundle{Name: "top", Extends: []config.BundleRef{{Bundle: "b"}, {Bundle: "c"}}}, false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(expanded.Bundle.Skills).To(Equal([]config.BundleSkill{beta, alpha}), "c replaces the pinned alpha of b")
		Expect(expanded.From).To(Equal([]string{"core", "core"}))
	})

	It("keys fetched remote sources ignoring case", func() {
		// when
		shorthand, url := app.SourceKeyOf("Owner/Repo"), app.SourceKeyOf("https://github.com/owner/repo")

		// then
		Expect(shorthand).To(Equal(url))
	})

	It("keys fetched paths on this machine with their case", func() {
		// when
		lower, upper := app.SourceKeyOf(one), app.SourceKeyOf(filepath.Join(base, "ONE"))

		// then
		Expect(lower).NotTo(Equal(upper), "paths may differ in case")
	})

	It("reports missing parents", func() {
		// given
		put(config.Bundle{Name: "mid", Extends: []config.BundleRef{{Bundle: "nope"}}})

		// when
		_, err := application.LoadBundle(ctx, config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "mid"}}}, false)

		// then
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
			// given
			linked := config.Bundle{Name: "mine", Source: testutil.FileURL(teamDir), RepoBundle: "go"}

			// when
			loaded, err := application.LoadBundle(ctx, linked, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Bundle.Name).To(Equal("mine"))
			web := source.DisplayName(testutil.FileURL(webDir)) + "#web"
			Expect(names(loaded.Items)).To(Equal([]string{"ours<base", "site<" + web, "alpha<", "gamma<" + web + " excluded"}))
			Expect(loaded.Items[0].Checkout.URL).To(Equal(testutil.FileURL(teamDir)), "skills of a repository come from its checkout")
			Expect(loaded.Items[1].Checkout.URL).To(Equal(testutil.FileURL(webDir)))
		})

		It("expands saved bundles that extend linked bundles and repositories", func() {
			// given
			put(config.Bundle{Name: "team", Source: testutil.FileURL(teamDir), RepoBundle: "base"})
			bundle := config.Bundle{Name: "go", Extends: []config.BundleRef{{Bundle: "team"}, {Source: testutil.FileURL(webDir), Bundle: "web"}},
				Exclude: []config.BundleExclude{{Name: "site"}}}

			// when
			loaded, err := application.LoadBundle(ctx, bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			web := source.DisplayName(testutil.FileURL(webDir)) + "#web"
			Expect(names(loaded.Items)).To(Equal([]string{"ours<team", "gamma<" + web, "site<" + web + " excluded"}))
		})

		It("finds bundles of several repositories that extend each other", func() {
			// given
			Expect(testutil.WriteFiles(webDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: web, extends: ['" + testutil.FileURL(teamDir) + "#go']}\n  - {name: other}\n",
			})).To(Succeed())
			repo, err := git.PlainOpen(webDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, webDir, map[string]string{}, "cycle")).To(Succeed())

			// when
			_, err = application.ExpandBundle(ctx, config.Bundle{Name: "x", Extends: []config.BundleRef{{Source: testutil.FileURL(teamDir), Bundle: "go"}}}, false)

			// then
			Expect(err).To(MatchError(config.ErrBundleCycle))
		})

		It("reads an exclusion by path without a url as a skill of the same repository", func() {
			// given
			otherURL := testutil.FileURL(other)
			Expect(testutil.WriteFiles(teamDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: base, skills: [{name: review, path: skills/review}, {name: review, url: " + otherURL + ", path: skills/review}]}\n" +
					"  - {name: go, extends: [base], exclude: [{name: review, path: skills/review}]}\n",
			})).To(Succeed())
			repo, err := git.PlainOpen(teamDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, teamDir, map[string]string{}, "review")).To(Succeed())
			team := testutil.FileURL(teamDir)

			// when
			expanded, err := application.ExpandBundle(ctx, config.Bundle{Name: "mine", Source: team, RepoBundle: "go"}, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(expanded.Bundle.Skills).To(Equal([]config.BundleSkill{{Name: "review", URL: otherURL, Path: "skills/review"}}), "the other repository's review stays")
			Expect(expanded.Excluded).To(HaveLen(1))
			Expect(expanded.Excluded[0].Skill.URL).To(Equal(team))
			Expect(expanded.Unmatched).To(BeEmpty())
		})

		It("refuses local parents in bundles fetched from elsewhere", func() {
			// given
			checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: teamDir}
			Expect(testutil.WriteFiles(teamDir, map[string]string{".bundle.yaml": "extends: ['" + absoluteDir + "#x']\n"})).To(Succeed())

			// when
			_, err := app.ReadBundleFile(checkout, "")

			// then
			Expect(err).To(MatchError(ContainSubstring("refusing local source")))
		})

		It("normalizes remote parents and exclusions in bundles fetched from elsewhere", func() {
			// given
			checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: teamDir}
			Expect(testutil.WriteFiles(teamDir, map[string]string{".bundle.yaml": "extends: [owner/repo#x]\nexclude: [{name: a, url: owner/skills}]\n"})).To(Succeed())

			// when
			file, err := app.ReadBundleFile(checkout, "")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(file.Bundles[0].Extends).To(Equal([]config.BundleRef{{Source: "https://github.com/owner/repo", Bundle: "x"}}))
			Expect(file.Bundles[0].Exclude).To(Equal([]config.BundleExclude{{Name: "a", URL: "https://github.com/owner/skills"}}))
		})

		Context("checking a bundle directory", func() {
			var bundleDir *app.BundleDir

			BeforeEach(func() {
				dir := filepath.Join(base, "plain")
				Expect(testutil.WriteFiles(dir, map[string]string{
					".bundle.yaml": "bundles:\n" +
						"  - {name: base, skills: [{name: alpha, url: ../one, path: skills/alpha}]}\n" +
						"  - {name: go, extends: [base], exclude: [alpha, zeta]}\n" +
						"  - {name: broken, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n",
				})).To(Succeed())
				DeferCleanup(func() { Expect(os.RemoveAll(dir)).To(Succeed()) })
				var err error
				bundleDir, err = app.OpenBundleDir(dir)
				Expect(err).NotTo(HaveOccurred())
			})

			It("checks the parents and exclusions of its bundles", func() {
				// when
				check, err := application.CheckBundleDir(ctx, bundleDir, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				var messages []string
				for _, problem := range check.Problems {
					messages = append(messages, problem.Error())
				}
				Expect(messages).To(ContainElement("bundle go: excludes zeta, which it does not inherit"))
				Expect(messages).To(ContainElement(ContainSubstring("bundle broken: broken extends")))
			})

			It("reads no other repositories offline", func() {
				// when
				check, err := application.CheckBundleDir(ctx, bundleDir, true)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(check.Problems).To(BeEmpty(), "offline, other repositories are not read")
			})
		})

		It("fetches each repository once to check bundles that share parents", func() {
			// given
			team, web := testutil.FileURL(teamDir), testutil.FileURL(webDir)
			dir := filepath.Join(base, "plain")
			Expect(testutil.WriteFiles(dir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: a, extends: ['" + team + "#go']}\n" +
					"  - {name: b, extends: ['" + team + "#go'], exclude: [alpha]}\n" +
					"  - name: c\n    extends: ['" + team + "#base', '" + web + "#web']\n" +
					"    skills: [{name: ours, url: " + team + ", path: skills/ours}]\n",
			})).To(Succeed())
			bundleDir, err := app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())

			// when
			check, err := application.CheckBundleDirFetches(ctx, bundleDir, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(check.Problems).To(BeEmpty())
			Expect(check.Fetched).To(Equal(2), "team and web, once each")
		})

		It("does not try a failed fetch again for each bundle", func() {
			// given
			dir := filepath.Join(base, "plain")
			Expect(testutil.WriteFiles(dir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: a, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n" +
					"  - {name: b, extends: ['" + testutil.FileURL(filepath.Join(base, "nope")) + "']}\n",
			})).To(Succeed())
			bundleDir, err := app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())

			// when
			check, err := application.CheckBundleDirFetches(ctx, bundleDir, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(check.Problems).To(HaveLen(2), "the failure is reported for each bundle")
			Expect(check.Problems[0].Error()).To(HavePrefix("bundle a: a extends"))
			Expect(check.Problems[1].Error()).To(HavePrefix("bundle b: b extends"))
			Expect(check.Fetched).To(Equal(1), "a failed fetch is not tried again")
		})
	})
})
