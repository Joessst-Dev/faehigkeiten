package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/go-git/go-git/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
	"github.com/Joessst-Dev/faehigkeiten/internal/update"
)

var _ = Describe("Newer", func() {
	DescribeTable("compares versions",
		func(latest, current string, want bool) {
			// when
			newer := update.Newer(latest, current)

			// then
			Expect(newer).To(Equal(want))
		},
		Entry("semver bump", "1.2.0", "1.1.9", true),
		Entry("semver equal", "v1.0.0", "1.0.0", false),
		Entry("semver older", "1.0.0", "2.0.0", false),
		Entry("numeric", "10", "9", true),
		Entry("non-semver differs", "2024-b", "2024-a", true),
		Entry("non-semver equal", "beta", "beta", false),
	)
})

var _ = DescribeTable("Status.Updatable",
	func(status update.Status, want bool) {
		// when
		updatable := status.Updatable()

		// then
		Expect(updatable).To(Equal(want))
	},
	Entry("up to date", update.Status{}, false),
	Entry("update", update.Status{Available: true}, true),
	Entry("modified update", update.Status{Available: true, Modified: true}, true),
	Entry("pinned", update.Status{Entry: lock.Entry{Pinned: true}}, false),
	Entry("pinned with newer version", update.Status{Entry: lock.Entry{Pinned: true}, Available: true, Modified: true}, false),
	Entry("failed", update.Status{Available: true, Err: errors.New("x")}, false),
)

var _ = DescribeTable("Status.Notes",
	func(status update.Status, want []string) {
		// when
		notes := status.Notes()

		// then
		Expect(notes).To(Equal(want))
	},
	Entry("up to date", update.Status{}, []string{"up to date"}),
	Entry("update", update.Status{Available: true}, []string{"update available"}),
	Entry("modified update", update.Status{Available: true, Modified: true}, []string{"update available", "locally modified"}),
	Entry("pinned", update.Status{Entry: lock.Entry{Pinned: true}}, []string{"pinned"}),
	Entry("pinned with newer version", update.Status{Entry: lock.Entry{Pinned: true}, Available: true, Modified: true},
		[]string{"pinned", "newer version available", "locally modified"}),
	Entry("failed", update.Status{Available: true, Err: errors.New("x")}, []string{"update available"}),
)

var _ = Describe("Check and Apply", func() {
	var (
		origin, project string
		repo            *git.Repository
		manager         *source.Manager
		lockfile        *lock.File
		installer       *install.Installer
		ctx             context.Context
		originURL       string
	)

	upstreamSkill := func(name string) (skill.Skill, *source.Checkout) {
		checkout, err := manager.Fetch(ctx, originURL, "", false)
		Expect(err).NotTo(HaveOccurred())
		found, err := skill.Discover(checkout.Dir)
		Expect(err).NotTo(HaveOccurred())
		for _, candidate := range found.Skills {
			if candidate.Name == name {
				return candidate, checkout
			}
		}
		Fail("missing skill " + name)
		return skill.Skill{}, nil
	}

	installSkill := func(name string, tracking lock.Tracking) {
		upstream, checkout := upstreamSkill(name)
		claude, _ := installer.Registry.Get("claude-code")
		_, err := installer.Install(install.Request{Skill: upstream, Checkout: checkout, Agents: []agent.Agent{claude}, Tracking: tracking})
		Expect(err).NotTo(HaveOccurred())
	}

	statusFor := func(statuses []update.Status, name string) update.Status {
		for _, status := range statuses {
			if status.Entry.Name == name {
				return status
			}
		}
		Fail("no status for " + name)
		return update.Status{}
	}

	checkSkill := func(name string) update.Status {
		return statusFor(update.Check(ctx, manager, installer), name)
	}

	editEntry := func(name string, change func(entry *lock.Entry)) {
		entry, _ := lockfile.Get(name)
		change(&entry)
		lockfile.Upsert(entry)
	}

	pin := func(entry *lock.Entry) { entry.Pinned = true }

	bump := func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/ver/SKILL.md": testutil.SkillMD("ver", "versioned", "1.1.0"),
		}, "bump")).To(Succeed())
	}

	BeforeEach(func() {
		ctx = context.Background()
		origin, project = GinkgoT().TempDir(), GinkgoT().TempDir()
		var err error
		repo, err = testutil.InitRepo(origin, map[string]string{
			"skills/ver/SKILL.md":   testutil.SkillMD("ver", "versioned", "1.0.0"),
			"skills/hash/SKILL.md":  testutil.SkillMD("hash", "hashed", ""),
			"skills/loose/SKILL.md": testutil.SkillMD("loose", "untracked", ""),
		})
		Expect(err).NotTo(HaveOccurred())
		originURL = testutil.FileURL(origin)
		manager = source.NewManager(GinkgoT().TempDir())
		lockfile, err = lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		installer = &install.Installer{Target: install.Target{Scope: agent.ScopeProject, ProjectRoot: project}, Lock: lockfile, Registry: agent.NewRegistry(nil)}

		installSkill("ver", lock.TrackVersion)
		installSkill("hash", lock.TrackHash)
		installSkill("loose", lock.TrackNone)
	})

	It("skips untracked skills", func() {
		// when
		statuses := update.Check(ctx, manager, installer)

		// then
		Expect(statuses).To(HaveLen(2))
	})

	It("reports nothing when upstream is unchanged", func() {
		// when
		statuses := update.Check(ctx, manager, installer)

		// then
		for _, status := range statuses {
			Expect(status.Err).NotTo(HaveOccurred())
			Expect(status.Available).To(BeFalse())
		}
	})

	Context("when upstream has a version bump and a content change", func() {
		BeforeEach(func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/ver/SKILL.md":   testutil.SkillMD("ver", "versioned", "1.1.0"),
				"skills/hash/extra.md":  "new file",
				"skills/loose/SKILL.md": testutil.SkillMD("loose", "changed", ""),
			}, "bump")).To(Succeed())
		})

		It("detects the version bump", func() {
			// when
			status := checkSkill("ver")

			// then
			Expect(status.Available).To(BeTrue())
			Expect(status.Current).To(Equal("1.0.0"))
			Expect(status.Latest).To(Equal("1.1.0"))
		})

		It("detects the content change", func() {
			// when
			status := checkSkill("hash")

			// then
			Expect(status.Available).To(BeTrue())
		})

		It("applies the version bump", func() {
			// given
			status := checkSkill("ver")

			// when
			_, err := update.Apply(installer, status)

			// then
			Expect(err).NotTo(HaveOccurred())
			stored, _ := lockfile.Get("ver")
			Expect(stored.Version).To(Equal("1.1.0"))
		})

		It("applies the content change", func() {
			// given
			status := checkSkill("hash")

			// when
			_, err := update.Apply(installer, status)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(filepath.Join(project, ".claude", "skills", "hash", "extra.md")).To(BeAnExistingFile())
		})

		It("reports nothing once the updates are applied", func() {
			// given
			statuses := update.Check(ctx, manager, installer)
			for _, name := range []string{"ver", "hash"} {
				_, err := update.Apply(installer, statusFor(statuses, name))
				Expect(err).NotTo(HaveOccurred())
			}

			// when
			rechecked := update.Check(ctx, manager, installer)

			// then
			for _, status := range rechecked {
				Expect(status.Available).To(BeFalse())
			}
		})
	})

	It("keeps the bundles of updated skills", func() {
		// given
		editEntry("ver", func(entry *lock.Entry) { entry.Bundles = []string{"go"} })
		bump()
		status := checkSkill("ver")

		// when
		updated, err := update.Apply(installer, status)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Bundles).To(Equal([]string{"go"}))
		stored, _ := lockfile.Get("ver")
		Expect(stored.Bundles).To(Equal([]string{"go"}))
	})

	It("does not replace directories outside the project through a symlink", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		// A tampered lockfile without a hash bypasses the local-changes check;
		// the symlinked skills directory must still stop the update.
		victim := GinkgoT().TempDir()
		Expect(testutil.WriteFiles(victim, map[string]string{"important/data.txt": "keep"})).To(Succeed())
		Expect(os.RemoveAll(filepath.Join(project, ".claude", "skills"))).To(Succeed())
		Expect(os.Symlink(victim, filepath.Join(project, ".claude", "skills"))).To(Succeed())
		lockfile.Upsert(lock.Entry{Name: "important", Source: originURL, Path: "skills/hash", Agents: []string{"claude-code"}, Tracking: lock.TrackHash})
		status := checkSkill("important")
		Expect(status.Available).To(BeTrue())

		// when
		_, err := update.Apply(installer, status)

		// then
		Expect(err).To(MatchError(ContainSubstring("symlink")))
		Expect(filepath.Join(victim, "important", "data.txt")).To(BeAnExistingFile())
	})

	It("reports skills removed upstream", func() {
		// given
		worktree, _ := repo.Worktree()
		_, err := worktree.Remove("skills/ver/SKILL.md")
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.Commit(repo, origin, nil, "remove")).To(Succeed())

		// when
		status := checkSkill("ver")

		// then
		Expect(status.Err).To(HaveOccurred())
	})

	It("reports a skill whose SKILL.md upstream cannot be parsed", func() {
		// given
		Expect(testutil.Commit(repo, origin, map[string]string{"skills/ver/SKILL.md": "---\nname: [unclosed\n---\n"}, "break")).To(Succeed())

		// when
		status := checkSkill("ver")

		// then
		Expect(status.Err).To(MatchError(ContainSubstring("skills/ver/SKILL.md in ")))
		Expect(status.Err).To(MatchError(ContainSubstring("has invalid frontmatter: yaml: line 1: did not find expected ',' or ']'")))
		Expect(status.Err.Error()).NotTo(ContainSubstring("no longer found"))
	})

	Context("with a pinned skill and a newer version upstream", func() {
		BeforeEach(func() {
			editEntry("ver", pin)
			bump()
		})

		It("still reports the newer version", func() {
			// when
			status := checkSkill("ver")

			// then
			Expect(status.Available).To(BeTrue(), "pinned skills still report newer versions")
		})

		It("refuses to update the skill", func() {
			// given
			status := checkSkill("ver")

			// when
			_, err := update.Apply(installer, status)

			// then
			Expect(err).To(MatchError(update.ErrPinned))
		})

		It("updates the skill when it is unpinned", func() {
			// given
			status := checkSkill("ver")

			// when
			unpinned, err := update.Unpin(installer, status)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(unpinned.Reinstalled).To(BeTrue())
			Expect(unpinned.Entry.Pinned).To(BeFalse())
			Expect(unpinned.Entry.Version).To(Equal("1.1.0"))
		})
	})

	It("unpins skills that are already at the latest version", func() {
		// given
		editEntry("ver", pin)
		status := checkSkill("ver")

		// when
		unpinned, err := update.Unpin(installer, status)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(unpinned.Reinstalled).To(BeFalse())
		stored, _ := lockfile.Get("ver")
		Expect(stored.Pinned).To(BeFalse())
		Expect(stored.Version).To(Equal("1.0.0"))
	})

	Context("with a pinned skill changed upstream without a version bump", func() {
		BeforeEach(func() {
			editEntry("ver", pin)
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/ver/fix.md": "fixed"}, "fix")).To(Succeed())
		})

		It("reports no update", func() {
			// when
			status := checkSkill("ver")

			// then
			Expect(status.Available).To(BeFalse(), "the version did not change")
		})

		It("reports that unpinning changes the skill", func() {
			// given
			status := checkSkill("ver")

			// when
			changes := status.UnpinChanges()

			// then
			Expect(changes).To(BeTrue())
		})

		It("reinstalls the skill when it is unpinned", func() {
			// given
			status := checkSkill("ver")

			// when
			unpinned, err := update.Unpin(installer, status)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(unpinned.Reinstalled).To(BeTrue())
			Expect(filepath.Join(project, ".claude", "skills", "ver", "fix.md")).To(BeAnExistingFile())
		})
	})

	Context("with a skill pinned at a version newer than upstream", func() {
		BeforeEach(func() {
			editEntry("ver", func(entry *lock.Entry) { entry.Pinned, entry.Version = true, "2.0.0" })
		})

		It("reports no update", func() {
			// when
			status := checkSkill("ver")

			// then
			Expect(status.Available).To(BeFalse())
		})

		It("reports that unpinning changes the skill", func() {
			// given
			status := checkSkill("ver")

			// when
			changes := status.UnpinChanges()

			// then
			Expect(changes).To(BeTrue())
		})

		It("reinstalls the older upstream version when it is unpinned", func() {
			// given
			status := checkSkill("ver")

			// when
			unpinned, err := update.Unpin(installer, status)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(unpinned.Reinstalled).To(BeTrue())
			Expect(unpinned.Entry.Version).To(Equal("1.0.0"))
		})
	})

	It("refuses to apply when no update is available", func() {
		// given
		status := checkSkill("ver")

		// when
		_, err := update.Apply(installer, status)

		// then
		Expect(err).To(HaveOccurred())
	})

	Context("with a locally modified skill", func() {
		BeforeEach(func() {
			installed := filepath.Join(project, ".claude", "skills", "ver", "SKILL.md")
			Expect(os.WriteFile(installed, []byte(testutil.SkillMD("ver", "edited", "1.0.0")), 0o644)).To(Succeed())
		})

		It("flags the skill as modified", func() {
			// when
			status := checkSkill("ver")

			// then
			Expect(status.Modified).To(BeTrue())
			Expect(status.Available).To(BeFalse())
		})

		It("flags the skill as modified when an update is available", func() {
			// given
			bump()

			// when
			status := checkSkill("ver")

			// then
			Expect(status.Modified).To(BeTrue())
			Expect(status.Available).To(BeTrue())
		})

		It("does not flag unmodified skills", func() {
			// given
			bump()

			// when
			status := checkSkill("hash")

			// then
			Expect(status.Modified).To(BeFalse())
		})
	})

	It("keeps agents that are unknown on this machine", func() {
		// given
		editEntry("ver", func(entry *lock.Entry) { entry.Agents = append(entry.Agents, "teammates-agent") })
		bump()
		status := checkSkill("ver")

		// when
		updated, err := update.Apply(installer, status)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.Agents).To(Equal([]string{"claude-code", "teammates-agent"}))
		Expect(updated.Version).To(Equal("1.1.0"))
		stored, _ := lockfile.Get("ver")
		Expect(stored.Agents).To(ContainElement("teammates-agent"))
	})

	It("fails clearly when none of the agents are known", func() {
		// given
		editEntry("ver", func(entry *lock.Entry) { entry.Agents = []string{"teammates-agent"} })
		bump()
		status := checkSkill("ver")

		// when
		_, err := update.Apply(installer, status)

		// then
		Expect(err).To(MatchError(ContainSubstring("known on this machine")))
	})

	It("keeps the directory name of an adopted skill", func() {
		// given
		Expect(installer.Uninstall("ver")).To(Succeed())
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/My Ver/SKILL.md": testutil.SkillMD("ver", "versioned", "1.0.0"),
		})).To(Succeed())
		found := installer.Unmanaged()
		Expect(found).To(HaveLen(1))
		upstream, checkout := upstreamSkill("ver")
		_, err := installer.Adopt(install.AdoptRequest{Found: found[0], Checkout: checkout, Upstream: &upstream, Tracking: lock.TrackVersion})
		Expect(err).NotTo(HaveOccurred())
		bump()
		status := checkSkill("My Ver")

		// when
		_, err = update.Apply(installer, status)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(lockfile.Skills).To(ConsistOf(
			HaveField("Name", "My Ver"),
			HaveField("Name", "hash"),
			HaveField("Name", "loose"),
		))
		Expect(filepath.Join(project, ".claude", "skills", "ver")).NotTo(BeAnExistingFile())
		data, _ := os.ReadFile(filepath.Join(project, ".claude", "skills", "My Ver", "SKILL.md"))
		Expect(string(data)).To(ContainSubstring("1.1.0"))
	})
})
