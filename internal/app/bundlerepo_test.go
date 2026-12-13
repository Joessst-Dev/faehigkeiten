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
		a          *app.App
		base, one  string
		ctx        = context.Background()
		problemsOf = func(ps []app.Problem) []string {
			out := make([]string, len(ps))
			for i, p := range ps {
				prefix := "error: "
				if p.Warning {
					prefix = "warning: "
				}
				out[i] = prefix + p.Error()
			}
			return out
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
		a, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	Describe("a plain directory", func() {
		var d *app.BundleDir

		BeforeEach(func() {
			var err error
			d, err = app.CreateBundleDir(filepath.Join(base, "team"), config.Bundle{Name: "team"})
			Expect(err).NotTo(HaveOccurred())
			Expect(d.Git).To(BeFalse())
		})

		It("writes sources relative to the directory, and GitHub repositories as owner/repo", func() {
			Expect(d.WriteSource(one)).To(Equal("../one"))
			Expect(os.MkdirAll(filepath.Join(d.Dir, "vendor", "x"), 0o755)).To(Succeed())
			Expect(d.WriteSource(filepath.Join(d.Dir, "vendor", "x"))).To(Equal("./vendor/x"))
			Expect(d.WriteSource("https://github.com/samber/cc-skills-golang")).To(Equal("samber/cc-skills-golang"))
			Expect(d.WriteSource("https://gitlab.com/a/b.git")).To(Equal("https://gitlab.com/a/b.git"))
			skills, err := d.BundleSkills([]config.BundleSkill{{Name: "own", URL: d.Dir, Ref: "main", Path: "skills/own"}})
			Expect(err).NotTo(HaveOccurred())
			Expect(skills).To(Equal([]config.BundleSkill{{Name: "own", Path: "skills/own"}}))
		})

		It("scaffolds skills and checks the bundle file", func() {
			s, err := d.ScaffoldSkill("", "our-conventions", "How we write Go: services and tests")
			Expect(err).NotTo(HaveOccurred())
			Expect(s).To(Equal(config.BundleSkill{Name: "our-conventions", Path: "skills/our-conventions"}))
			_, err = d.ScaffoldSkill("", "our-conventions", "")
			Expect(err).To(MatchError(ContainSubstring("already exists")))
			_, err = d.ScaffoldSkill("../x", "x", "")
			Expect(err).To(MatchError(ContainSubstring("must be a directory inside")))
			_, err = d.ScaffoldSkill("", "Bad", "")
			Expect(err).To(MatchError(ContainSubstring("invalid skill name")))
			found, err := d.Skills()
			Expect(err).NotTo(HaveOccurred())
			Expect(found).To(HaveLen(1))
			Expect(found[0].Description).To(Equal("How we write Go: services and tests"))
			Expect(found[0].Version).To(Equal("0.1.0"))

			_, problems, err := a.CheckBundleDir(ctx, d, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(problems)).To(Equal([]string{"warning: our-conventions: skills/our-conventions is in no bundle"}))

			Expect(d.File.PutSkill("", s)).To(Equal(config.BundleAdded))
			src, err := d.WriteSource(one)
			Expect(err).NotTo(HaveOccurred())
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: src, Path: "skills/alpha", Version: "9.9.9"})).To(Equal(config.BundleAdded))
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "gone", URL: src, Path: "skills/gone"})).To(Equal(config.BundleAdded))
			Expect(d.File.Save()).To(Succeed())

			_, problems, err = a.CheckBundleDir(ctx, d, false)
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(problems)).To(ConsistOf(
				"error: bundle team: alpha: version 9.9.9 of alpha not found (available: 1.0.0)",
				"error: bundle team: gone: skill gone not found in one",
			))

			_, problems, err = a.CheckBundleDir(ctx, d, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(problems).To(BeEmpty(), "offline, only the skills of the directory are checked")
		})

		It("updates a skill listed under another spelling of its source", func() {
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: one, Path: "skills/alpha"})).To(Equal(config.BundleAdded))
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "golang-cli", URL: "https://github.com/samber/cc-skills-golang.git", Path: "skills/golang-cli"})).To(Equal(config.BundleAdded))
			Expect(d.File.Save()).To(Succeed())
			d, err := app.OpenBundleDir(d.Dir)
			Expect(err).NotTo(HaveOccurred())
			src, err := d.WriteSource(one)
			Expect(err).NotTo(HaveOccurred())
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "alpha", URL: src, Path: "skills/alpha", Version: "1.0.0"})).To(Equal(config.BundleUpdated))
			Expect(d.File.PutSkill("", config.BundleSkill{Name: "golang-cli", URL: "samber/cc-skills-golang", Path: "skills/golang-cli"})).To(Equal(config.BundleUpdated))
			b, err := d.File.Bundle("")
			Expect(err).NotTo(HaveOccurred())
			Expect(b.Skills).To(HaveLen(2))
		})

		It("has nothing to link to", func() {
			_, err := d.Link("team")
			Expect(err).To(MatchError(ContainSubstring("no origin remote")))
		})
	})

	Describe("a git repository", func() {
		var (
			d    *app.BundleDir
			repo *git.Repository
			dir  string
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
			d, err = app.OpenBundleDir(dir)
			Expect(err).NotTo(HaveOccurred())
		})

		It("only writes remote sources, and its origin as its own skills", func() {
			Expect(d.Git).To(BeTrue())
			Expect(d.Origin).To(Equal("git@github.com:team/bundles.git"))
			_, err := d.WriteSource(one)
			Expect(err).To(MatchError(ContainSubstring("is on this machine")))
			_, err = d.WriteSource(testutil.FileURL(one))
			Expect(err).To(MatchError(ContainSubstring("is on this machine")))
			skills, err := d.BundleSkills([]config.BundleSkill{
				{Name: "ours", URL: "git@github.com:team/bundles.git", Path: "skills/ours"},
				{Name: "pinned", URL: "git@github.com:team/bundles.git", Ref: "v1", Path: "skills/ours"},
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(skills).To(Equal([]config.BundleSkill{
				{Name: "ours", Path: "skills/ours"},
				{Name: "pinned", URL: "git@github.com:team/bundles.git", Ref: "v1", Path: "skills/ours"},
			}))
			_, err = d.BundleSkills([]config.BundleSkill{{Name: "alpha", URL: one, Path: "skills/alpha"}})
			Expect(err).To(MatchError(ContainSubstring("alpha: ")))
		})

		It("warns about changes not committed to a skill at its root", func() {
			root := filepath.Join(base, "root-skill")
			_, err := testutil.InitRepo(root, map[string]string{
				".bundle.yaml": "skills:\n  - {name: root, path: .}\n",
				"SKILL.md":     testutil.SkillMD("root", "R", ""),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.WriteFiles(root, map[string]string{"SKILL.md": testutil.SkillMD("root", "Changed", "")})).To(Succeed())
			rd, err := app.OpenBundleDir(root)
			Expect(err).NotTo(HaveOccurred())
			_, problems, err := a.CheckBundleDir(ctx, rd, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(problems)).To(Equal([]string{"warning: root: . has changes that are not committed"}))
		})

		It("links to its origin", func() {
			b, err := d.Link("go")
			Expect(err).NotTo(HaveOccurred())
			Expect(b).To(Equal(config.Bundle{Name: "go", Source: "git@github.com:team/bundles.git", RepoBundle: "go"}))
		})

		It("checks versions in its history and warns about changes not committed", func() {
			_, problems, err := a.CheckBundleDir(ctx, d, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(problems).To(BeEmpty())

			Expect(d.File.PutSkill("go", config.BundleSkill{Name: "ours", Path: "skills/ours", Version: "0.2.0"})).To(Equal(config.BundleUpdated))
			Expect(d.File.Save()).To(Succeed())
			Expect(testutil.WriteFiles(dir, map[string]string{"skills/ours/notes.md": "x"})).To(Succeed())
			_, problems, err = a.CheckBundleDir(ctx, d, true)
			Expect(err).NotTo(HaveOccurred())
			Expect(problemsOf(problems)).To(ConsistOf(
				"error: bundle go: ours: version 0.2.0 of ours not found (available: 0.1.0)",
				"warning: .bundle.yaml has changes that are not committed",
				"warning: ours: skills/ours has changes that are not committed",
			))
		})
	})
})
