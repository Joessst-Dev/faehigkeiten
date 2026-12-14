package app_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-git/go-git/v5"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

// absDir is an absolute path on every platform; entries of a table cannot
// use the directories made before each spec.
var absDir, _ = filepath.Abs(filepath.Join(string(filepath.Separator), "abs", "x"))

var _ = Describe("Bundles", func() {
	var (
		a          *app.App
		one, other string
	)

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		one, other = filepath.Join(base, "one"), filepath.Join(base, "other")
		_, err := testutil.InitRepo(one, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "A", "1.0.0"),
			"moved/beta/SKILL.md":   testutil.SkillMD("beta", "B", ""),
		})
		Expect(err).NotTo(HaveOccurred())
		_, err = testutil.InitRepo(other, map[string]string{"gamma/SKILL.md": testutil.SkillMD("gamma", "G", "")})
		Expect(err).NotTo(HaveOccurred())
		a, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	It("loads the skills of a bundle from every source, each once", func() {
		u1, u2 := testutil.FileURL(one), testutil.FileURL(other)
		b := config.Bundle{Name: "b", Skills: []config.BundleSkill{
			{Name: "alpha", URL: u1, Path: "skills/alpha", Version: "1.0.0"},
			{Name: "gamma", URL: u2, Path: "gamma"},
			{Name: "beta", URL: u1, Path: "skills/beta"},
			{Name: "missing", URL: u1, Path: "skills/missing"},
			{Name: "gone", URL: testutil.FileURL(filepath.Join(one, "nope")), Path: "x"},
		}}
		got, items, err := a.LoadBundle(context.Background(), b, false)
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(b))
		Expect(items).To(HaveLen(5))
		Expect(items[0].Err).NotTo(HaveOccurred())
		Expect(items[0].Skill.Name).To(Equal("alpha"))
		Expect(items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))
		Expect(items[1].Skill.Name).To(Equal("gamma"))
		Expect(items[2].Err).NotTo(HaveOccurred())
		Expect(items[2].Skill.Path).To(Equal("moved/beta"), "a moved skill is found by its name")
		Expect(items[2].Checkout).To(BeIdenticalTo(items[0].Checkout), "a source is fetched once")
		Expect(items[3].Err).To(MatchError(ContainSubstring("skill missing not found")))
		Expect(items[4].Err).To(HaveOccurred())
		Expect(items[4].Checkout).To(BeNil())
	})

	Describe("bundle repositories", func() {
		var bundleDir string
		var repo *git.Repository

		BeforeEach(func() {
			bundleDir = filepath.Join(filepath.Dir(one), "my-bundle")
			var err error
			repo, err = testutil.InitRepo(bundleDir, map[string]string{
				".bundle.yaml": "description: Team skills\nskills:\n" +
					"  - {name: ours, path: skills/ours}\n" +
					"  - {name: gamma, source: " + testutil.FileURL(other) + ", path: gamma}\n",
				"skills/ours/SKILL.md": testutil.SkillMD("ours", "Ours", "1.0.0"),
			})
			Expect(err).NotTo(HaveOccurred())
		})

		// link reads the bundle repository src and links its bundle pick (or
		// its only one) under name, returning the skills the file lists.
		link := func(src, pick, name string) (config.Bundle, []config.BundleSkill, error) {
			r, err := a.ReadBundleRepo(context.Background(), src, "", true)
			if err != nil {
				return config.Bundle{}, nil, err
			}
			fb, err := r.Bundle(pick)
			if err != nil {
				return config.Bundle{}, nil, err
			}
			b, err := r.Link(fb, name)
			return b, fb.Skills, err
		}

		It("links a bundle to a repository and loads the skills of its bundle file", func() {
			u := testutil.FileURL(bundleDir) // cloned into the cache, unlike a local directory
			b, skills, err := link(u, "", "")
			Expect(err).NotTo(HaveOccurred())
			Expect(b).To(Equal(config.Bundle{Name: "my-bundle", Source: u}), "named after the repository")
			Expect(skills).To(Equal([]config.BundleSkill{
				{Name: "ours", URL: u, Path: "skills/ours"},
				{Name: "gamma", URL: testutil.FileURL(other), Path: "gamma"},
			}))

			got, items, err := a.LoadBundle(context.Background(), b, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Description).To(Equal("Team skills"))
			Expect(got.Skills).To(Equal(skills))
			Expect(items).To(HaveLen(2))
			Expect(items[0].Err).NotTo(HaveOccurred())
			Expect(items[0].Skill.Name).To(Equal("ours"))
			Expect(items[0].Checkout.URL).To(Equal(u))
			Expect(items[1].Skill.Name).To(Equal("gamma"))

			By("reading changes of the bundle file on refresh")
			Expect(testutil.Commit(repo, bundleDir, map[string]string{
				".bundle.yaml": "name: team\nskills:\n  - {name: ours, path: skills/ours, version: 1.0.0}\n",
			}, "pin")).To(Succeed())
			b.Description = "Mine"
			got, items, err = a.LoadBundle(context.Background(), b, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Name).To(Equal("my-bundle"), "the local name is kept")
			Expect(got.Description).To(Equal("Mine"), "a local description wins")
			Expect(items).To(HaveLen(1))
			Expect(items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))

			b, _, err = link(u, "", "")
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Name).To(Equal("team"), "the name of the bundle file")
			b, _, err = link(u, "", "other")
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Name).To(Equal("other"))
		})

		It("resolves relative sources in bundle directories", func() {
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "skills:\n  - {name: gamma, url: ../other, path: gamma}\n",
			})).To(Succeed())
			_, skills, err := link(bundleDir, "", "")
			Expect(err).NotTo(HaveOccurred())
			Expect(skills[0].URL).To(Equal(other))

			Expect(testutil.Commit(repo, bundleDir, map[string]string{}, "relative")).To(Succeed())
			_, _, err = link(testutil.FileURL(bundleDir), "", "")
			Expect(err).To(MatchError(ContainSubstring("only works in a bundle directory")))
		})

		It("allows file URLs in any case in bundle directories", func() {
			upper := "FILE" + strings.TrimPrefix(testutil.FileURL(other), "file")
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "skills:\n  - {name: g, url: '" + upper + "', path: gamma}\n",
			})).To(Succeed())
			_, skills, err := link(bundleDir, "", "")
			Expect(err).NotTo(HaveOccurred())
			Expect(skills[0].URL).To(Equal(upper))
		})

		It("never resolves skill sources against the working directory", func() {
			GinkgoT().Chdir(filepath.Dir(one)) // has the directories one and other
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml":     "skills:\n  - {name: t, url: tools, path: t}\n  - {name: o, url: x/other, path: o}\n",
				"tools/t/SKILL.md": testutil.SkillMD("t", "T", ""),
			})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(filepath.Dir(one), "x", "other"), 0o755)).To(Succeed())
			_, skills, err := link(bundleDir, "", "")
			Expect(err).NotTo(HaveOccurred())
			Expect(skills[0].URL).To(Equal(filepath.Join(bundleDir, "tools")), "relative to the bundle directory")
			Expect(skills[1].URL).To(Equal("https://github.com/x/other"), "not the directory x/other of the working directory")
		})

		DescribeTable("refuses local sources in bundles fetched from elsewhere",
			func(url, msg string) {
				co := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
				Expect(testutil.WriteFiles(bundleDir, map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: '" + url + "', path: p}\n"})).To(Succeed())
				_, err := app.ReadBundleFile(co, "")
				Expect(err).To(MatchError(ContainSubstring(msg)))
			},
			Entry("an absolute path", absDir, "refusing local source"),
			Entry("a file URL", testutil.FileURL(absDir), "refusing local source"),
			Entry("a file URL in capitals", "FILE:///home/me/repo", "refusing local source"),
			Entry("another scheme", "ftp://example.com/repo", "use owner/repo, https:// or ssh"),
			Entry("git@ without a host and colon", "git@foo/bar", "write it as git@host:path"),
			Entry("git@ with a slash before the colon", "git@foo/bar:x", "write it as git@host:path"),
			Entry("a relative path", "./other", "only works in a bundle directory"),
		)

		It("names the rejected source of a parent bundle", func() {
			// given
			co := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: go, extends: ['ftp://example.com/team/parent#x']}\n",
			})).To(Succeed())

			// when
			_, err := app.ReadBundleFile(co, "")

			// then
			Expect(err).To(MatchError(ContainSubstring("bundle go extends team/parent#x: ")))
			Expect(err).To(MatchError(ContainSubstring("use owner/repo, https:// or ssh")))
		})

		It("names the rejected source of an exclusion by path", func() {
			// given
			co := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: go, exclude: [{url: 'ftp://example.com/team/x', path: p}]}\n",
			})).To(Succeed())

			// when
			_, err := app.ReadBundleFile(co, "")

			// then
			Expect(err).To(MatchError(ContainSubstring("bundle go excludes at p from team/x: ")))
			Expect(err).To(MatchError(ContainSubstring("use owner/repo, https:// or ssh")))
		})

		It("allows remote sources in bundles fetched from elsewhere", func() {
			co := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: owner/repo, path: p}\n  - {name: z, url: 'git@example.com:team/skills.git', path: r}\n  - {name: y, path: q}\n"})).To(Succeed())
			f, err := app.ReadBundleFile(co, "v1")
			Expect(err).NotTo(HaveOccurred())
			Expect(f.Bundles[0].Skills).To(Equal([]config.BundleSkill{
				{Name: "x", URL: "https://github.com/owner/repo", Path: "p"},
				{Name: "z", URL: "git@example.com:team/skills.git", Path: "r"},
				{Name: "y", URL: co.URL, Ref: "v1", Path: "q"},
			}))
		})

		It("tells mistyped file paths from sources", func() {
			GinkgoT().Chdir(filepath.Dir(one))
			Expect(app.CheckImportPath("one/skills/team")).To(MatchError(ContainSubstring("does not exist")), "its directory exists")
			Expect(app.CheckImportPath("exports/team.yaml")).To(MatchError(ContainSubstring("does not exist")))
			Expect(app.CheckImportPath("owner/repo")).To(Succeed())
			Expect(app.CheckImportPath("one/bundles")).To(Succeed(), "owner/repo, even with a directory one")
			Expect(app.CheckImportPath("one/bundles.yaml")).To(MatchError(ContainSubstring("does not exist")))
			Expect(app.CheckImportPath("one")).To(Succeed(), "it exists")
			Expect(app.CheckImportPath(bundleDir+"#go")).To(Succeed(), "a bundle of a repository that exists")
			Expect(app.CheckImportPath("https://github.com/owner/repo")).To(Succeed())
		})

		DescribeTable("rejects repositories without exactly one valid bundle file",
			func(files map[string]string, msg string) {
				Expect(os.Remove(filepath.Join(bundleDir, ".bundle.yaml"))).To(Succeed())
				Expect(testutil.WriteFiles(bundleDir, files)).To(Succeed())
				_, _, err := link(bundleDir, "", "")
				Expect(err).To(MatchError(ContainSubstring(msg)))
				_, _, err = a.LoadBundle(context.Background(), config.Bundle{Name: "b", Source: bundleDir}, false)
				Expect(err).To(MatchError(ContainSubstring(msg)))
			},
			Entry("none", map[string]string{}, "is not a bundle repository"),
			Entry("two", map[string]string{".bundle.yml": "skills: []", ".bundle.json": `{"skills": []}`}, "several bundle files (.bundle.yml, .bundle.json)"),
			Entry("invalid", map[string]string{".bundle.json": `{"skills": [{"path": "x"}]}`}, ".bundle.json of my-bundle: skill 1 has no name"),
			Entry("bad source", map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: 'http://example.com/x'}"}, "skill x: refusing insecure source"),
		)

		It("reads several bundles from one bundle file", func() {
			Expect(testutil.Commit(repo, bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: go, description: Go, skills: [{name: ours, path: skills/ours}]}\n" +
					"  - {name: web, skills: [{name: ours, path: skills/ours, version: 1.0.0}, {name: gamma, url: " + testutil.FileURL(other) + ", path: gamma}]}\n",
			}, "several")).To(Succeed())
			u := testutil.FileURL(bundleDir)
			r, err := a.ReadBundleRepo(context.Background(), u, "", true)
			Expect(err).NotTo(HaveOccurred())
			Expect(r.File.Names()).To(Equal([]string{"go", "web"}))
			_, err = r.Bundle("")
			Expect(err).To(MatchError(ContainSubstring("defines several bundles (go, web): name one as " + u + "#<bundle>")))
			_, err = r.Bundle("rust")
			Expect(err).To(MatchError(ContainSubstring("defines no bundle rust (it has go, web)")))

			fb, err := r.Bundle("WEB")
			Expect(err).NotTo(HaveOccurred())
			b, err := r.Link(fb, "frontend")
			Expect(err).NotTo(HaveOccurred())
			Expect(b).To(Equal(config.Bundle{Name: "frontend", Source: u, RepoBundle: "web"}))
			Expect(app.LinkedFrom(b)).To(Equal(source.DisplayName(u) + "#web"))

			got, items, err := a.LoadBundle(context.Background(), b, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Name).To(Equal("frontend"))
			Expect(items).To(HaveLen(2))
			Expect(items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))
			Expect(items[1].Skill.Name).To(Equal("gamma"))

			By("naming the bundle of a repository given directly")
			got, err = a.ResolveBundle(context.Background(), config.Bundle{Source: u, RepoBundle: "go"}, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(got.Name).To(Equal("go"))
			Expect(got.Description).To(Equal("Go"))
			_, err = a.ResolveBundle(context.Background(), config.Bundle{Name: "old", Source: u}, false)
			Expect(err).To(MatchError(ContainSubstring("defines several bundles")))
		})

		It("splits repo#bundle", func() {
			split := func(arg string) []string {
				repo, b := app.SplitBundleSource(arg)
				return []string{repo, b}
			}
			Expect(split("my-org/bundles#go")).To(Equal([]string{"my-org/bundles", "go"}))
			Expect(split("my-org/bundles")).To(Equal([]string{"my-org/bundles", ""}))
			Expect(split("my-org/bundles#bad name")).To(Equal([]string{"my-org/bundles#bad name", ""}))
			dir := filepath.Join(GinkgoT().TempDir(), "odd#dir")
			Expect(os.MkdirAll(dir, 0o755)).To(Succeed())
			Expect(split(dir)).To(Equal([]string{dir, ""}), "an existing path is kept")
			Expect(app.IsBundleSource("my-org/bundles#go")).To(BeTrue())
		})

		It("tells bundle repositories from bundle names", func() {
			Expect(app.IsBundleSource("owner/repo")).To(BeTrue())
			Expect(app.IsBundleSource("https://example.com/x.git")).To(BeTrue())
			Expect(app.IsBundleSource(bundleDir)).To(BeTrue())
			Expect(app.IsBundleSource("go-starter")).To(BeFalse())
			GinkgoT().Chdir(filepath.Dir(bundleDir))
			Expect(app.IsBundleSource("my-bundle")).To(BeTrue(), "a directory with a bundle file")
			Expect(app.IsBundleSource("one")).To(BeFalse(), "a directory without one")
		})
	})

	It("describes skills of a source and installed skills as bundle skills", func() {
		co := &source.Checkout{URL: "https://example.com/x", Ref: "main"}
		s := skill.Skill{Name: "pdf", Path: "skills/pdf"}
		Expect(app.NewBundleSkill(co, "", s, app.Latest)).To(Equal(config.BundleSkill{Name: "pdf", URL: co.URL, Path: "skills/pdf"}))
		Expect(app.NewBundleSkill(co, "dev", s, "1.0").Version).To(Equal("1.0"))

		skills, skipped := app.BundleSkillsFromInstalled([]lock.Entry{
			{Name: "pdf", Source: co.URL, Ref: "main", Path: "skills/pdf", Version: "1.0", Tracking: lock.TrackVersion},
			{Name: "old", Source: co.URL, Path: "skills/old", Version: "0.9", Pinned: true, Tracking: lock.TrackVersion},
			{Name: "mine", Tracking: lock.TrackNone},
		})
		Expect(skills).To(Equal([]config.BundleSkill{
			{Name: "pdf", URL: co.URL, Ref: "main", Path: "skills/pdf"},
			{Name: "old", URL: co.URL, Path: "skills/old", Version: "0.9"},
		}))
		Expect(skipped).To(Equal([]string{"mine"}))
	})

	It("refreshes the history once per source for pinned versions", func() {
		r := app.HistoryRefresher{}
		co := &source.Checkout{URL: "u", Ref: "main"}
		Expect(r.Refresh(co, app.Selector{})).To(BeFalse())
		Expect(r.Refresh(co, app.Selector{Version: app.Latest})).To(BeFalse())
		Expect(r.Refresh(co, app.Selector{Version: "1", Commit: "abc"})).To(BeFalse())
		Expect(r.Refresh(co, app.Selector{Version: "1"})).To(BeTrue())
		Expect(r.Refresh(co, app.Selector{Version: "2"})).To(BeFalse())
		Expect(r.Refresh(&source.Checkout{URL: "u", Ref: "dev"}, app.Selector{Version: "1"})).To(BeTrue())
	})
})
