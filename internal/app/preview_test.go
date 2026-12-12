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
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

var _ = Describe("Preview", func() {
	var (
		a    *app.App
		base string
		repo string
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
		a, err = app.New()
		Expect(err).NotTo(HaveOccurred())
	})

	It("lists and reads the files of a skill in a source", func() {
		p, err := a.PreviewSkill(context.Background(), repo, "", "pdf")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Skill.Name).To(Equal("pdf"))
		Expect(p.Files).To(HaveLen(2))
		Expect(p.Files[0].Path).To(Equal(skill.FileName))
		Expect(p.Files[1].Path).To(Equal("scripts/run.sh"))
		Expect(p.Size()).To(Equal(p.Files[0].Size + p.Files[1].Size))
		Expect(p.Origin).To(Equal(repo))

		t, err := p.Read("scripts/run.sh")
		Expect(err).NotTo(HaveOccurred())
		Expect(t.Text).To(Equal("#!/bin/sh\necho  [31mred\n"))
	})

	It("finds skills by their directory name", func() {
		p, err := a.PreviewSkill(context.Background(), repo, "", "pdf-tools")
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Skill.Name).To(Equal("pdf"))
	})

	It("refuses files outside of the skill", func() {
		p, err := a.PreviewSkill(context.Background(), repo, "", "pdf")
		Expect(err).NotTo(HaveOccurred())
		_, err = p.Read("../../secret.txt")
		Expect(err).To(MatchError(ContainSubstring("invalid file")))
	})

	It("refuses files behind symlinked directories", func() {
		if runtime.GOOS == "windows" {
			Skip("symlinks need privileges on Windows")
		}
		Expect(os.Symlink(repo, filepath.Join(repo, "skills", "pdf-tools", "up"))).To(Succeed())
		p, err := a.PreviewSkill(context.Background(), repo, "", "pdf")
		Expect(err).NotTo(HaveOccurred())
		_, err = p.Read("up/secret.txt")
		Expect(err).To(MatchError(ContainSubstring("outside")))
	})

	It("previews installed and unmanaged skills", func() {
		project := filepath.Join(base, "project")
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
			".claude/skills/handmade/notes.md": "notes",
		})).To(Succeed())
		t, err := a.Target(agent.ScopeProject, project)
		Expect(err).NotTo(HaveOccurred())
		in, err := a.Installer(t)
		Expect(err).NotTo(HaveOccurred())
		found := in.Unmanaged()
		Expect(found).To(HaveLen(1))

		p, err := app.PreviewInstalled(in, found[0])
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Skill.Name).To(Equal("handmade"))
		Expect(p.Files).To(HaveLen(2))
		Expect(p.Origin).To(Equal(found[0].Dirs[0]))

		co, s, err := a.FindSkill(context.Background(), repo, "", "other")
		Expect(err).NotTo(HaveOccurred())
		claude, ok := a.Agents.Get("claude-code")
		Expect(ok).To(BeTrue())
		e, err := in.Install(install.Request{Checkout: co, Skill: s, Agents: []agent.Agent{claude}, Tracking: lock.TrackHash})
		Expect(err).NotTo(HaveOccurred())
		p, err = app.PreviewInstalled(in, e)
		Expect(err).NotTo(HaveOccurred())
		Expect(p.Skill.Name).To(Equal("other"))
		Expect(p.Files).To(HaveLen(1))
	})
})
