package tui

import (
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

var _ = Describe("parseRefs", func() {
	It("reads parents as refsText writes them", func() {
		// given
		refs := []config.BundleRef{
			{Bundle: "base"},
			{Source: "https://github.com/owner/repo", Ref: "v2", Bundle: "lint"},
			{Source: "https://github.com/owner/repo", Bundle: "go"},
		}

		// when
		parsed, err := parseRefs(refsText(refs), nil)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(parsed).To(Equal(refs))
	})

	DescribeTable("splits a branch or tag off the source",
		func(text string, want config.BundleRef) {
			// when
			parsed, err := parseRefs(text, nil)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(parsed).To(Equal([]config.BundleRef{want}))
		},
		Entry("owner/repo", "owner/repo@v2#lint", config.BundleRef{Source: "https://github.com/owner/repo", Ref: "v2", Bundle: "lint"}),
		Entry("a branch with a slash", "owner/repo@release/v2", config.BundleRef{Source: "https://github.com/owner/repo", Ref: "release/v2"}),
		Entry("an https URL", "https://example.com/o/r@v2#go", config.BundleRef{Source: "https://example.com/o/r", Ref: "v2", Bundle: "go"}),
		Entry("git@host:path", "git@example.com:o/r#go", config.BundleRef{Source: "git@example.com:o/r", Bundle: "go"}),
		Entry("git@host:path at a tag", "git@example.com:o/r@v2#go", config.BundleRef{Source: "git@example.com:o/r", Ref: "v2", Bundle: "go"}),
	)
})
