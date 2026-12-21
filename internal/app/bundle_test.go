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

// absoluteDir is an absolute path on every platform; entries of a table cannot
// use the directories made before each spec.
var absoluteDir, _ = filepath.Abs(filepath.Join(string(filepath.Separator), "abs", "x"))

// invalidBundleFiles are bundle repositories without exactly one valid bundle
// file, with the error they give.
var invalidBundleFiles = []TableEntry{
	Entry("none", map[string]string{}, "is not a bundle repository"),
	Entry("two", map[string]string{".bundle.yml": "skills: []", ".bundle.json": `{"skills": []}`}, "several bundle files (.bundle.yml, .bundle.json)"),
	Entry("invalid", map[string]string{".bundle.json": `{"skills": [{"path": "x"}]}`}, ".bundle.json of my-bundle: skill 1 has no name"),
	Entry("bad source", map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: 'http://example.com/x'}"}, "skill x: refusing insecure source"),
}

var _ = Describe("Bundles", func() {
	var (
		application *app.App
		one, other  string
	)

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		one, other = filepath.Join(base, "one"), filepath.Join(base, "other")
		_, err := testutil.InitRepo(one, map[string]string{
			"skills/alpha/SKILL.md":  testutil.SkillMD("alpha", "A", "1.0.0"),
			"moved/beta/SKILL.md":    testutil.SkillMD("beta", "B", ""),
			"skills/broken/SKILL.md": "---\nname: [unclosed\n---\n",
		})
		Expect(err).NotTo(HaveOccurred())
		_, err = testutil.InitRepo(other, map[string]string{"gamma/SKILL.md": testutil.SkillMD("gamma", "G", "")})
		Expect(err).NotTo(HaveOccurred())
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("loading a bundle with skills of several sources", func() {
		var bundle config.Bundle

		BeforeEach(func() {
			oneURL, otherURL := testutil.FileURL(one), testutil.FileURL(other)
			bundle = config.Bundle{Name: "b", Skills: []config.BundleSkill{
				{Name: "alpha", URL: oneURL, Path: "skills/alpha", Version: "1.0.0"},
				{Name: "gamma", URL: otherURL, Path: "gamma"},
				{Name: "beta", URL: oneURL, Path: "skills/beta"},
				{Name: "missing", URL: oneURL, Path: "skills/missing"},
				{Name: "gone", URL: testutil.FileURL(filepath.Join(one, "nope")), Path: "x"},
			}}
		})

		It("finds the skills of every source by their path", func() {
			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Bundle).To(Equal(bundle))
			Expect(loaded.Items).To(HaveLen(5))
			Expect(loaded.Items[0].Err).NotTo(HaveOccurred())
			Expect(loaded.Items[0].Skill.Name).To(Equal("alpha"))
			Expect(loaded.Items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))
			Expect(loaded.Items[1].Skill.Name).To(Equal("gamma"))
		})

		It("finds a moved skill by its name", func() {
			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Items[2].Err).NotTo(HaveOccurred())
			Expect(loaded.Items[2].Skill.Path).To(Equal("moved/beta"), "a moved skill is found by its name")
		})

		It("fetches each source once", func() {
			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Items[2].Checkout).To(BeIdenticalTo(loaded.Items[0].Checkout), "a source is fetched once")
		})

		It("reports skills missing from their source", func() {
			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Items[3].Err).To(MatchError(ContainSubstring("skill missing not found")))
		})

		It("reports sources that cannot be fetched", func() {
			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Items[4].Err).To(HaveOccurred())
			Expect(loaded.Items[4].Checkout).To(BeNil())
		})
	})

	Describe("loading a bundle with a skill whose SKILL.md cannot be parsed", func() {
		DescribeTable("reports the parse error",
			func(skillPath string) {
				// given
				bundle := config.Bundle{Name: "b", Skills: []config.BundleSkill{{Name: "broken", URL: testutil.FileURL(one), Path: skillPath}}}

				// when
				loaded, err := application.LoadBundle(context.Background(), bundle, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(loaded.Items).To(HaveLen(1))
				Expect(loaded.Items[0].Err).To(MatchError(ContainSubstring("skills/broken/SKILL.md in ")))
				Expect(loaded.Items[0].Err).To(MatchError(ContainSubstring("has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'")))
			},
			Entry("by its path", "skills/broken"),
			Entry("by its name when its path is stale", "skills/old"),
		)

		It("does not take another skill with its name for it", func() {
			// given
			repo, err := git.PlainOpen(one)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, one, map[string]string{"copies/broken/SKILL.md": testutil.SkillMD("broken", "A copy", "")}, "copy")).To(Succeed())
			bundle := config.Bundle{Name: "b", Skills: []config.BundleSkill{{Name: "broken", URL: testutil.FileURL(one), Path: "skills/broken"}}}

			// when
			loaded, err := application.LoadBundle(context.Background(), bundle, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(loaded.Items).To(HaveLen(1))
			Expect(loaded.Items[0].Err).To(MatchError(ContainSubstring("skills/broken/SKILL.md in ")))
		})

		It("reports it to adopt", func() {
			// when
			_, err := application.NewResolver().Upstream(context.Background(), one, "", "skills/broken", "broken")

			// then
			Expect(err).To(MatchError("skills/broken/SKILL.md in one has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
		})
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

		// linkedBundle is a linked bundle and the skills its bundle file lists.
		type linkedBundle struct {
			bundle config.Bundle
			skills []config.BundleSkill
		}

		// link reads the bundle repository sourceURL and links its bundle pick
		// (or its only one) under name, returning the skills the file lists.
		link := func(sourceURL, pick, name string) (linkedBundle, error) {
			bundleRepo, err := application.ReadBundleRepo(context.Background(), sourceURL, "", true)
			if err != nil {
				return linkedBundle{}, err
			}
			fileBundle, err := bundleRepo.Bundle(pick)
			if err != nil {
				return linkedBundle{}, err
			}
			linked, err := bundleRepo.Link(fileBundle, name)
			return linkedBundle{bundle: linked, skills: fileBundle.Skills}, err
		}

		Describe("a linked bundle", func() {
			var repoURL string

			BeforeEach(func() {
				repoURL = testutil.FileURL(bundleDir) // cloned into the cache, unlike a local directory
			})

			It("is named after the repository and lists the skills of its bundle file", func() {
				// when
				linked, err := link(repoURL, "", "")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(linked.bundle).To(Equal(config.Bundle{Name: "my-bundle", Source: repoURL}), "named after the repository")
				Expect(linked.skills).To(Equal([]config.BundleSkill{
					{Name: "ours", URL: repoURL, Path: "skills/ours"},
					{Name: "gamma", URL: testutil.FileURL(other), Path: "gamma"},
				}))
			})

			It("loads the skills of its bundle file", func() {
				// given
				linked, err := link(repoURL, "", "")
				Expect(err).NotTo(HaveOccurred())

				// when
				loaded, err := application.LoadBundle(context.Background(), linked.bundle, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(loaded.Bundle.Description).To(Equal("Team skills"))
				Expect(loaded.Bundle.Skills).To(Equal(linked.skills))
				Expect(loaded.Items).To(HaveLen(2))
				Expect(loaded.Items[0].Err).NotTo(HaveOccurred())
				Expect(loaded.Items[0].Skill.Name).To(Equal("ours"))
				Expect(loaded.Items[0].Checkout.URL).To(Equal(repoURL))
				Expect(loaded.Items[1].Skill.Name).To(Equal("gamma"))
			})

			It("reads changes of the bundle file on refresh", func() {
				// given
				linked, err := link(repoURL, "", "")
				Expect(err).NotTo(HaveOccurred())
				_, err = application.LoadBundle(context.Background(), linked.bundle, false)
				Expect(err).NotTo(HaveOccurred())
				Expect(testutil.Commit(repo, bundleDir, map[string]string{
					".bundle.yaml": "name: team\nskills:\n  - {name: ours, path: skills/ours, version: 1.0.0}\n",
				}, "pin")).To(Succeed())
				linked.bundle.Description = "Mine"

				// when
				loaded, err := application.LoadBundle(context.Background(), linked.bundle, true)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(loaded.Bundle.Name).To(Equal("my-bundle"), "the local name is kept")
				Expect(loaded.Bundle.Description).To(Equal("Mine"), "a local description wins")
				Expect(loaded.Items).To(HaveLen(1))
				Expect(loaded.Items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))
			})

			It("takes the name of the bundle file", func() {
				// given
				_, err := link(repoURL, "", "")
				Expect(err).NotTo(HaveOccurred())
				Expect(testutil.Commit(repo, bundleDir, map[string]string{
					".bundle.yaml": "name: team\nskills:\n  - {name: ours, path: skills/ours, version: 1.0.0}\n",
				}, "pin")).To(Succeed())

				// when
				linked, err := link(repoURL, "", "")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(linked.bundle.Name).To(Equal("team"), "the name of the bundle file")
			})

			It("takes the name it is given", func() {
				// when
				linked, err := link(repoURL, "", "other")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(linked.bundle.Name).To(Equal("other"))
			})
		})

		It("resolves relative sources in bundle directories", func() {
			// given
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "skills:\n  - {name: gamma, url: ../other, path: gamma}\n",
			})).To(Succeed())

			// when
			linked, err := link(bundleDir, "", "")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(linked.skills[0].URL).To(Equal(other))
		})

		It("refuses relative sources in git repositories", func() {
			// given
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "skills:\n  - {name: gamma, url: ../other, path: gamma}\n",
			})).To(Succeed())
			Expect(testutil.Commit(repo, bundleDir, map[string]string{}, "relative")).To(Succeed())

			// when
			_, err := link(testutil.FileURL(bundleDir), "", "")

			// then
			Expect(err).To(MatchError(ContainSubstring("only works in a bundle directory")))
		})

		It("allows file URLs in any case in bundle directories", func() {
			// given
			upper := "FILE" + strings.TrimPrefix(testutil.FileURL(other), "file")
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "skills:\n  - {name: g, url: '" + upper + "', path: gamma}\n",
			})).To(Succeed())

			// when
			linked, err := link(bundleDir, "", "")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(linked.skills[0].URL).To(Equal(upper))
		})

		It("never resolves skill sources against the working directory", func() {
			// given
			GinkgoT().Chdir(filepath.Dir(one)) // has the directories one and other
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml":     "skills:\n  - {name: t, url: tools, path: t}\n  - {name: o, url: x/other, path: o}\n",
				"tools/t/SKILL.md": testutil.SkillMD("t", "T", ""),
			})).To(Succeed())
			Expect(os.MkdirAll(filepath.Join(filepath.Dir(one), "x", "other"), 0o755)).To(Succeed())

			// when
			linked, err := link(bundleDir, "", "")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(linked.skills[0].URL).To(Equal(filepath.Join(bundleDir, "tools")), "relative to the bundle directory")
			Expect(linked.skills[1].URL).To(Equal("https://github.com/x/other"), "not the directory x/other of the working directory")
		})

		DescribeTable("refuses local sources in bundles fetched from elsewhere",
			func(url, message string) {
				// given
				checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
				Expect(testutil.WriteFiles(bundleDir, map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: '" + url + "', path: p}\n"})).To(Succeed())

				// when
				_, err := app.ReadBundleFile(checkout, "")

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			Entry("an absolute path", absoluteDir, "refusing local source"),
			Entry("a file URL", testutil.FileURL(absoluteDir), "refusing local source"),
			Entry("a file URL in capitals", "FILE:///home/me/repo", "refusing local source"),
			Entry("another scheme", "ftp://example.com/repo", "use owner/repo, https:// or ssh"),
			Entry("git@ without a host and colon", "git@foo/bar", "write it as git@host:path"),
			Entry("git@ with a slash before the colon", "git@foo/bar:x", "write it as git@host:path"),
			Entry("a relative path", "./other", "only works in a bundle directory"),
		)

		It("names the rejected source of a parent bundle", func() {
			// given
			checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: go, extends: ['ftp://example.com/team/parent#x']}\n",
			})).To(Succeed())

			// when
			_, err := app.ReadBundleFile(checkout, "")

			// then
			Expect(err).To(MatchError(ContainSubstring("bundle go extends team/parent#x: ")))
			Expect(err).To(MatchError(ContainSubstring("use owner/repo, https:// or ssh")))
		})

		It("names the rejected source of an exclusion by path", func() {
			// given
			checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n  - {name: go, exclude: [{url: 'ftp://example.com/team/x', path: p}]}\n",
			})).To(Succeed())

			// when
			_, err := app.ReadBundleFile(checkout, "")

			// then
			Expect(err).To(MatchError(ContainSubstring("bundle go excludes at p from team/x: ")))
			Expect(err).To(MatchError(ContainSubstring("use owner/repo, https:// or ssh")))
		})

		It("allows remote sources in bundles fetched from elsewhere", func() {
			// given
			checkout := &source.Checkout{URL: "https://example.com/bundles", Dir: bundleDir}
			Expect(testutil.WriteFiles(bundleDir, map[string]string{".bundle.yaml": "skills:\n  - {name: x, url: owner/repo, path: p}\n  - {name: z, url: 'git@example.com:team/skills.git', path: r}\n  - {name: y, path: q}\n"})).To(Succeed())

			// when
			file, err := app.ReadBundleFile(checkout, "v1")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(file.Bundles[0].Skills).To(Equal([]config.BundleSkill{
				{Name: "x", URL: "https://github.com/owner/repo", Path: "p"},
				{Name: "z", URL: "git@example.com:team/skills.git", Path: "r"},
				{Name: "y", URL: checkout.URL, Ref: "v1", Path: "q"},
			}))
		})

		DescribeTable("reports mistyped file paths",
			func(arg string) {
				// given
				GinkgoT().Chdir(filepath.Dir(one))

				// when
				err := app.CheckImportPath(arg)

				// then
				Expect(err).To(MatchError(ContainSubstring("does not exist")))
			},
			Entry("its directory exists", "one/skills/team"),
			Entry("a YAML file", "exports/team.yaml"),
			Entry("a YAML file in a directory one", "one/bundles.yaml"),
		)

		DescribeTable("accepts what may be a source",
			func(arg string) {
				// given
				GinkgoT().Chdir(filepath.Dir(one))

				// when
				err := app.CheckImportPath(arg)

				// then
				Expect(err).NotTo(HaveOccurred())
			},
			Entry("owner/repo", "owner/repo"),
			Entry("owner/repo, even with a directory one", "one/bundles"),
			Entry("a directory that exists", "one"),
			Entry("a URL", "https://github.com/owner/repo"),
		)

		It("accepts a bundle of a repository that exists", func() {
			// given
			GinkgoT().Chdir(filepath.Dir(one))

			// when
			err := app.CheckImportPath(bundleDir + "#go")

			// then
			Expect(err).NotTo(HaveOccurred(), "a bundle of a repository that exists")
		})

		DescribeTable("rejects repositories without exactly one valid bundle file when linking",
			func(files map[string]string, message string) {
				// given
				Expect(os.Remove(filepath.Join(bundleDir, ".bundle.yaml"))).To(Succeed())
				Expect(testutil.WriteFiles(bundleDir, files)).To(Succeed())

				// when
				_, err := link(bundleDir, "", "")

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			invalidBundleFiles,
		)

		DescribeTable("rejects repositories without exactly one valid bundle file when loading",
			func(files map[string]string, message string) {
				// given
				Expect(os.Remove(filepath.Join(bundleDir, ".bundle.yaml"))).To(Succeed())
				Expect(testutil.WriteFiles(bundleDir, files)).To(Succeed())

				// when
				_, err := application.LoadBundle(context.Background(), config.Bundle{Name: "b", Source: bundleDir}, false)

				// then
				Expect(err).To(MatchError(ContainSubstring(message)))
			},
			invalidBundleFiles,
		)

		Describe("a bundle file with several bundles", func() {
			var repoURL string

			BeforeEach(func() {
				Expect(testutil.Commit(repo, bundleDir, map[string]string{
					".bundle.yaml": "bundles:\n" +
						"  - {name: go, description: Go, skills: [{name: ours, path: skills/ours}]}\n" +
						"  - {name: web, skills: [{name: ours, path: skills/ours, version: 1.0.0}, {name: gamma, url: " + testutil.FileURL(other) + ", path: gamma}]}\n",
				}, "several")).To(Succeed())
				repoURL = testutil.FileURL(bundleDir)
			})

			readRepo := func() *app.BundleRepo {
				GinkgoHelper()
				bundleRepo, err := application.ReadBundleRepo(context.Background(), repoURL, "", true)
				Expect(err).NotTo(HaveOccurred())
				return bundleRepo
			}

			It("lists its bundles", func() {
				// when
				bundleRepo, err := application.ReadBundleRepo(context.Background(), repoURL, "", true)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(bundleRepo.File.Names()).To(Equal([]string{"go", "web"}))
			})

			It("asks to name one of them", func() {
				// given
				bundleRepo := readRepo()

				// when
				_, err := bundleRepo.Bundle("")

				// then
				Expect(err).To(MatchError(ContainSubstring("defines several bundles (go, web): name one as " + repoURL + "#<bundle>")))
			})

			It("reports bundles it does not define", func() {
				// given
				bundleRepo := readRepo()

				// when
				_, err := bundleRepo.Bundle("rust")

				// then
				Expect(err).To(MatchError(ContainSubstring("defines no bundle rust (it has go, web)")))
			})

			It("links one of them, named ignoring case", func() {
				// given
				bundleRepo := readRepo()
				fileBundle, err := bundleRepo.Bundle("WEB")
				Expect(err).NotTo(HaveOccurred())

				// when
				linked, err := bundleRepo.Link(fileBundle, "frontend")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(linked).To(Equal(config.Bundle{Name: "frontend", Source: repoURL, RepoBundle: "web"}))
			})

			It("describes where a linked bundle comes from", func() {
				// given
				linked := config.Bundle{Name: "frontend", Source: repoURL, RepoBundle: "web"}

				// when
				from := app.LinkedFrom(linked)

				// then
				Expect(from).To(Equal(source.DisplayName(repoURL) + "#web"))
			})

			It("loads the skills of a linked bundle", func() {
				// given
				linked := config.Bundle{Name: "frontend", Source: repoURL, RepoBundle: "web"}

				// when
				loaded, err := application.LoadBundle(context.Background(), linked, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(loaded.Bundle.Name).To(Equal("frontend"))
				Expect(loaded.Items).To(HaveLen(2))
				Expect(loaded.Items[0].Selector()).To(Equal(app.Selector{Version: "1.0.0"}))
				Expect(loaded.Items[1].Skill.Name).To(Equal("gamma"))
			})

			It("resolves the bundle named of a repository given directly", func() {
				// when
				got, err := application.ResolveBundle(context.Background(), config.Bundle{Source: repoURL, RepoBundle: "go"}, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(got.Name).To(Equal("go"))
				Expect(got.Description).To(Equal("Go"))
			})

			It("refuses to resolve a bundle that names none of them", func() {
				// when
				_, err := application.ResolveBundle(context.Background(), config.Bundle{Name: "old", Source: repoURL}, false)

				// then
				Expect(err).To(MatchError(ContainSubstring("defines several bundles")))
			})
		})

		DescribeTable("splits repo#bundle",
			func(arg, repoPart, bundlePart string) {
				// when
				gotRepo, gotBundle := app.SplitBundleSource(arg)

				// then
				Expect([]string{gotRepo, gotBundle}).To(Equal([]string{repoPart, bundlePart}))
			},
			Entry("with a bundle", "my-org/bundles#go", "my-org/bundles", "go"),
			Entry("without a bundle", "my-org/bundles", "my-org/bundles", ""),
			Entry("with an invalid bundle name", "my-org/bundles#bad name", "my-org/bundles#bad name", ""),
		)

		It("keeps an existing path with a # whole", func() {
			// given
			dir := filepath.Join(GinkgoT().TempDir(), "odd#dir")
			Expect(os.MkdirAll(dir, 0o755)).To(Succeed())

			// when
			gotRepo, gotBundle := app.SplitBundleSource(dir)

			// then
			Expect([]string{gotRepo, gotBundle}).To(Equal([]string{dir, ""}), "an existing path is kept")
		})

		DescribeTable("tells bundle repositories from bundle names",
			func(arg string, isSource bool) {
				// when
				got := app.IsBundleSource(arg)

				// then
				Expect(got).To(Equal(isSource))
			},
			Entry("a bundle of a repository", "my-org/bundles#go", true),
			Entry("owner/repo", "owner/repo", true),
			Entry("a git URL", "https://example.com/x.git", true),
			Entry("a bundle name", "go-starter", false),
		)

		It("takes a bundle directory for a bundle repository", func() {
			// when
			got := app.IsBundleSource(bundleDir)

			// then
			Expect(got).To(BeTrue())
		})

		It("takes a directory with a bundle file in the working directory for a bundle repository", func() {
			// given
			GinkgoT().Chdir(filepath.Dir(bundleDir))

			// when
			got := app.IsBundleSource("my-bundle")

			// then
			Expect(got).To(BeTrue(), "a directory with a bundle file")
		})

		It("takes a directory without a bundle file in the working directory for a bundle name", func() {
			// given
			GinkgoT().Chdir(filepath.Dir(bundleDir))

			// when
			got := app.IsBundleSource("one")

			// then
			Expect(got).To(BeFalse(), "a directory without one")
		})
	})

	Describe("bundle skills", func() {
		var checkout *source.Checkout

		BeforeEach(func() {
			checkout = &source.Checkout{URL: "https://example.com/x", Ref: "main"}
		})

		It("describes the newest version of a skill of a source without a version", func() {
			// given
			pdf := skill.Skill{Name: "pdf", Path: "skills/pdf"}

			// when
			bundleSkill := app.NewBundleSkill(checkout, "", pdf, app.Latest)

			// then
			Expect(bundleSkill).To(Equal(config.BundleSkill{Name: "pdf", URL: checkout.URL, Path: "skills/pdf"}))
		})

		It("describes a version of a skill of a source as pinned", func() {
			// given
			pdf := skill.Skill{Name: "pdf", Path: "skills/pdf"}

			// when
			bundleSkill := app.NewBundleSkill(checkout, "dev", pdf, "1.0")

			// then
			Expect(bundleSkill.Version).To(Equal("1.0"))
		})

		It("describes installed skills, leaving out local ones", func() {
			// given
			entries := []lock.Entry{
				{Name: "pdf", Source: checkout.URL, Ref: "main", Path: "skills/pdf", Version: "1.0", Tracking: lock.TrackVersion},
				{Name: "old", Source: checkout.URL, Path: "skills/old", Version: "0.9", Pinned: true, Tracking: lock.TrackVersion},
				{Name: "mine", Tracking: lock.TrackNone},
			}

			// when
			skills, skipped := app.BundleSkillsFromInstalled(entries)

			// then
			Expect(skills).To(Equal([]config.BundleSkill{
				{Name: "pdf", URL: checkout.URL, Ref: "main", Path: "skills/pdf"},
				{Name: "old", URL: checkout.URL, Path: "skills/old", Version: "0.9"},
			}))
			Expect(skipped).To(Equal([]string{"mine"}))
		})
	})

	Describe("HistoryRefresher", func() {
		var (
			refresher app.HistoryRefresher
			checkout  *source.Checkout
		)

		BeforeEach(func() {
			refresher = app.HistoryRefresher{}
			checkout = &source.Checkout{URL: "u", Ref: "main"}
		})

		DescribeTable("does not refresh the history without a version to look up",
			func(selector app.Selector) {
				// when
				refresh := refresher.Refresh(checkout, selector)

				// then
				Expect(refresh).To(BeFalse())
			},
			Entry("no version", app.Selector{}),
			Entry("the latest version", app.Selector{Version: app.Latest}),
			Entry("a version with a known commit", app.Selector{Version: "1", Commit: "abc"}),
		)

		It("refreshes the history for the first pinned version of a source", func() {
			// when
			refresh := refresher.Refresh(checkout, app.Selector{Version: "1"})

			// then
			Expect(refresh).To(BeTrue())
		})

		It("refreshes the history for a pinned version after selectors that need none", func() {
			// given
			Expect(refresher.Refresh(checkout, app.Selector{})).To(BeFalse())
			Expect(refresher.Refresh(checkout, app.Selector{Version: app.Latest})).To(BeFalse())
			Expect(refresher.Refresh(checkout, app.Selector{Version: "1", Commit: "abc"})).To(BeFalse())

			// when
			refresh := refresher.Refresh(checkout, app.Selector{Version: "1"})

			// then
			Expect(refresh).To(BeTrue())
		})

		It("refreshes the history of a source only once", func() {
			// given
			refresher.Refresh(checkout, app.Selector{Version: "1"})

			// when
			refresh := refresher.Refresh(checkout, app.Selector{Version: "2"})

			// then
			Expect(refresh).To(BeFalse())
		})

		It("refreshes the history of another ref of the source", func() {
			// given
			refresher.Refresh(checkout, app.Selector{Version: "1"})

			// when
			refresh := refresher.Refresh(&source.Checkout{URL: "u", Ref: "dev"}, app.Selector{Version: "1"})

			// then
			Expect(refresh).To(BeTrue())
		})
	})
})
