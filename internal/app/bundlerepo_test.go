package app_test

import (
	"context"
	"os"
	"path/filepath"

	"github.com/go-git/go-git/v5"
	gitconfig "github.com/go-git/go-git/v5/config"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Bundle directories", func() {
	var (
		application *app.App
		base, one   string
		ctx         = context.Background()
		problemsOf  = func(problems []app.Problem) []string {
			described := make([]string, len(problems))
			for i, problem := range problems {
				prefix := "error: "
				if problem.Warning {
					prefix = "warning: "
				}
				described[i] = prefix + problem.Error()
			}
			return described
		}
	)

	BeforeEach(func() {
		base = GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		one = filepath.Join(base, "one")
		_, err := testutil.InitRepo(one, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "A", "1.0.0"),
		})
		Expect(err).NotTo(HaveOccurred())
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("a plain directory", func() {
		var bundleDir *app.BundleDir

		BeforeEach(func() {
			var err error
			bundleDir, err = app.CreateBundleDir(filepath.Join(base, "team"), config.Bundle{Name: "team"})
			Expect(err).NotTo(HaveOccurred())
			Expect(bundleDir.Git).To(BeFalse())
		})

		It("writes other directories relative to it", func() {
			// when
			written, err := bundleDir.WriteSource(one)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(written).To(Equal("../one"))
		})

		It("writes directories inside it starting with ./", func() {
			// given
			Expect(os.MkdirAll(filepath.Join(bundleDir.Dir, "vendor", "x"), 0o755)).To(Succeed())

			// when
			written, err := bundleDir.WriteSource(filepath.Join(bundleDir.Dir, "vendor", "x"))

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(written).To(Equal("./vendor/x"))
		})

		It("writes GitHub repositories as owner/repo", func() {
			// when
			written, err := bundleDir.WriteSource("https://github.com/samber/cc-skills-golang")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(written).To(Equal("samber/cc-skills-golang"))
		})

		It("writes other git URLs as they are", func() {
			// when
			written, err := bundleDir.WriteSource("https://gitlab.com/a/b.git")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(written).To(Equal("https://gitlab.com/a/b.git"))
		})

		It("writes its own skills without a source", func() {
			// when
			skills, err := bundleDir.BundleSkills([]config.BundleSkill{{Name: "own", URL: bundleDir.Dir, Ref: "main", Path: "skills/own"}})

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(skills).To(Equal([]config.BundleSkill{{Name: "own", Path: "skills/own"}}))
		})

		It("scaffolds skills below skills/", func() {
			// when
			scaffolded, err := bundleDir.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(scaffolded).To(Equal(config.BundleSkill{Name: "our-conventions", Path: "skills/our-conventions"}))
		})

		It("writes the description and version 0.1.0 of scaffolded skills", func() {
			// given
			_, err := bundleDir.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")
			Expect(err).NotTo(HaveOccurred())

			// when
			found, err := bundleDir.Skills()

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(found.Skills).To(HaveLen(1))
			Expect(found.Skills[0].Description).To(Equal("How we write Go: services and tests"))
			Expect(found.Skills[0].Version).To(Equal("0.1.0"))
		})

		It("refuses to scaffold a skill that exists", func() {
			// given
			_, err := bundleDir.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")
			Expect(err).NotTo(HaveOccurred())

			// when
			_, err = bundleDir.ScaffoldSkill("", "our-conventions", "")

			// then
			Expect(err).To(MatchError(ContainSubstring("already exists")))
		})

		It("refuses to scaffold skills outside of it", func() {
			// when
			_, err := bundleDir.ScaffoldSkill("../x", "x", "")

			// then
			Expect(err).To(MatchError(ContainSubstring("must be a directory inside")))
		})

		It("refuses to scaffold skills with invalid names", func() {
			// when
			_, err := bundleDir.ScaffoldSkill("", "Bad", "")

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid skill name")))
		})

		It("warns about skills in no bundle", func() {
			// given
			_, err := bundleDir.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")
			Expect(err).NotTo(HaveOccurred())

			// when
			check, err := application.CheckBundleDir(ctx, bundleDir, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(check.Problems)).To(Equal([]string{"warning: our-conventions: skills/our-conventions is in no bundle"}))
		})

		Context("with skills whose SKILL.md is not valid YAML", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(bundleDir.Dir, map[string]string{
					"skills/colon/SKILL.md":    "---\nname: colon\ndescription: Use when wiring: install it.\n---\n",
					"skills/broken/SKILL.md":   "---\nname: [unclosed\n---\n",
					"skills/unlisted/SKILL.md": "---\nname: unlisted\ndescription: Also: unquoted.\n---\n",
					"skills/lost/SKILL.md":     "---\nname: [unclosed\n---\n",
				})).To(Succeed())
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "colon", Path: "skills/colon"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "broken", Path: "skills/broken"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.Save()).To(Succeed())
			})

			It("reports them, offline too", func() {
				// when
				check, err := application.CheckBundleDir(ctx, bundleDir, true)

				// then
				const lenient = " is not valid YAML (yaml: line 2: mapping values are not allowed in this context): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill"
				const broken = "invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"
				Expect(err).NotTo(HaveOccurred())
				Expect(problemsOf(check.Problems)).To(ConsistOf(
					"error: bundle team: broken: skills/broken/SKILL.md in team has "+broken,
					"warning: bundle team: colon: skills/colon/SKILL.md in team"+lenient,
					"warning: unlisted: skills/unlisted is in no bundle",
					"warning: unlisted: skills/unlisted/SKILL.md"+lenient,
					"warning: skills/lost/SKILL.md has "+broken,
				))
			})
		})

		Context("with skills that cannot be installed", func() {
			BeforeEach(func() {
				scaffolded, err := bundleDir.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")
				Expect(err).NotTo(HaveOccurred())
				Expect(bundleDir.File.PutSkill("", scaffolded)).To(Equal(config.BundleAdded))
				sourceURL, err := bundleDir.WriteSource(one)
				Expect(err).NotTo(HaveOccurred())
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: sourceURL, Path: "skills/alpha", Version: "9.9.9"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "gone", URL: sourceURL, Path: "skills/gone"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.Save()).To(Succeed())
			})

			It("reports skills not found and versions not in their history", func() {
				// when
				check, err := application.CheckBundleDir(ctx, bundleDir, false)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(problemsOf(check.Problems)).To(ConsistOf(
					"error: bundle team: alpha: version 9.9.9 of alpha not found (available: 1.0.0)",
					"error: bundle team: gone: skill gone not found in one",
				))
			})

			It("checks only the skills of the directory offline", func() {
				// when
				check, err := application.CheckBundleDir(ctx, bundleDir, true)

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(check.Problems).To(BeEmpty(), "offline, only the skills of the directory are checked")
			})
		})

		Context("with skills listed under other spellings of their sources", func() {
			var reopened *app.BundleDir

			BeforeEach(func() {
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: one, Path: "skills/alpha"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.PutSkill("", config.BundleSkill{Name: "golang-cli", URL: "https://github.com/samber/cc-skills-golang.git", Path: "skills/golang-cli"})).To(Equal(config.BundleAdded))
				Expect(bundleDir.File.Save()).To(Succeed())
				var err error
				reopened, err = app.OpenBundleDir(bundleDir.Dir)
				Expect(err).NotTo(HaveOccurred())
			})

			It("updates a skill of a directory listed by its absolute path", func() {
				// given
				sourceURL, err := reopened.WriteSource(one)
				Expect(err).NotTo(HaveOccurred())

				// when
				result, err := reopened.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: sourceURL, Path: "skills/alpha", Version: "1.0.0"})

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(Equal(config.BundleUpdated))
			})

			It("updates a skill of a GitHub repository listed by its URL", func() {
				// when
				result, err := reopened.File.PutSkill("", config.BundleSkill{Name: "golang-cli", URL: "samber/cc-skills-golang", Path: "skills/golang-cli"})

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(result).To(Equal(config.BundleUpdated))
			})

			It("keeps one entry for each of them", func() {
				// given
				sourceURL, err := reopened.WriteSource(one)
				Expect(err).NotTo(HaveOccurred())
				Expect(reopened.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: sourceURL, Path: "skills/alpha", Version: "1.0.0"})).To(Equal(config.BundleUpdated))
				Expect(reopened.File.PutSkill("", config.BundleSkill{Name: "golang-cli", URL: "samber/cc-skills-golang", Path: "skills/golang-cli"})).To(Equal(config.BundleUpdated))

				// when
				bundle, err := reopened.File.Bundle("")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(bundle.Skills).To(HaveLen(2))
			})
		})

		It("has nothing to link to", func() {
			// when
			_, err := bundleDir.Link("team")

			// then
			Expect(err).To(MatchError(ContainSubstring("no origin remote")))
		})
	})

	Describe("a git repository", func() {
		var (
			bundleDir *app.BundleDir
			repo      *git.Repository
			dir       string
		)

		BeforeEach(func() {
			dir = filepath.Join(base, "bundles")
			var err error
			repo, err = testutil.InitRepo(dir, map[string]string{
				".bundle.yaml":         "bundles:\n  - name: go\n    skills:\n      - name: ours\n        path: skills/ours\n",
				"skills/ours/SKILL.md": testutil.SkillMD("ours", "O", "0.1.0"),
			})
			Expect(err).NotTo(HaveOccurred())
			_, err = repo.CreateRemote(&gitconfig.RemoteConfig{Name: "origin", URLs: []string{"git@github.com:team/bundles.git"}})
			Expect(err).NotTo(HaveOccurred())
			bundleDir, err = app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())
		})

		It("opens as a git repository with its origin", func() {
			// when
			opened, err := app.OpenBundleDir(dir)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(opened.Git).To(BeTrue())
			Expect(opened.Origin).To(Equal("git@github.com:team/bundles.git"))
		})

		It("refuses to write directories on this machine", func() {
			// when
			_, err := bundleDir.WriteSource(one)

			// then
			Expect(err).To(MatchError(ContainSubstring("is on this machine")))
		})

		It("refuses to write file URLs", func() {
			// when
			_, err := bundleDir.WriteSource(testutil.FileURL(one))

			// then
			Expect(err).To(MatchError(ContainSubstring("is on this machine")))
		})

		It("writes skills of its origin as its own skills, except at another ref", func() {
			// given
			skills := []config.BundleSkill{
				{Name: "ours", URL: "git@github.com:team/bundles.git", Path: "skills/ours"},
				{Name: "pinned", URL: "git@github.com:team/bundles.git", Ref: "v1", Path: "skills/ours"},
			}

			// when
			written, err := bundleDir.BundleSkills(skills)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(written).To(Equal([]config.BundleSkill{
				{Name: "ours", Path: "skills/ours"},
				{Name: "pinned", URL: "git@github.com:team/bundles.git", Ref: "v1", Path: "skills/ours"},
			}))
		})

		It("names the skill whose source it refuses", func() {
			// when
			_, err := bundleDir.BundleSkills([]config.BundleSkill{{Name: "alpha", URL: one, Path: "skills/alpha"}})

			// then
			Expect(err).To(MatchError(ContainSubstring("alpha: ")))
		})

		It("warns about changes not committed to a skill at its root", func() {
			// given
			root := filepath.Join(base, "root-skill")
			_, err := testutil.InitRepo(root, map[string]string{
				".bundle.yaml": "skills:\n  - {name: root, path: .}\n",
				"SKILL.md":     testutil.SkillMD("root", "R", ""),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.WriteFiles(root, map[string]string{"SKILL.md": testutil.SkillMD("root", "Changed", "")})).To(Succeed())
			rootDir, err := app.OpenBundleDir(root)
			Expect(err).NotTo(HaveOccurred())

			// when
			check, err := application.CheckBundleDir(ctx, rootDir, true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(check.Problems)).To(Equal([]string{"warning: root: . has changes that are not committed"}))
		})

		It("links to its origin", func() {
			// when
			linked, err := bundleDir.Link("go")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(linked).To(Equal(config.Bundle{Name: "go", Source: "git@github.com:team/bundles.git", RepoBundle: "go"}))
		})

		It("finds no problems in a committed bundle file", func() {
			// when
			check, err := application.CheckBundleDir(ctx, bundleDir, true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(check.Problems).To(BeEmpty())
		})

		It("checks versions in its history and warns about changes not committed", func() {
			// given
			Expect(bundleDir.File.PutSkill("go", config.BundleSkill{Name: "ours", Path: "skills/ours", Version: "0.2.0"})).To(Equal(config.BundleUpdated))
			Expect(bundleDir.File.Save()).To(Succeed())
			Expect(testutil.WriteFiles(dir, map[string]string{"skills/ours/notes.md": "x"})).To(Succeed())

			// when
			check, err := application.CheckBundleDir(ctx, bundleDir, true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(check.Problems)).To(ConsistOf(
				"error: bundle go: ours: version 0.2.0 of ours not found (available: 0.1.0)",
				"warning: .bundle.yaml has changes that are not committed",
				"warning: ours: skills/ours has changes that are not committed",
			))
		})
	})
})
