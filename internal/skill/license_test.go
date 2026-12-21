package skill_test

import (
	"os"
	"path/filepath"
	"runtime"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

const (
	mitText    = "MIT License\n\nCopyright (c) 2026 me\n\nPermission is hereby granted, free of charge, to any person obtaining a copy\n...\nThe above copyright notice and this permission notice shall be included in all\ncopies or substantial portions of the Software.\n"
	apacheText = "                                 Apache License\n                           Version 2.0, January 2004\n"
	// gpl3Text has the passages of the GPL that name the AGPL and LGPL.
	gpl3Text = "                    GNU GENERAL PUBLIC LICENSE\n                       Version 3, 29 June 2007\n\n" +
		" Copyright (C) 2007 Free Software Foundation, Inc. <https://fsf.org/>\n\n                            Preamble\n\n" +
		"  13. Use with the GNU Affero General Public License.\n\n  Notwithstanding any other provision of this License, you have\n" +
		"permission to link or combine any covered work with a work licensed\nunder version 3 of the GNU Affero General Public License ...\n\n" +
		"consider it more useful to permit linking proprietary applications with\nthe library.  If this is what you want to do, use the GNU Lesser General\n" +
		"Public License instead of this License.  But first, please read\n<https://www.gnu.org/licenses/why-not-lgpl.html>.\n"
)

func skillMD(license string) string {
	return "---\nname: pdf\ndescription: PDFs\nlicense: " + license + "\n---\n"
}

var _ = Describe("Identify", func() {
	DescribeTable("recognises well-known licenses",
		func(text, want string) {
			// when
			identified := skill.Identify(text)

			// then
			Expect(identified).To(Equal(want))
		},
		Entry("MIT", mitText, "MIT"),
		Entry("Apache", apacheText, "Apache-2.0"),
		Entry("GPL-3.0", "GNU GENERAL PUBLIC LICENSE\n Version 3, 29 June 2007", "GPL-3.0"),
		Entry("GPL-3.0 mentioning the AGPL and LGPL", gpl3Text, "GPL-3.0"),
		Entry("LGPL-3.0", "GNU LESSER GENERAL PUBLIC LICENSE\nVersion 3, 29 June 2007\n... the GNU General Public License ...", "LGPL-3.0"),
		Entry("AGPL-3.0", "GNU AFFERO GENERAL PUBLIC LICENSE\nVersion 3, 19 November 2007", "AGPL-3.0"),
		Entry("BSD-3-Clause", "Redistribution and use in source and binary forms ... Neither the name of", "BSD-3-Clause"),
		Entry("BSD-2-Clause", "Redistribution and use in source and binary forms, with or without", "BSD-2-Clause"),
		Entry("MIT quoting bundled licenses", mitText+"\nThird-party code:\n Apache License\n Version 2.0\n GNU General Public License, version 2\n", "MIT"),
		Entry("unknown", "All rights reserved.", ""),
	)
})

var _ = Describe("license detection", func() {
	var root, dir string

	BeforeEach(func() {
		root = GinkgoT().TempDir()
		dir = filepath.Join(root, "skills", "pdf")
	})

	resolve := func() skill.License {
		found, err := skill.Discover(root)
		Expect(err).NotTo(HaveOccurred())
		Expect(found.Skills).To(HaveLen(1))
		return found.Skills[0].License
	}

	It("prefers an SPDX identifier in the frontmatter and its license file", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{"skills/pdf/SKILL.md": skillMD("mit"), "LICENSE": mitText})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "MIT", File: "LICENSE"}))
	})

	It("drops license files of another license than the declared one", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{"skills/pdf/SKILL.md": skillMD("MIT"), "LICENSE": apacheText})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "MIT"}))
	})

	It("passes over a contradicting skill license file for a matching repository one", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md": skillMD("GPL-3.0-or-later"),
			"skills/pdf/LICENSE":  apacheText,
			"COPYING":             gpl3Text,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "GPL-3.0-or-later", File: "COPYING"}))
	})

	It("identifies a license file the frontmatter names", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md":    skillMD("LICENSE.txt"),
			"skills/pdf/LICENSE.txt": mitText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "MIT", File: "skills/pdf/LICENSE.txt"}))
	})

	It("identifies a repository license file the frontmatter names", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md": skillMD("LICENSE.txt"),
			"LICENSE":             mitText,
			"LICENSE.txt":         apacheText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "Apache-2.0", File: "LICENSE.txt"}))
	})

	It("reads a license file with another name that the frontmatter names", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md":    skillMD("LICENSE-MIT"),
			"skills/pdf/LICENSE-MIT": mitText,
			"LICENSE":                apacheText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "MIT", File: "skills/pdf/LICENSE-MIT"}))
	})

	DescribeTable("reads SPDX expressions",
		func(field, want string) {
			// given
			Expect(testutil.WriteFiles(root, map[string]string{"skills/pdf/SKILL.md": skillMD(field)})).To(Succeed())

			// when
			license := resolve()

			// then
			Expect(license.ID).To(Equal(want))
		},
		Entry("in parentheses", "(MIT OR Apache-2.0)", "(MIT OR Apache-2.0)"),
		Entry("with lower-case operators", "mit or apache-2.0", "MIT OR Apache-2.0"),
		Entry("with an exception", "GPL-2.0-only WITH Classpath-exception-2.0", "GPL-2.0-only WITH Classpath-exception-2.0"),
	)

	DescribeTable("keeps fields that are no expression as written",
		func(field string) {
			// given
			Expect(testutil.WriteFiles(root, map[string]string{
				"skills/pdf/SKILL.md": skillMD(field),
				"LICENSE":             apacheText,
			})).To(Succeed())

			// when
			license := resolve()

			// then
			Expect(license.ID).To(Equal("Apache-2.0"), "the license file decides")
		},
		Entry("ending in an operator", "MIT OR"),
		Entry("with words as operands", "MIT or later"),
	)

	It("identifies the file a frontmatter sentence points to", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md":    skillMD("Complete terms in LICENSE.txt"),
			"skills/pdf/LICENSE.txt": apacheText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "Apache-2.0", File: "skills/pdf/LICENSE.txt"}))
	})

	Context("with a frontmatter sentence and a license file that is not a known license", func() {
		BeforeEach(func() {
			Expect(testutil.WriteFiles(root, map[string]string{
				"skills/pdf/SKILL.md":    skillMD("Proprietary. LICENSE.txt has complete terms"),
				"skills/pdf/LICENSE.txt": "All rights reserved.",
			})).To(Succeed())
		})

		It("keeps the sentence and the file", func() {
			// when
			license := resolve()

			// then
			Expect(license.ID).To(Equal("Proprietary. LICENSE.txt has complete terms"))
			Expect(license.File).To(Equal("skills/pdf/LICENSE.txt"))
		})

		It("labels the license with the first sentence", func() {
			// given
			license := resolve()

			// when
			label := license.Label()

			// then
			Expect(label).To(Equal("Proprietary"))
		})
	})

	It("prefers the skill's license file over the repository's", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "", ""),
			"skills/pdf/COPYING":  apacheText,
			"LICENSE":             mitText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "Apache-2.0", File: "skills/pdf/COPYING"}))
	})

	It("falls back to the repository's license file", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{
			"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "", ""),
			"license.md":          mitText,
		})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license).To(Equal(skill.License{ID: "MIT", File: "license.md"}))
	})

	Context("with a license file that is not a known license", func() {
		BeforeEach(func() {
			Expect(testutil.WriteFiles(root, map[string]string{
				"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "", ""),
				"LICENSE":             "All rights reserved.",
			})).To(Succeed())
		})

		It("leaves the ID empty", func() {
			// when
			license := resolve()

			// then
			Expect(license.ID).To(BeEmpty())
		})

		It("labels the license as custom", func() {
			// given
			license := resolve()

			// when
			label := license.Label()

			// then
			Expect(label).To(Equal("custom"))
		})
	})

	It("reports no license", func() {
		// given
		Expect(testutil.WriteFiles(root, map[string]string{"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "", "")})).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license.Label()).To(BeEmpty())
	})

	It("ignores symlinked license files", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		secret := filepath.Join(GinkgoT().TempDir(), "secret")
		Expect(os.WriteFile(secret, []byte(mitText), 0o644)).To(Succeed())
		Expect(testutil.WriteFiles(root, map[string]string{"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "", "")})).To(Succeed())
		Expect(os.Symlink(secret, filepath.Join(dir, "LICENSE"))).To(Succeed())

		// when
		license := resolve()

		// then
		Expect(license.Label()).To(BeEmpty())
	})
})

var _ = Describe("ReadLicenseText", func() {
	It("keeps lines but strips control characters", func() {
		// given
		licensePath := filepath.Join(GinkgoT().TempDir(), "LICENSE")
		Expect(os.WriteFile(licensePath, []byte("MIT\x1b[2J License\r\n\n\tindented\n"), 0o644)).To(Succeed())

		// when
		text, err := skill.ReadLicenseText(licensePath)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(text).To(Equal("MIT [2J License\n\n    indented\n"))
	})
})
