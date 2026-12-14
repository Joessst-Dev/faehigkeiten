package source_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

	"github.com/go-git/go-git/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Normalize", func() {
	DescribeTable("remote inputs",
		func(input, want string) {
			// when
			normalized, err := source.Normalize(input)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(normalized).To(Equal(want))
		},
		Entry("shorthand", "anthropics/skills", "https://github.com/anthropics/skills"),
		Entry("github host", "github.com/anthropics/skills.git", "https://github.com/anthropics/skills"),
		Entry("https", "https://gitlab.com/a/b/", "https://gitlab.com/a/b"),
		Entry("ssh", "git@github.com:a/b.git", "git@github.com:a/b.git"),
		Entry("file url", "file:///tmp/x", "file:///tmp/x"),
	)

	It("resolves local directories to absolute paths", func() {
		// given
		dir := GinkgoT().TempDir()

		// when
		normalized, err := source.Normalize(dir)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(source.IsLocal(normalized)).To(BeTrue())
	})

	DescribeTable("rejects unencrypted URLs",
		func(input string) {
			// when
			_, err := source.Normalize(input)

			// then
			Expect(err).To(MatchError(ContainSubstring("insecure")))
		},
		Entry("http", "http://example.com/skills.git"),
		Entry("git protocol", "git://example.com/skills.git"),
	)

	DescribeTable("rejects garbage",
		func(input string) {
			// when
			_, err := source.Normalize(input)

			// then
			Expect(err).To(HaveOccurred())
		},
		Entry("text that is no source", "not a source"),
		Entry("blank input", "  "),
	)

	DescribeTable("DisplayName",
		func(sourceURL, want string) {
			// when
			name := source.DisplayName(sourceURL)

			// then
			Expect(name).To(Equal(want))
		},
		Entry("https", "https://github.com/anthropics/skills", "anthropics/skills"),
		Entry("ssh", "git@github.com:a/b.git", "a/b"),
	)
})

var _ = Describe("Manager", func() {
	var (
		origin  string
		repo    *git.Repository
		manager *source.Manager
		ctx     context.Context
	)

	BeforeEach(func() {
		ctx = context.Background()
		origin = GinkgoT().TempDir()
		var err error
		repo, err = testutil.InitRepo(origin, map[string]string{"skills/a/SKILL.md": testutil.SkillMD("a", "A", "1.0.0")})
		Expect(err).NotTo(HaveOccurred())
		manager = source.NewManager(GinkgoT().TempDir())
	})

	head := func() string {
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		return head.Hash().String()
	}

	It("uses local directories in place and records git metadata", func() {
		// given
		want := head()

		// when
		checkout, err := manager.Fetch(ctx, origin, "", false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(checkout.Dir).To(Equal(origin))
		Expect(checkout.Commit).To(Equal(want))
		Expect(checkout.Ref).To(Equal("master"))
	})

	Describe("SkillDir", func() {
		var checkout *source.Checkout

		BeforeEach(func() {
			if runtime.GOOS == "windows" {
				Skip("symlinks need privileges on Windows")
			}
			checkout = &source.Checkout{URL: "https://example.com/a/b", Dir: GinkgoT().TempDir()}
			Expect(testutil.WriteFiles(checkout.Dir, map[string]string{"skills/x/SKILL.md": "x"})).To(Succeed())
		})

		It("returns directories inside the checkout", func() {
			// when
			dir, err := checkout.SkillDir("skills/x")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(dir).To(Equal(filepath.Join(checkout.Dir, "skills", "x")))
		})

		It("returns the checkout itself for its root", func() {
			// when
			dir, err := checkout.SkillDir(".")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(dir).To(Equal(checkout.Dir))
		})

		It("returns directories that a symlink keeps inside the checkout", func() {
			// given
			Expect(os.Symlink("skills", filepath.Join(checkout.Dir, "alias"))).To(Succeed())

			// when
			dir, err := checkout.SkillDir("alias/x")

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(dir).To(Equal(filepath.Join(checkout.Dir, "alias", "x")))
		})

		It("rejects paths that a symlink leads outside the checkout", func() {
			// given
			outside := GinkgoT().TempDir()
			Expect(testutil.WriteFiles(outside, map[string]string{"private/SKILL.md": "secret"})).To(Succeed())
			Expect(os.Symlink(outside, filepath.Join(checkout.Dir, "escape"))).To(Succeed())

			// when
			_, err := checkout.SkillDir("escape/private")

			// then
			Expect(err).To(MatchError(ContainSubstring("outside")))
		})
	})

	It("uses plain directories without git", func() {
		// given
		dir := GinkgoT().TempDir()

		// when
		checkout, err := manager.Fetch(ctx, dir, "", false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(checkout.Commit).To(BeEmpty())
	})

	Context("with a git URL", func() {
		var url string
		BeforeEach(func() { url = testutil.FileURL(origin) })

		It("clones into the cache", func() {
			// given
			want := head()

			// when
			checkout, err := manager.Fetch(ctx, url, "", false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(checkout.Dir).To(HavePrefix(manager.CacheDir))
			Expect(checkout.Commit).To(Equal(want))
			Expect(filepath.Join(checkout.Dir, "skills", "a", "SKILL.md")).To(BeAnExistingFile())
		})

		It("reuses the cached clone without refresh", func() {
			// given
			first, err := manager.Fetch(ctx, url, "", false)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/b/SKILL.md": "x"}, "add b")).To(Succeed())

			// when
			again, err := manager.Fetch(ctx, url, "", false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(again.Commit).To(Equal(first.Commit), "cached clone is reused without refresh")
		})

		It("updates the cached clone with refresh", func() {
			// given
			_, err := manager.Fetch(ctx, url, "", false)
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/b/SKILL.md": "x"}, "add b")).To(Succeed())
			want := head()

			// when
			fresh, err := manager.Fetch(ctx, url, "", true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(fresh.Commit).To(Equal(want))
			Expect(filepath.Join(fresh.Dir, "skills", "b", "SKILL.md")).To(BeAnExistingFile())
		})

		It("updates an existing clone in place", func() {
			// given
			first, err := manager.Fetch(ctx, url, "", false)
			Expect(err).NotTo(HaveOccurred())
			marker := filepath.Join(first.Dir, ".git", "faehigkeiten-marker")
			Expect(os.WriteFile(marker, nil, 0o644)).To(Succeed())
			worktree, _ := repo.Worktree()
			_, err = worktree.Remove("skills/a/SKILL.md")
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/c/SKILL.md": "c"}, "replace a with c")).To(Succeed())
			want := head()

			// when
			fresh, err := manager.Fetch(ctx, url, "", true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(fresh.Dir).To(Equal(first.Dir))
			Expect(fresh.Commit).To(Equal(want))
			Expect(marker).To(BeAnExistingFile(), "the clone was updated, not replaced")
			Expect(filepath.Join(fresh.Dir, "skills", "c", "SKILL.md")).To(BeAnExistingFile())
			Expect(filepath.Join(fresh.Dir, "skills", "a")).NotTo(BeAnExistingFile())
			Expect(filepath.Glob(filepath.Join(manager.CacheDir, "repos", ".*tmp-*"))).To(BeEmpty())
		})

		It("keeps clones of similar URLs apart", func() {
			// given
			parent := GinkgoT().TempDir()
			_, err := testutil.InitRepo(filepath.Join(parent, "a", "b"), map[string]string{"x/SKILL.md": "one"})
			Expect(err).NotTo(HaveOccurred())
			_, err = testutil.InitRepo(filepath.Join(parent, "a_b"), map[string]string{"y/SKILL.md": "two"})
			Expect(err).NotTo(HaveOccurred())
			one, err := manager.Fetch(ctx, testutil.FileURL(filepath.Join(parent, "a", "b")), "", false)
			Expect(err).NotTo(HaveOccurred())

			// when
			two, err := manager.Fetch(ctx, testutil.FileURL(filepath.Join(parent, "a_b")), "", false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(one.Dir).NotTo(Equal(two.Dir))
			Expect(filepath.Join(two.Dir, "y", "SKILL.md")).To(BeAnExistingFile())
		})

		It("checks out a named branch", func() {
			// given
			Expect(os.WriteFile(filepath.Join(origin, ".git", "refs", "heads", "dev"), []byte(head()+"\n"), 0o644)).To(Succeed())
			defaultBranch, err := manager.Fetch(ctx, url, "", false)
			Expect(err).NotTo(HaveOccurred())

			// when
			checkout, err := manager.Fetch(ctx, url, "dev", false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(checkout.Ref).To(Equal("dev"))
			Expect(checkout.Dir).NotTo(Equal(defaultBranch.Dir), "another branch needs its own clone")
		})

		It("reuses the default-branch clone when its branch is requested by name", func() {
			// given
			defaultBranch, err := manager.Fetch(ctx, url, "", false)
			Expect(err).NotTo(HaveOccurred())
			Expect(defaultBranch.Ref).To(Equal("master"))
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/b/SKILL.md": "b"}, "add b")).To(Succeed())
			want := head()

			// when
			named, err := manager.Fetch(ctx, url, "master", true)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(named.Dir).To(Equal(defaultBranch.Dir))
			Expect(named.Commit).To(Equal(want))
			Expect(os.ReadDir(filepath.Join(manager.CacheDir, "repos"))).To(HaveLen(1), "only one clone of the repository exists")
		})

		It("checks out a tag", func() {
			// given
			tagged, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			_, err = repo.CreateTag("v1.0.0", tagged.Hash(), nil)
			Expect(err).NotTo(HaveOccurred())

			// when
			checkout, err := manager.Fetch(ctx, url, "v1.0.0", false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(checkout.Commit).To(Equal(tagged.Hash().String()))
			Expect(checkout.Ref).To(Equal("v1.0.0"), "a tag checkout records the tag, not HEAD")
		})

		It("reports unknown refs", func() {
			// when
			_, err := manager.Fetch(ctx, url, "nope", false)

			// then
			Expect(err).To(MatchError(ContainSubstring("nope")))
		})
	})
})
