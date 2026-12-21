package app_test

import (
	"context"
	"errors"
	"path/filepath"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Retracker", func() {
	var (
		application *app.App
		installer   *install.Installer
		origin      string
		ctx         = context.Background()
	)

	// installHashed installs the named skill of origin with hash tracking.
	installHashed := func(name string) lock.Entry {
		found, err := skill.Discover(origin)
		Expect(err).NotTo(HaveOccurred())
		selected, err := app.Select(found.Skills, []string{name})
		Expect(err).NotTo(HaveOccurred())
		claude, _ := application.Agents.Get("claude-code")
		entry, err := installer.Install(install.Request{
			Skill:    selected[0],
			Checkout: &source.Checkout{URL: origin, Dir: origin},
			Agents:   []agent.Agent{claude},
			Tracking: lock.TrackHash,
		})
		Expect(err).NotTo(HaveOccurred())
		return entry
	}

	// versionBetaUpstream gives beta a version upstream.
	versionBetaUpstream := func() {
		GinkgoHelper()
		Expect(testutil.WriteFiles(origin, map[string]string{
			"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned", "1.2.0"),
		})).To(Succeed())
	}

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", filepath.Join(base, "home"))
		GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
		GinkgoT().Setenv("USERPROFILE", filepath.Join(base, "home"))
		origin = filepath.Join(base, "origin")
		Expect(testutil.WriteFiles(origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned", ""),
		})).To(Succeed())
		project := filepath.Join(base, "project")
		Expect(testutil.WriteFiles(project, map[string]string{"README.md": "x"})).To(Succeed())
		var err error
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
		target, err := application.Target(agent.ScopeProject, project)
		Expect(err).NotTo(HaveOccurred())
		installer, err = application.Installer(target)
		Expect(err).NotTo(HaveOccurred())
	})

	It("uses the installed version without looking upstream", func() {
		// given
		entry := installHashed("alpha")
		entry.Source = filepath.Join(origin, "missing") // never fetched

		// when
		got, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackVersion)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got.Version).To(Equal("1.0.0"))
	})

	It("tracks a skill without a version from 0.0.0 when upstream declares one", func() {
		// given
		entry := installHashed("beta")
		versionBetaUpstream()

		// when
		got, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackVersion)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got.Tracking).To(Equal(lock.TrackVersion))
		Expect(got.Version).To(Equal(install.UnknownVersion))
		Expect(got.Hash).To(Equal(entry.Hash), "the installed content stays the baseline")
	})

	It("does not change the lockfile", func() {
		// given
		entry := installHashed("beta")
		versionBetaUpstream()

		// when
		_, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackVersion)

		// then
		Expect(err).NotTo(HaveOccurred())
		recorded, _ := installer.Lock.Get("beta")
		Expect(recorded.Tracking).To(Equal(lock.TrackHash), "the lockfile is not changed")
	})

	It("refuses version tracking when upstream has no version either", func() {
		// given
		entry := installHashed("beta")

		// when
		_, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackVersion)

		// then
		Expect(err).To(MatchError(ContainSubstring("no version, installed or upstream")))
	})

	It("reports a source that cannot be fetched", func() {
		// given
		entry := installHashed("beta")
		entry.Source = filepath.Join(origin, "missing")

		// when
		_, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackVersion)

		// then
		Expect(err).To(MatchError(ContainSubstring("has no version installed; checking upstream")))
	})

	It("confirms a choice without computing it again", func() {
		// given
		entry := installHashed("beta")
		versionBetaUpstream()
		choice := installer.Retracked(entry, lock.TrackVersion)

		// when
		got, err := application.NewRetracker(installer).Confirm(ctx, choice)

		// then
		Expect(choice.NeedsUpstream).To(BeTrue())
		Expect(choice.Entry.Version).To(Equal(install.UnknownVersion))
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(choice.Entry))
	})

	It("passes on choices that need no upstream check", func() {
		// given
		entry := installHashed("alpha")
		entry.Source = filepath.Join(origin, "missing") // never fetched
		choice := installer.Retracked(entry, lock.TrackNone)

		// when
		got, err := application.NewRetracker(installer).Confirm(ctx, choice)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got).To(Equal(choice.Entry))
	})

	It("passes on the errors of choices", func() {
		// when
		_, err := application.NewRetracker(installer).Confirm(ctx, install.Choice{Err: errors.New("boom")})

		// then
		Expect(err).To(MatchError("boom"))
	})

	It("leaves other modes to the installer", func() {
		// given
		entry := installHashed("beta")

		// when
		got, err := application.NewRetracker(installer).Retracked(ctx, entry, lock.TrackNone)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(got.Hash).To(BeEmpty())
	})
})
