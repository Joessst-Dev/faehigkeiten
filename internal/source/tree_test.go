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
	It("returns the git tree hash of a skill directory at the checked out commit", func() {
		origin := filepath.Join(GinkgoT().TempDir(), "origin")
		repo, err := testutil.InitRepo(origin, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "PDF", ""),
			"README.md":           "x",
		})
		Expect(err).NotTo(HaveOccurred())
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		c, err := repo.CommitObject(head.Hash())
		Expect(err).NotTo(HaveOccurred())
		root, err := c.Tree()
		Expect(err).NotTo(HaveOccurred())
		sub, err := root.Tree("skills/pdf")
		Expect(err).NotTo(HaveOccurred())

		m := source.NewManager(GinkgoT().TempDir())
		co, err := m.Fetch(context.Background(), testutil.FileURL(origin), "", false)
		Expect(err).NotTo(HaveOccurred())
		Expect(m.TreeHash(co, "skills/pdf")).To(Equal(sub.Hash.String()))
		Expect(m.TreeHash(co, "")).To(Equal(root.Hash.String()))
		Expect(m.TreeHash(co, "missing")).To(BeEmpty())
		later := &source.Checkout{URL: co.URL, Ref: co.Ref, Commit: co.Commit}
		Expect(m.TreeHash(later, "skills/pdf")).To(Equal(sub.Hash.String()), "found in the cached clone")

		gone := *co
		gone.Commit = plumbing.ZeroHash.String()
		Expect(m.TreeHash(&gone, "skills/pdf")).To(BeEmpty())
		local, err := m.Fetch(context.Background(), origin, "", false)
		Expect(err).NotTo(HaveOccurred())
		Expect(m.TreeHash(local, "skills/pdf")).To(BeEmpty(), "the skills CLI hashes the content of local skills")
	})
})
