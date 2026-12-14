package source_test

import (
	"context"
	"path/filepath"

	"github.com/go-git/go-git/v5/plumbing"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("TreeHash", func() {
	var (
		origin    string
		rootHash  string
		skillHash string
		manager   *source.Manager
		checkout  *source.Checkout
	)

	BeforeEach(func() {
		origin = filepath.Join(GinkgoT().TempDir(), "origin")
		repo, err := testutil.InitRepo(origin, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "PDF", ""),
			"README.md":           "x",
		})
		Expect(err).NotTo(HaveOccurred())
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		commit, err := repo.CommitObject(head.Hash())
		Expect(err).NotTo(HaveOccurred())
		root, err := commit.Tree()
		Expect(err).NotTo(HaveOccurred())
		subtree, err := root.Tree("skills/pdf")
		Expect(err).NotTo(HaveOccurred())
		rootHash, skillHash = root.Hash.String(), subtree.Hash.String()

		manager = source.NewManager(GinkgoT().TempDir())
		checkout, err = manager.Fetch(context.Background(), testutil.FileURL(origin), "", false)
		Expect(err).NotTo(HaveOccurred())
	})

	It("returns the git tree hash of a skill directory at the checked out commit", func() {
		// when
		hash := manager.TreeHash(checkout, "skills/pdf")

		// then
		Expect(hash).To(Equal(skillHash))
	})

	It("returns the git tree hash of the root for an empty path", func() {
		// when
		hash := manager.TreeHash(checkout, "")

		// then
		Expect(hash).To(Equal(rootHash))
	})

	It("returns nothing for a missing directory", func() {
		// when
		hash := manager.TreeHash(checkout, "missing")

		// then
		Expect(hash).To(BeEmpty())
	})

	It("finds the commit in the cached clone of a checkout without a directory", func() {
		// given
		later := &source.Checkout{URL: checkout.URL, Ref: checkout.Ref, Commit: checkout.Commit}

		// when
		hash := manager.TreeHash(later, "skills/pdf")

		// then
		Expect(hash).To(Equal(skillHash), "found in the cached clone")
	})

	It("returns nothing for a commit no clone has", func() {
		// given
		gone := *checkout
		gone.Commit = plumbing.ZeroHash.String()

		// when
		hash := manager.TreeHash(&gone, "skills/pdf")

		// then
		Expect(hash).To(BeEmpty())
	})

	It("returns nothing for local sources", func() {
		// given
		local, err := manager.Fetch(context.Background(), origin, "", false)
		Expect(err).NotTo(HaveOccurred())

		// when
		hash := manager.TreeHash(local, "skills/pdf")

		// then
		Expect(hash).To(BeEmpty(), "the skills CLI hashes the content of local skills")
	})
})
