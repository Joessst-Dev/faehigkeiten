package app_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"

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

var _ = Describe("Preview", func() {
	var (
		application *app.App
		base        string
		repo        string
	)

	BeforeEach(func() {
		base = GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", filepath.Join(base, "home"))
		GinkgoT().Setenv("USERPROFILE", filepath.Join(base, "home"))
		repo = filepath.Join(base, "repo")
		Expect(testutil.WriteFiles(repo, map[string]string{
			"skills/pdf-tools/SKILL.md":       testutil.SkillMD("pdf", "Work with PDFs", "1.0"),
			"skills/pdf-tools/scripts/run.sh": "#!/bin/sh\necho \x1b[31mred\n",
			"skills/other/SKILL.md":           testutil.SkillMD("other", "", ""),
			"secret.txt":                      "do not show",
		})).To(Succeed())
		var err error
		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	// previewPDF previews the skill pdf of repo without a target.
	previewPDF := func() app.Preview {
		GinkgoHelper()
		preview, err := application.PreviewSkill(context.Background(), nil, repo, "", "pdf", app.Selector{}, false)
		Expect(err).NotTo(HaveOccurred())
		return preview
	}

	It("lists the files of a skill in a source", func() {
		// when
		preview, err := application.PreviewSkill(context.Background(), nil, repo, "", "pdf", app.Selector{}, false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(preview.Skill.Name).To(Equal("pdf"))
		Expect(preview.Files).To(HaveLen(2))
		Expect(preview.Files[0].Path).To(Equal(skill.FileName))
		Expect(preview.Files[1].Path).To(Equal("scripts/run.sh"))
		Expect(preview.Size()).To(Equal(preview.Files[0].Size + preview.Files[1].Size))
		Expect(preview.Origin).To(Equal(repo))
	})

	It("reads the files of a skill in a source", func() {
		// given
		preview := previewPDF()

		// when
		text, err := preview.Read("scripts/run.sh")

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(text.Text).To(Equal("#!/bin/sh\necho  [31mred\n"))
	})

	It("finds skills by their directory name", func() {
		// when
		preview, err := application.PreviewSkill(context.Background(), nil, repo, "", "pdf-tools", app.Selector{}, false)

		// then
		Expect(err).NotTo(HaveOccurred())
		Expect(preview.Skill.Name).To(Equal("pdf"))
	})

	It("refuses files outside of the skill", func() {
		// given
		preview := previewPDF()

		// when
		_, err := preview.Read("../../secret.txt")

		// then
		Expect(err).To(MatchError(ContainSubstring("invalid file")))
	})

	It("refuses files behind symlinked directories", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		Expect(os.Symlink(repo, filepath.Join(repo, "skills", "pdf-tools", "up"))).To(Succeed())
		preview := previewPDF()

		// when
		_, err := preview.Read("up/secret.txt")

		// then
		Expect(err).To(MatchError(ContainSubstring("outside")))
	})

	Describe("pinned versions", func() {
		var (
			origin         string
			installer      *install.Installer
			sourceCheckout *source.Checkout
			ctx            = context.Background()
		)

		BeforeEach(func() {
			origin = filepath.Join(base, "origin")
			originRepo, err := testutil.InitRepo(origin, map[string]string{
				"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "First", "1.0.0"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(testutil.Commit(originRepo, origin, map[string]string{
				"skills/pdf/SKILL.md": testutil.SkillMD("pdf", "Second", "2.0.0"),
				"skills/pdf/new.md":   "added in 2.0.0",
			}, "v2")).To(Succeed())
			project := filepath.Join(base, "project")
			Expect(os.MkdirAll(project, 0o755)).To(Succeed())
			target, err := application.Target(agent.ScopeProject, project)
			Expect(err).NotTo(HaveOccurred())
			installer, err = application.Installer(target)
			Expect(err).NotTo(HaveOccurred())

			pdf, err := application.FindSkill(ctx, origin, "", "pdf", false)
			Expect(err).NotTo(HaveOccurred())
			sourceCheckout = pdf.Checkout
			request, err := application.Prepare(ctx, installer, sourceCheckout, pdf.Skill, app.Selector{Version: "1.0.0"}, true)
			Expect(err).NotTo(HaveOccurred())
			claude, _ := application.Agents.Get("claude-code")
			request.Agents, request.Tracking = []agent.Agent{claude}, lock.TrackVersion
			_, err = installer.Install(request)
			Expect(err).NotTo(HaveOccurred())
		})

		It("previews the version a pin in the target keeps", func() {
			// when
			preview, err := application.PreviewSkill(ctx, installer, origin, "", "pdf", app.Selector{}, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Version).To(Equal("1.0.0"))
			Expect(preview.Files).To(HaveLen(1))
			Expect(preview.KeptPin).To(BeTrue())
			Expect(preview.Note()).To(ContainSubstring("pinned at 1.0.0 in this target"))
			Expect(preview.SourceSkill.Version).To(Equal("2.0.0"), "installing starts from the source checkout")
			Expect(preview.Source.Commit).To(Equal(sourceCheckout.Commit))
			Expect(preview.Checkout.Commit).NotTo(Equal(sourceCheckout.Commit))
		})

		It("previews the newest version without a target", func() {
			// when
			preview, err := application.PreviewSkill(ctx, nil, origin, "", "pdf", app.Selector{}, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Version).To(Equal("2.0.0"), "no target, no pin")
			Expect(preview.Note()).To(BeEmpty())
		})

		It("previews the newest version when asked for the latest", func() {
			// when
			preview, err := application.PreviewSkill(ctx, installer, origin, "", "pdf", app.Selector{Version: app.Latest}, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Version).To(Equal("2.0.0"), "latest removes the pin")
		})

		It("previews the version installing it pins", func() {
			// when
			preview, err := application.PreviewSkill(ctx, nil, origin, "", "pdf", app.Selector{Version: "1.0.0"}, false)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Description).To(Equal("First"))
			Expect(preview.KeptPin).To(BeFalse())
			Expect(preview.Note()).To(Equal("installing pdf pins it at 1.0.0"))
		})
	})

	Describe("installed copies", func() {
		var installer *install.Installer

		BeforeEach(func() {
			project := filepath.Join(base, "project")
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
				".claude/skills/handmade/notes.md": "notes",
			})).To(Succeed())
			target, err := application.Target(agent.ScopeProject, project)
			Expect(err).NotTo(HaveOccurred())
			installer, err = application.Installer(target)
			Expect(err).NotTo(HaveOccurred())
		})

		It("previews unmanaged skills", func() {
			// given
			found := installer.Unmanaged()
			Expect(found).To(HaveLen(1))

			// when
			preview, err := app.PreviewInstalled(installer, found[0])

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Name).To(Equal("handmade"))
			Expect(preview.Files).To(HaveLen(2))
			Expect(preview.Origin).To(Equal(found[0].Dirs[0]))
		})

		It("previews installed skills", func() {
			// given
			other, err := application.FindSkill(context.Background(), repo, "", "other", false)
			Expect(err).NotTo(HaveOccurred())
			claude, ok := application.Agents.Get("claude-code")
			Expect(ok).To(BeTrue())
			entry, err := installer.Install(install.Request{Checkout: other.Checkout, Skill: other.Skill, Agents: []agent.Agent{claude}, Tracking: lock.TrackHash})
			Expect(err).NotTo(HaveOccurred())

			// when
			preview, err := app.PreviewInstalled(installer, entry)

			// then
			Expect(err).NotTo(HaveOccurred())
			Expect(preview.Skill.Name).To(Equal("other"))
			Expect(preview.Files).To(HaveLen(1))
		})
	})
})
