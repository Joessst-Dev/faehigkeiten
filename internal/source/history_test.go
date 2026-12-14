package source_test

import (
	"context"
	"os"
	"path/filepath"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Versions", func() {
	var (
		ctx     context.Context
		manager *source.Manager
		origin  string
		repo    *git.Repository
		// commits maps a label to the commit made for it.
		commits map[string]string
	)

	commit := func(label string, files map[string]string) {
		Expect(testutil.Commit(repo, origin, files, label)).To(Succeed())
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		commits[label] = head.Hash().String()
	}

	BeforeEach(func() {
		ctx = context.Background()
		manager = source.NewManager(GinkgoT().TempDir())
		origin = GinkgoT().TempDir()
		commits = map[string]string{}
		var err error
		repo, err = testutil.InitRepo(origin, map[string]string{"README.md": "x"})
		Expect(err).NotTo(HaveOccurred())
		commit("1.0.0", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "1.0.0")})
		commit("fix", map[string]string{"skills/a/run.sh": "echo fixed"})
		commit("other", map[string]string{"skills/b/SKILL.md": testutil.SkillMD("b", "d", "9.0.0")})
		commit("1.1.0", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "1.1.0")})
		commit("unversioned", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "")})
		commit("2.0.0", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "2.0.0")})
	})

	It("lists every version newest first with its last commit", func() {
		// when
		versions, err := manager.Versions(ctx, testutil.FileURL(origin), "", "skills/a", true)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(versionsWithCommits(versions)).To(Equal([]string{
			"2.0.0@" + commits["2.0.0"],
			"1.1.0@" + commits["1.1.0"],
			"1.0.0@" + commits["fix"],
		}))
	})

	It("marks the version at the tip as the latest", func() {
		// when
		versions, err := manager.Versions(ctx, testutil.FileURL(origin), "", "skills/a", true)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(versions[0].Latest).To(BeTrue())
		Expect(versions[1].Latest).To(BeFalse())
	})

	It("marks no version as the latest when the tip no longer declares one", func() {
		// given
		url := testutil.FileURL(origin)
		_, err := manager.Versions(ctx, url, "", "skills/a", true)
		Expect(err).NotTo(HaveOccurred())
		commit("dropped", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "")})

		// when
		versions, err := manager.Versions(ctx, url, "", "skills/a", true)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(versions[0].Version).To(Equal("2.0.0"))
		Expect(versions[0].Latest).To(BeFalse(), "the tip no longer declares a version")
	})

	It("sees new versions after an update", func() {
		// given
		url := testutil.FileURL(origin)
		_, err := manager.Versions(ctx, url, "", "skills/a", true)
		Expect(err).NotTo(HaveOccurred())
		commit("3.0.0", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "3.0.0")})

		// when
		versions, err := manager.Versions(ctx, url, "", "skills/a", true)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(versions[0].Version).To(Equal("3.0.0"))
	})

	It("reads the history of a local repository", func() {
		// when
		versions, err := manager.Versions(ctx, filepath.Join(origin, "skills"), "", "a", true)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(versions).To(HaveLen(3))
		Expect(versions[2].Commit).To(Equal(commits["fix"]))
	})

	Describe("FetchCommit", func() {
		It("writes the tree of an older commit", func() {
			// when
			checkout, err := manager.FetchCommit(ctx, testutil.FileURL(origin), "", commits["fix"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(checkout.Commit).To(Equal(commits["fix"]))
			Expect(checkout.Ref).To(Equal("master"))
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "skills", "a", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
			Expect(filepath.Join(checkout.Dir, "skills", "a", "run.sh")).To(BeAnExistingFile())
		})

		It("writes only the skill of the commit", func() {
			// when
			checkout, err := manager.FetchCommit(ctx, testutil.FileURL(origin), "", commits["fix"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(filepath.Join(checkout.Dir, "README.md")).NotTo(BeAnExistingFile(), "only the skill is written")
			Expect(filepath.Join(checkout.Dir, "skills", "b")).NotTo(BeAnExistingFile())
		})

		It("reuses the tree it wrote for a commit", func() {
			// given
			url := testutil.FileURL(origin)
			first, err := manager.FetchCommit(ctx, url, "", commits["fix"], "skills/a")
			Expect(err).NotTo(HaveOccurred())

			// when
			again, err := manager.FetchCommit(ctx, url, "", commits["fix"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(again.Dir).To(Equal(first.Dir))
		})

		It("writes the license files of the repository root", func() {
			// given
			Expect(testutil.WriteFiles(origin, map[string]string{"LICENSE": "MIT", "COPYING": "GPL", "LICENSE-THIRD-PARTY": "other"})).To(Succeed())
			Expect(os.Chmod(filepath.Join(origin, "COPYING"), 0o755)).To(Succeed())
			commit("license", nil)

			// when
			checkout, err := manager.FetchCommit(ctx, testutil.FileURL(origin), "", commits["license"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "LICENSE"))).To(BeEquivalentTo("MIT"))
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "COPYING"))).To(BeEquivalentTo("GPL"), "executable license files too")
			Expect(filepath.Join(checkout.Dir, "LICENSE-THIRD-PARTY")).NotTo(BeAnExistingFile())
			Expect(filepath.Join(checkout.Dir, "README.md")).NotTo(BeAnExistingFile())
		})

		Describe("trees cached by older versions", func() {
			var url, legacy string

			BeforeEach(func() {
				var err error
				url, err = source.Normalize(testutil.FileURL(origin))
				Expect(err).NotTo(HaveOccurred())
				legacy = manager.CachePath(url, commits["fix"]+":skills/a")
				Expect(testutil.WriteFiles(legacy, map[string]string{"skills/a/SKILL.md": "old tree"})).To(Succeed())
			})

			It("replaces them", func() {
				// when
				checkout, err := manager.FetchCommit(ctx, url, "master", commits["fix"], "skills/a")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(checkout.Dir).NotTo(Equal(legacy))
				Expect(legacy).NotTo(BeAnExistingFile())
			})

			It("uses them when the history is unavailable", func() {
				// given
				Expect(os.RemoveAll(origin)).To(Succeed())

				// when
				checkout, err := manager.FetchCommit(ctx, url, "master", commits["fix"], "skills/a")

				// then
				Expect(err).NotTo(HaveOccurred())
				Expect(checkout.Dir).To(Equal(legacy))
			})
		})

		It("fetches commits newer than the cached history", func() {
			// given
			url := testutil.FileURL(origin)
			_, err := manager.FetchCommit(ctx, url, "", commits["1.0.0"], "skills/a")
			Expect(err).NotTo(HaveOccurred())
			commit("3.0.0", map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "d", "3.0.0")})

			// when
			checkout, err := manager.FetchCommit(ctx, url, "", commits["3.0.0"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "skills", "a", "SKILL.md"))).To(ContainSubstring("version: 3.0.0"))
		})

		It("resolves skills relative to a local directory", func() {
			// when
			checkout, err := manager.FetchCommit(ctx, filepath.Join(origin, "skills"), "", commits["1.1.0"], "a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "a", "SKILL.md"))).To(ContainSubstring("version: 1.1.0"))
		})

		It("keeps the versions it has when updating the history fails", func() {
			// given
			upstream := GinkgoT().TempDir()
			Expect(os.CopyFS(upstream, os.DirFS(origin))).To(Succeed())
			url := testutil.FileURL(upstream)
			_, err := manager.Versions(ctx, url, "", "skills/a", true)
			Expect(err).NotTo(HaveOccurred())
			Expect(os.RemoveAll(upstream)).To(Succeed())

			// when
			versions, err := manager.Versions(ctx, url, "", "skills/a", true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(versions).To(HaveLen(3))
		})

		It("shares the history of the default branch with its name", func() {
			// given
			url := testutil.FileURL(origin)
			_, err := manager.Versions(ctx, url, "", "skills/a", true)
			Expect(err).NotTo(HaveOccurred())

			// when
			_, err = manager.FetchCommit(ctx, url, "master", commits["1.1.0"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(filepath.Glob(filepath.Join(manager.CacheDir, "repos", "*.history"))).To(HaveLen(1))
		})

		It("reuses cached trees without the history", func() {
			// given
			upstream := GinkgoT().TempDir()
			Expect(os.CopyFS(upstream, os.DirFS(origin))).To(Succeed())
			url := testutil.FileURL(upstream)
			first, err := manager.FetchCommit(ctx, url, "master", commits["fix"], "skills/a")
			Expect(err).NotTo(HaveOccurred())
			histories, _ := filepath.Glob(filepath.Join(manager.CacheDir, "repos", "*.history"))
			for _, history := range histories {
				Expect(os.RemoveAll(history)).To(Succeed())
			}
			Expect(os.RemoveAll(upstream)).To(Succeed())

			// when
			again, err := manager.FetchCommit(ctx, url, "master", commits["fix"], "skills/a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(again).To(Equal(first))
		})

		It("reads pinned commits of a local repository on another branch", func() {
			// given
			worktree, err := repo.Worktree()
			Expect(err).NotTo(HaveOccurred())
			Expect(worktree.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName("feature"), Create: true})).To(Succeed())

			// when
			checkout, err := manager.FetchCommit(ctx, filepath.Join(origin, "skills"), "master", commits["1.1.0"], "a")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(checkout.Ref).To(Equal("master"))
			Expect(os.ReadFile(filepath.Join(checkout.Dir, "a", "SKILL.md"))).To(ContainSubstring("version: 1.1.0"))
		})

		It("rejects invalid commits", func() {
			// when
			_, err := manager.FetchCommit(ctx, testutil.FileURL(origin), "", "nope", "skills/a")

			// then
			Expect(err).To(MatchError(ContainSubstring("invalid commit")))
		})
	})
})

// versionsWithCommits returns the versions as "version@commit".
func versionsWithCommits(versions []source.Version) []string {
	var labels []string
	for _, version := range versions {
		labels = append(labels, version.Version+"@"+version.Commit)
	}
	return labels
}
