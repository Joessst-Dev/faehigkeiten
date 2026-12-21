package app_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = DescribeTable("SplitVersion",
	func(selector, name, version string) {
		// when
		gotName, gotVersion := app.SplitVersion(selector)

		// then
		Expect(gotName).To(Equal(name))
		Expect(gotVersion).To(Equal(version))
	},
	Entry("plain name", "pdf", "pdf", ""),
	Entry("version", "pdf@1.2.0", "pdf", "1.2.0"),
	Entry("latest", "pdf@latest", "pdf", "latest"),
	Entry("path", "skills/pdf@2", "skills/pdf", "2"),
	Entry("last @ wins", "a@b@1", "a@b", "1"),
	Entry("trailing @", "pdf@", "pdf@", ""),
	Entry("leading @", "@pdf", "@pdf", ""),
	Entry("@ in a directory", "skills/@org/tool", "skills/@org/tool", ""),
	Entry("@ in a directory with a version", "skills/@org/tool@1.0", "skills/@org/tool", "1.0"),
)

var _ = Describe("ProjectRoot", func() {
	It("finds the enclosing git root", func() {
		// given
		root := GinkgoT().TempDir()
		nested := filepath.Join(root, "a", "b")
		Expect(os.MkdirAll(nested, 0o755)).To(Succeed())
		Expect(os.Mkdir(filepath.Join(root, ".git"), 0o755)).To(Succeed())

		// when
		got, err := app.ProjectRoot(nested)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(root))
	})

	It("falls back to the directory itself", func() {
		// given
		dir := GinkgoT().TempDir()

		// when
		got, err := app.ProjectRoot(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		// Temp dirs are not inside a repository in CI; accept either result if they are.
		Expect(dir).To(HavePrefix(got))
	})

	Context("with a home directory", func() {
		var home string

		BeforeEach(func() {
			home = GinkgoT().TempDir()
			GinkgoT().Setenv("HOME", home)
			GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
			GinkgoT().Setenv("USERPROFILE", home)
			Expect(os.Mkdir(filepath.Join(home, "proj"), 0o755)).To(Succeed())
		})

		It("expands ~/ to the current user's home", func() {
			// when
			got, err := app.ProjectRoot("~/proj")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(got).To(Equal(filepath.Join(home, "proj")))
		})

		It("does not expand ~name", func() {
			// when
			_, err := app.ProjectRoot("~proj")

			// then
			Expect(err).To(HaveOccurred(), "~proj is a relative path that does not exist")
		})
	})

	It("rejects missing directories", func() {
		// given
		missing := filepath.Join(GinkgoT().TempDir(), "missing")

		// when
		_, err := app.ProjectRoot(missing)

		// then
		Expect(err).To(HaveOccurred())
	})

	It("rejects files", func() {
		// given
		file := filepath.Join(GinkgoT().TempDir(), "file")
		Expect(os.WriteFile(file, nil, 0o644)).To(Succeed())

		// when
		_, err := app.ProjectRoot(file)

		// then
		Expect(err).To(HaveOccurred())
	})
})

var _ = Describe("Select", func() {
	skills := []skill.Skill{{Name: "pdf", Path: "skills/pdf"}, {Name: "docx", Path: "skills/docx"}}

	It("selects by name (case-insensitive) or path", func() {
		// when
		got, err := app.Select(skills, []string{"PDF", "skills/docx/"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(HaveLen(2))
	})

	It("fails on unknown skills", func() {
		// when
		_, err := app.Select(skills, []string{"xlsx"})

		// then
		Expect(err).To(MatchError(ContainSubstring("xlsx")))
	})
})

var _ = Describe("LoadedSource.Select", func() {
	loaded := app.LoadedSource{
		Checkout: &source.Checkout{URL: "https://github.com/onsi/ginkgo"},
		Skills:   []skill.Skill{{Name: "pdf", Path: "skills/pdf"}},
		Invalid: []skill.Invalid{{Path: "plugins/ginkgo/skills/setup",
			Err: &skill.FrontmatterError{Reason: "yaml: line 1: did not find expected ',' or ']'"}}},
	}
	const reported = "plugins/ginkgo/skills/setup/SKILL.md in onsi/ginkgo has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"

	It("reports a skill that cannot be parsed by its directory name", func() {
		// when
		_, err := loaded.Select([]string{"Setup"})

		// then
		Expect(err).To(MatchError(reported))
	})

	It("reports a skill that cannot be parsed by its path", func() {
		// when
		_, err := loaded.Select([]string{"plugins/ginkgo/skills/setup/"})

		// then
		Expect(err).To(MatchError(reported))
	})

	It("selects the skills it could parse", func() {
		// when
		selected, err := loaded.Select([]string{"pdf"})

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(selected).To(HaveExactElements(HaveField("Path", "skills/pdf")))
	})

	It("still reports unknown skills as not found", func() {
		// when
		_, err := loaded.Select([]string{"xlsx"})

		// then
		Expect(err).To(MatchError(`skill "xlsx" not found in source`))
	})

	It("reports an invalid root SKILL.md for any name when the source has no other skill", func() {
		// given
		single := app.LoadedSource{
			Checkout: &source.Checkout{URL: "https://github.com/owner/my-skill"},
			Invalid:  []skill.Invalid{{Path: ".", Err: &skill.FrontmatterError{Reason: "yaml: line 2: bad"}}},
		}

		// when
		_, err := single.Select([]string{"my-skill"})

		// then
		Expect(err).To(MatchError("SKILL.md in owner/my-skill has invalid frontmatter: yaml: line 2: bad"))
	})

	It("does not report an invalid root SKILL.md for a name when the source has other skills", func() {
		// given
		withRoot := loaded
		withRoot.Invalid = []skill.Invalid{{Path: ".", Err: &skill.FrontmatterError{Reason: "yaml: line 2: bad"}}}

		// when
		_, err := withRoot.Select([]string{"xlsx"})

		// then
		Expect(err).To(MatchError(`skill "xlsx" not found in source`))
	})
})

var _ = Describe("NoSourceError", func() {
	candidate := func(name string) app.Candidate {
		return app.Candidate{Entry: registry.Entry{Name: "pdf", Repo: registry.Repo{Name: name}}}
	}

	It("explains that no repository has the skill", func() {
		// given
		noSource := &app.NoSourceError{Name: "pdf"}

		// when
		message := noSource.Error()

		// then
		Expect(message).To(Equal("no known repository contains a skill named pdf"))
	})

	It("explains that the only source differs", func() {
		// given
		noSource := &app.NoSourceError{Name: "pdf", Candidates: []app.Candidate{candidate("a/b")}}

		// when
		message := noSource.Error()

		// then
		Expect(message).To(Equal("pdf differs from its only source, a/b"))
	})

	It("explains that none of several sources matches", func() {
		// given
		noSource := &app.NoSourceError{Name: "pdf", Candidates: []app.Candidate{candidate("a/b"), candidate("c/d")}}

		// when
		message := noSource.Error()

		// then
		Expect(message).To(ContainSubstring("2 repositories contain pdf"))
	})
})

var _ = Describe("Resolver", func() {
	var (
		application *app.App
		origin      string
		project     string
	)

	found := func(name string, dirs ...string) install.Found {
		return install.Found{Name: name, Agents: []string{"claude-code"}, Dirs: dirs}
	}

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", filepath.Join(base, "home"))
		GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
		GinkgoT().Setenv("USERPROFILE", filepath.Join(base, "home"))
		origin = filepath.Join(base, "origin")
		_, err := testutil.InitRepo(origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned", ""),
			"skills/gamma/SKILL.md": testutil.SkillMD("gamma", "Third", ""),
		})
		Expect(err).NotTo(HaveOccurred())
		appConfig, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.SeedIndex(appConfig, filepath.Join(base, "cache"), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())

		project = filepath.Join(base, "project")
		Expect(testutil.WriteFiles(project, map[string]string{
			"claude/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"agents/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"claude/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned", ""),
			"agents/beta/SKILL.md":  testutil.SkillMD("beta", "edited", ""),
			"claude/gamma/SKILL.md": testutil.SkillMD("gamma", "Third", ""),
			"claude/mine/SKILL.md":  testutil.SkillMD("mine", "", ""),
		})).To(Succeed())
	})

	dir := func(agent, name string) string { return filepath.Join(project, agent, name) }

	// identical are unmanaged skills whose copies are all identical to
	// upstream.
	identical := func() []install.Found {
		return []install.Found{
			found("alpha", dir("claude", "alpha"), dir("agents", "alpha")),
			found("gamma", dir("claude", "gamma")),
		}
	}

	// resolveEach resolves each of unmanaged in turn with resolver.
	resolveEach := func(resolver *app.Resolver, unmanaged []install.Found) ([]install.AdoptRequest, []error) {
		var requests []install.AdoptRequest
		var errs []error
		for _, skillCopy := range unmanaged {
			request, err := resolver.ResolveAdopt(context.Background(), skillCopy, app.AdoptOptions{IdenticalOnly: true})
			requests, errs = append(requests, request), append(errs, err)
		}
		return requests, errs
	}

	It("adopts each skill from its identical upstream copy", func() {
		// given
		unmanaged := identical()

		// when
		requests, errs := resolveEach(application.NewResolver(), unmanaged)

		// then
		Expect(errs).To(HaveEach(Not(HaveOccurred())))
		for i, request := range requests {
			Expect(request.Checkout.URL).To(Equal(origin))
			Expect(request.Upstream.Path).To(Equal("skills/" + unmanaged[i].Name))
		}
	})

	It("loads each repository and hashes each directory once per run", func() {
		// given
		resolver := application.NewResolver()

		// when
		resolveEach(resolver, identical())

		// then
		loads, hashes := resolver.Counts()
		Expect(loads).To(Equal(1))
		Expect(hashes).To(Equal(5), "three local copies and two upstream skills")
	})

	It("still checks every local copy", func() {
		// given
		beta := found("beta", dir("claude", "beta"), dir("agents", "beta"))

		// when
		_, err := application.NewResolver().ResolveAdopt(context.Background(), beta, app.AdoptOptions{IdenticalOnly: true})

		// then
		var noSource *app.NoSourceError
		Expect(errors.As(err, &noSource)).To(BeTrue())
		Expect(noSource.Candidates).To(HaveLen(1))
	})
})

var _ = Describe("Resolver.ResolveAll", func() {
	var (
		application *app.App
		project     string
	)

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", filepath.Join(base, "home"))
		GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
		GinkgoT().Setenv("USERPROFILE", filepath.Join(base, "home"))
		origin := filepath.Join(base, "origin")
		files := map[string]string{}
		local := map[string]string{}
		for i := range 20 {
			name := fmt.Sprintf("s%02d", i)
			files["skills/"+name+"/SKILL.md"] = testutil.SkillMD(name, "upstream", "")
			description := "upstream"
			if i%3 == 1 {
				description = "edited"
			}
			local[name+"/SKILL.md"] = testutil.SkillMD(name, description, "")
		}
		local["mine/SKILL.md"] = testutil.SkillMD("mine", "", "")
		_, err := testutil.InitRepo(origin, files)
		Expect(err).NotTo(HaveOccurred())
		appConfig, err := config.Load()
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.SeedIndex(appConfig, filepath.Join(base, "cache"), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
		project = filepath.Join(base, "project")
		Expect(testutil.WriteFiles(project, local)).To(Succeed())
	})

	all := func() []install.Found {
		var unmanaged []install.Found
		for i := range 20 {
			name := fmt.Sprintf("s%02d", i)
			unmanaged = append(unmanaged, install.Found{Name: name, Dirs: []string{filepath.Join(project, name)}})
		}
		return append(unmanaged, install.Found{Name: "mine", Dirs: []string{filepath.Join(project, "mine")}})
	}

	It("returns results in input order", func() {
		// given
		found := all()

		// when
		results := application.NewResolver().ResolveAll(context.Background(), found, app.AdoptOptions{IdenticalOnly: true})

		// then
		Expect(results).To(HaveLen(len(found)))
		for i, got := range results {
			switch {
			case found[i].Name == "mine":
				Expect(got.Err).To(MatchError(ContainSubstring("no known repository")))
			case i%3 == 1:
				Expect(got.Err).To(MatchError(ContainSubstring("differs from its only source")), found[i].Name)
			default:
				Expect(got.Err).NotTo(HaveOccurred(), found[i].Name)
				Expect(got.Req.Found.Name).To(Equal(found[i].Name))
				Expect(got.Req.Upstream.Path).To(Equal("skills/" + found[i].Name))
			}
		}
	})

	It("loads a repository once for all skills", func() {
		// given
		resolver := application.NewResolver()

		// when
		resolver.ResolveAll(context.Background(), all(), app.AdoptOptions{IdenticalOnly: true})

		// then
		loads, _ := resolver.Counts()
		Expect(loads).To(Equal(1))
	})

	It("stops when the context is cancelled", func() {
		// given
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		// when
		results := application.NewResolver().ResolveAll(ctx, all(), app.AdoptOptions{IdenticalOnly: true})

		// then
		for _, got := range results {
			Expect(got.Err).To(MatchError(context.Canceled))
		}
	})

	It("rejects skills without directories", func() {
		// when
		results := application.NewResolver().ResolveAll(context.Background(), []install.Found{{Name: "empty"}}, app.AdoptOptions{From: "x"})

		// then
		Expect(results[0].Err).To(MatchError(ContainSubstring("has no directories")))
	})
})

var _ = Describe("Resolver cache", func() {
	var (
		cache app.Memo
		calls int
	)
	BeforeEach(func() { cache, calls = app.Memo{}, 0 })

	It("remembers failures", func() {
		// given
		fail := func() (string, error) { calls++; return "", errors.New("unreachable") }
		_, firstErr := cache.Get(context.Background(), "k", fail)

		// when
		_, secondErr := cache.Get(context.Background(), "k", fail)

		// then
		Expect(firstErr).To(MatchError("unreachable"))
		Expect(secondErr).To(MatchError("unreachable"))
		Expect(calls).To(Equal(1))
	})

	It("computes again for a live caller after another caller's cancellation", func() {
		// given
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		_, cancelledErr := cache.Get(cancelled, "k", func() (string, error) { calls++; return "", cancelled.Err() })

		// when
		value, err := cache.Get(context.Background(), "k", func() (string, error) { calls++; return "ok", nil })

		// then
		Expect(cancelledErr).To(MatchError(context.Canceled))
		Expect(err).NotTo(HaveOccurred())
		Expect(value).To(Equal("ok"))
		Expect(calls).To(Equal(2))
	})

	It("passes on the panic of a computation", func() {
		// when / then
		Expect(func() {
			_, _ = cache.Get(context.Background(), "k", func() (string, error) { panic("boom") })
		}).To(PanicWith("boom"))
	})

	It("forgets a computation that panicked", func() {
		// given
		func() {
			defer func() { _ = recover() }()
			_, _ = cache.Get(context.Background(), "k", func() (string, error) { panic("boom") })
		}()

		// when
		value, err := cache.Get(context.Background(), "k", func() (string, error) { return "ok", nil })

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(value).To(Equal("ok"))
	})
})
