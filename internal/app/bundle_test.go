package app_test

import (
	"context"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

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
		items := a.LoadBundle(context.Background(), b, false)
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
