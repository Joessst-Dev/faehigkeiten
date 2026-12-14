package tui

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/go-git/go-git/v5"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/testutil"
)

// driver feeds messages into the model and runs the resulting commands
// synchronously, dropping spinner ticks so animations do not loop forever.
type driver struct {
	m    *Model
	quit bool
}

func (d *driver) send(msgs ...tea.Msg) {
	queue := msgs
	for len(queue) > 0 {
		msg := queue[0]
		queue = queue[1:]
		_, cmd := d.m.Update(msg)
		queue = append(queue, d.run(cmd)...)
	}
}

func (d *driver) run(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case nil, spinner.TickMsg:
		return nil
	case tea.QuitMsg:
		d.quit = true
		return nil
	case tea.BatchMsg:
		var out []tea.Msg
		for _, c := range msg {
			out = append(out, d.run(c)...)
		}
		return out
	default:
		return []tea.Msg{msg}
	}
}

func (d *driver) keys(keys ...string) {
	for _, k := range keys {
		switch k {
		case "enter":
			d.send(tea.KeyMsg{Type: tea.KeyEnter})
		case "esc":
			d.send(tea.KeyMsg{Type: tea.KeyEsc})
		case "down":
			d.send(tea.KeyMsg{Type: tea.KeyDown})
		case "up":
			d.send(tea.KeyMsg{Type: tea.KeyUp})
		case "tab":
			d.send(tea.KeyMsg{Type: tea.KeyTab})
		case "space":
			d.send(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
		default:
			d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)})
		}
	}
}

func (d *driver) view() string { return d.m.View() }

// flatView is the view with every run of whitespace, line breaks and padding
// included, collapsed to one space, for text that can wrap at a width that
// depends on the length of temporary paths.
func (d *driver) flatView() string { return strings.Join(strings.Fields(d.view()), " ") }

var _ = BeforeSuite(func() { cursorMode = cursor.CursorStatic })

// absDir is an absolute path on every platform.
var absDir, _ = filepath.Abs(filepath.Join(string(filepath.Separator), "abs", "x"))

var _ = Describe("TUI", func() {
	var (
		d       *driver
		a       *app.App
		project string
		origin  string
		repo    *git.Repository
	)

	BeforeEach(func() {
		base := GinkgoT().TempDir()
		GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(base, "config"))
		GinkgoT().Setenv(config.EnvCacheDir, filepath.Join(base, "cache"))
		GinkgoT().Setenv("HOME", filepath.Join(base, "home"))
		GinkgoT().Setenv("XDG_STATE_HOME", "") // the skills CLI keeps its global lockfile below HOME then
		GinkgoT().Setenv("USERPROFILE", filepath.Join(base, "home"))

		project = filepath.Join(base, "project")
		origin = filepath.Join(base, "origin")
		var err error
		repo, err = testutil.InitRepo(origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.0.0"),
			"skills/beta/SKILL.md":  testutil.SkillMD("beta", "Unversioned skill", ""),
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(testutil.WriteFiles(project, map[string]string{"README.md": "x"})).To(Succeed())

		a, err = app.New()
		Expect(err).NotTo(HaveOccurred())
		t := install.Target{Scope: agent.ScopeProject, ProjectRoot: project, Home: a.Home}
		d = &driver{m: newModel(context.Background(), a, "test", t)}
		d.send(d.m.Init())
	})

	addRepo := func() {
		d.keys("down", "down", "enter") // Add repository
		Expect(d.view()).To(ContainSubstring("Add a skill repository"))
		d.keys(origin, "enter")
		Expect(d.view()).To(ContainSubstring("alpha"))
		Expect(d.view()).To(ContainSubstring("beta"))
	}

	lockfile := func() *lock.File {
		lf, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		return lf
	}

	alphaPinned := func() bool {
		e, _ := lockfile().Get("alpha")
		return e.Pinned
	}

	It("shows the main menu and the current target", func() {
		v := d.view()
		Expect(v).To(ContainSubstring("Browse repositories"))
		Expect(v).To(ContainSubstring("project " + project))
	})

	It("lists the builtin repositories", func() {
		d.keys("enter")
		Expect(d.view()).To(ContainSubstring("anthropics/skills"))
		d.keys("esc")
		Expect(d.view()).To(ContainSubstring("Browse repositories"))
	})

	It("indexes newly added repositories when searching", func() {
		Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir))).To(Succeed())
		addRepo()
		d.keys("esc", "esc", "up", "enter") // Search skills
		Expect(d.view()).To(ContainSubstring("search:"))
		d.keys("alpha")
		v := d.view()
		Expect(v).To(ContainSubstring("Versioned skill"))
		Expect(v).NotTo(ContainSubstring("indexing repositories"))
	})

	It("shows indexing progress above the results", func() {
		s := newSearchScreen(d.m.env)
		s.idx = registry.NewIndex()
		s.ist = registry.IndexStatus{Building: true, Done: 3, Total: 19}
		Expect(s.View()).To(ContainSubstring("indexing repositories 3/19"))
		s.ist.Building = false
		Expect(s.View()).NotTo(ContainSubstring("indexing repositories"))
	})

	It("adds a repository, installs with version tracking and updates it", func() {
		addRepo()
		Expect(a.Config.RepoList()).To(HaveLen(1))

		d.keys("enter") // install alpha (cursor on first skill)
		Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
		d.keys("enter") // Project
		Expect(d.view()).To(ContainSubstring("project directory"))
		d.keys("enter") // keep prefilled directory
		Expect(d.view()).To(ContainSubstring("Which agents"))
		Expect(d.view()).To(ContainSubstring("[x] Claude Code"))
		d.keys("enter")
		Expect(d.view()).To(ContainSubstring("Track version"))
		d.keys("enter", "enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		d.keys("enter")

		Expect(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
		e, ok := lockfile().Get("alpha")
		Expect(ok).To(BeTrue())
		Expect(e.Tracking).To(Equal(lock.TrackVersion))
		Expect(e.Version).To(Equal("1.0.0"))

		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.1.0"),
		}, "bump")).To(Succeed())

		d.keys("esc", "esc") // back to menu
		Expect(d.view()).To(ContainSubstring("Browse repositories"))
		d.keys("down", "down", "enter") // Check for updates (cursor stays on "Add repository")
		Expect(d.view()).To(ContainSubstring("1.0.0 → 1.1.0"))
		d.keys("enter")
		Expect(d.view()).To(ContainSubstring("updated 1 skill(s)"))
		e, _ = lockfile().Get("alpha")
		Expect(e.Version).To(Equal("1.1.0"))
	})

	It("installs an older version pinned and unpins it from the updates screen", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
		}, "bump")).To(Succeed())
		addRepo()

		d.keys("v") // versions of alpha
		Expect(d.view()).To(ContainSubstring("v2.0.0"))
		Expect(d.view()).To(ContainSubstring("latest"))
		d.keys("down", "enter") // v1.0.0
		Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
		d.keys("enter", "enter") // Project, prefilled directory
		d.keys("enter")          // agents; no tracking step for pinned installs
		Expect(d.view()).To(ContainSubstring("pinned at 1.0.0"))
		d.keys("enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		d.keys("enter")

		Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
		e, _ := lockfile().Get("alpha")
		Expect(e.Pinned).To(BeTrue())
		Expect(e.Version).To(Equal("1.0.0"))

		d.keys("esc", "esc")
		d.keys("down", "down", "enter") // Check for updates
		Expect(d.view()).To(ContainSubstring("pinned • newer version available"))
		d.keys("enter") // nothing is selected
		e, _ = lockfile().Get("alpha")
		Expect(e.Version).To(Equal("1.0.0"))

		d.keys("u")
		Expect(d.view()).To(ContainSubstring("updated 1 skill(s)"))
		e, _ = lockfile().Get("alpha")
		Expect(e.Pinned).To(BeFalse())
		Expect(e.Version).To(Equal("2.0.0"))
	})

	It("asks before unpinning a locally modified skill", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
		}, "bump")).To(Succeed())
		addRepo()
		d.keys("v", "down", "enter", "enter", "enter", "enter", "enter", "enter") // pin 1.0.0
		Expect(alphaPinned()).To(BeTrue())
		Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/alpha/notes.md": "mine"})).To(Succeed())

		d.keys("esc", "esc", "down", "down", "enter") // Check for updates
		Expect(d.view()).To(ContainSubstring("pinned • newer version available • locally modified"))
		d.keys("u")
		Expect(d.view()).To(ContainSubstring("overwriting your changes? (y/n)"))
		d.keys("n")
		Expect(alphaPinned()).To(BeTrue())
		Expect(filepath.Join(project, ".claude", "skills", "alpha", "notes.md")).To(BeAnExistingFile())

		d.keys("u", "y")
		Expect(d.view()).To(ContainSubstring("updated 1 skill(s)"))
		Expect(alphaPinned()).To(BeFalse())
	})

	It("reports unpinning a skill that is already at the latest version", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
		}, "bump")).To(Succeed())
		addRepo()
		d.keys("v", "down", "enter", "enter", "enter", "enter", "enter", "enter") // pin 1.0.0
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.0.0"),
		}, "revert")).To(Succeed())
		d.keys("esc", "esc", "down", "down", "enter") // Check for updates
		Expect(d.view()).To(ContainSubstring("press u to unpin"))
		d.keys("u")
		Expect(d.view()).To(ContainSubstring("unpinned alpha"))
		Expect(alphaPinned()).To(BeFalse())
	})

	It("installs the newest commit of the latest version even when the skills screen is older", func() {
		addRepo()
		Expect(testutil.Commit(repo, origin, map[string]string{"skills/alpha/fix.md": "fixed"}, "fix without a bump")).To(Succeed())
		d.keys("v")
		Expect(d.view()).To(ContainSubstring("latest (unpinned)"))
		d.keys("enter", "enter", "enter", "enter", "enter", "enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		Expect(filepath.Join(project, ".claude", "skills", "alpha", "fix.md")).To(BeAnExistingFile())
		Expect(alphaPinned()).To(BeFalse())
	})

	It("keeps lockfile changes made while the wizard is open", func() {
		addRepo()
		d.keys("enter", "enter", "enter") // install alpha: target, directory
		Expect(d.view()).To(ContainSubstring("Which agents"))
		lf := lockfile()
		lf.Upsert(lock.Entry{Name: "other", Source: "x", Path: "x", Agents: []string{"claude-code"}, Tracking: lock.TrackNone})
		Expect(lf.Save()).To(Succeed())
		d.keys("enter", "enter", "enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		_, ok := lockfile().Get("other")
		Expect(ok).To(BeTrue(), "the install must not write back a stale lockfile")
	})

	It("installs the latest version unpinned from the versions screen", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
		}, "bump")).To(Succeed())
		addRepo()
		d.keys("v", "down", "enter", "enter", "enter", "enter", "enter", "enter") // pin 1.0.0
		Expect(alphaPinned()).To(BeTrue())

		d.keys("v")
		Expect(d.view()).To(ContainSubstring("latest"))
		d.keys("enter", "enter", "enter", "enter") // latest; target, directory, agents
		Expect(d.view()).To(ContainSubstring("Track version"))
		d.keys("enter", "enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		Expect(d.view()).To(ContainSubstring("version 2.0.0"))
		e, _ := lockfile().Get("alpha")
		Expect(e.Pinned).To(BeFalse())
		Expect(e.Version).To(Equal("2.0.0"))
	})

	It("keeps a pinned skill at its version when it is installed again", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
		}, "bump")).To(Succeed())
		addRepo()
		d.keys("v", "down", "enter", "enter", "enter", "enter", "enter", "enter") // pin 1.0.0
		d.keys("enter", "enter", "enter", "enter")                                // install alpha from the skills screen: target, directory, agents
		Expect(d.view()).To(ContainSubstring("pinned at 1.0.0"), "the summary shows the kept pin, no tracking step")
		d.keys("enter")
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		e, _ := lockfile().Get("alpha")
		Expect(e.Pinned).To(BeTrue())
		Expect(e.Version).To(Equal("1.0.0"))
	})

	It("installs several skills globally with hash tracking for unversioned ones", func() {
		addRepo()
		d.keys("a", "enter")    // select all, install
		d.keys("down", "enter") // Global
		d.keys("enter")         // agents (default claude-code)
		Expect(d.view()).To(ContainSubstring("Version, otherwise hash"))
		d.keys("enter", "enter") // policy + confirm
		Expect(d.view()).To(ContainSubstring("✓ beta"))

		lf, err := lock.Load(filepath.Join(a.ConfigDir, lock.GlobalFileName))
		Expect(err).NotTo(HaveOccurred())
		beta, ok := lf.Get("beta")
		Expect(ok).To(BeTrue())
		Expect(beta.Tracking).To(Equal(lock.TrackHash))
		Expect(beta.Hash).To(HavePrefix("sha256:"))
		Expect(filepath.Join(a.Home, ".claude", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())
	})

	It("shows licenses of repository and installed skills", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"LICENSE": "Apache License\nVersion 2.0, January 2004\nfull terms",
		}, "license")).To(Succeed())
		addRepo()
		Expect(d.view()).To(ContainSubstring("Versioned skill • Apache-2.0"))
		d.keys("l")
		Expect(d.view()).To(ContainSubstring("full terms"))
		d.keys("esc", "enter", "enter", "enter", "enter", "enter", "enter") // install alpha
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		d.keys("enter", "esc", "esc")

		d.keys("down", "enter") // Installed skills
		Expect(d.view()).To(ContainSubstring("Apache-2.0"))
		d.keys("l")
		Expect(d.view()).To(ContainSubstring("alpha license"))
		Expect(d.view()).To(ContainSubstring("full terms"))
		d.keys("esc")
		Expect(d.view()).To(ContainSubstring("lockfile:"))
	})

	It("previews a skill and its files before installing it", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md":          testutil.SkillMD("alpha", "Versioned skill", "1.0.0") + "Use the helper script.\n",
			"skills/alpha/scripts/helper.sh": "#!/bin/sh\necho \x1b[2Jcleared\n",
			"skills/alpha/logo.png":          "\x89PNG\x00\x00",
		}, "files")).To(Succeed())
		addRepo()
		d.keys("p")
		v := d.view()
		Expect(v).To(ContainSubstring("alpha preview"))
		Expect(v).To(ContainSubstring("3 files"))
		Expect(v).To(ContainSubstring("Use the helper script."))
		Expect(v).To(ContainSubstring("scripts/helper.sh"))

		d.keys("down") // logo.png
		Expect(d.view()).To(ContainSubstring("Binary file"))
		d.keys("tab", "]") // read, next file
		v = d.view()
		Expect(v).To(ContainSubstring("echo  [2Jcleared"))
		Expect(v).NotTo(ContainSubstring("\x1b[2J"))
		Expect(v).To(ContainSubstring("[/] previous/next file"))

		d.keys("tab", "esc")
		Expect(d.view()).To(ContainSubstring("enter install"))
		d.keys("p", "i")
		Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
		d.keys("esc")
		Expect(d.view()).To(ContainSubstring("p preview")) // back on the skills, not the preview
	})

	It("previews the version a pin in the target keeps", func() {
		ctx := context.Background()
		in, err := a.Installer(d.m.env.target)
		Expect(err).NotTo(HaveOccurred())
		co, sk, err := a.FindSkill(ctx, origin, "", "alpha", false)
		Expect(err).NotTo(HaveOccurred())
		req, err := a.Prepare(ctx, in, co, sk, app.Selector{Version: "1.0.0"}, true)
		Expect(err).NotTo(HaveOccurred())
		claude, _ := a.Agents.Get("claude-code")
		req.Agents, req.Tracking = []agent.Agent{claude}, lock.TrackVersion
		_, err = in.Install(req)
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Second version", "2.0.0"),
		}, "v2")).To(Succeed())

		addRepo()
		Expect(d.view()).To(ContainSubstring("Second version"))
		d.keys("p")
		v := d.flatView()
		Expect(v).To(ContainSubstring("alpha is pinned at 1.0.0 in this target"))
		Expect(v).To(ContainSubstring("Versioned skill"))
		Expect(v).NotTo(ContainSubstring("Second version"))

		// Installing into another target, which has no pin, gives the newest
		// version unpinned, as enter on the skills screen does.
		d.keys("i")
		Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
		d.keys("down", "enter")  // Global
		d.keys("enter")          // agents (default claude-code)
		d.keys("enter", "enter") // tracking + confirm
		Expect(d.view()).To(ContainSubstring("✓ alpha"))
		lf, err := lock.Load(filepath.Join(a.ConfigDir, lock.GlobalFileName))
		Expect(err).NotTo(HaveOccurred())
		e, ok := lf.Get("alpha")
		Expect(ok).To(BeTrue())
		Expect(e.Version).To(Equal("2.0.0"))
		Expect(e.Pinned).To(BeFalse())
		latest, _, err := a.FindSkill(ctx, origin, "", "alpha", false)
		Expect(err).NotTo(HaveOccurred())
		Expect(e.Commit).To(Equal(latest.Commit))
	})

	It("warns when the lockfile of the target cannot be read", func() {
		addRepo()
		Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("skills: [unclosed\n"), 0o644)).To(Succeed())
		d.keys("p")
		v := d.flatView()
		Expect(v).To(ContainSubstring("the lockfile of this target could not be read"))
		Expect(v).To(ContainSubstring("Versioned skill"))
	})

	It("marks files with unprintable names", func() {
		if runtime.GOOS == "windows" {
			Skip("Windows does not allow control characters in file names")
		}
		local := filepath.Join(GinkgoT().TempDir(), "local")
		Expect(testutil.WriteFiles(local, map[string]string{
			"evil/SKILL.md":         testutil.SkillMD("evil", "", ""),
			"evil/scripts/\x01x.sh": "hidden",
		})).To(Succeed())
		d.keys("down", "down", "enter", local, "enter", "p") // Add repository

		v := d.flatView()
		Expect(v).To(ContainSubstring(`"scripts/\x01x.sh" unprintable`))
		Expect(v).To(ContainSubstring("1 file with control characters in the name"))
		Expect(v).NotTo(ContainSubstring("\x01"))
	})

	It("previews an older version", func() {
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Second version", "2.0.0"),
		}, "v2")).To(Succeed())
		addRepo()
		d.keys("v")
		Expect(d.view()).To(ContainSubstring("v1.0.0"))
		d.keys("down", "p")
		v := d.view()
		Expect(v).To(ContainSubstring("Versioned skill"))
		Expect(v).NotTo(ContainSubstring("Second version"))
	})

	It("previews installed skills", func() {
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", "") + "handmade body\n",
		})).To(Succeed())
		d.keys("down", "down", "down", "enter", "p") // Installed skills
		v := d.view()
		Expect(v).To(ContainSubstring("handmade preview"))
		Expect(v).To(ContainSubstring("handmade body"))
		Expect(v).NotTo(ContainSubstring("i install"))
		d.keys("i")
		Expect(d.view()).To(ContainSubstring("handmade preview"))
	})

	It("previews search results", func() {
		Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir))).To(Succeed())
		addRepo()
		d.keys("esc", "esc", "up", "enter") // Search skills
		d.keys("beta")
		d.send(tea.KeyMsg{Type: tea.KeyCtrlP})
		v := d.view()
		Expect(v).To(ContainSubstring("beta preview"))
		Expect(v).To(ContainSubstring("Unversioned skill"))
	})

	It("reports skills without a license", func() {
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
		})).To(Succeed())
		d.keys("down", "down", "down", "enter", "l") // Installed skills
		Expect(d.view()).To(ContainSubstring("declares no license"))
	})

	It("shows and removes installed skills", func() {
		addRepo()
		d.keys("down", "enter", "enter", "enter", "enter") // beta → project → dir → agents
		d.keys("enter", "enter")                           // tracking (hash) + confirm
		Expect(d.view()).To(ContainSubstring("✓ beta"))
		d.keys("enter", "esc", "esc")

		d.keys("down", "enter") // Installed skills (cursor stays on "Add repository")
		// managed rows have no checkbox column
		Expect(d.view()).To(ContainSubstring("› beta hash "))
		d.keys("d")
		Expect(d.view()).To(ContainSubstring("Remove beta"))
		d.keys("y")
		Expect(d.view()).To(ContainSubstring("removed beta"))
		Expect(filepath.Join(project, ".claude", "skills", "beta")).NotTo(BeAnExistingFile())
	})

	It("changes the tracking mode of an installed skill", func() {
		addRepo()
		d.keys("down", "enter", "enter", "enter", "enter") // beta → project → dir → agents
		d.keys("enter", "enter")                           // tracking (hash) + confirm
		d.keys("enter", "esc", "esc")

		d.keys("down", "enter") // Installed skills
		d.keys("c")
		v := d.view()
		Expect(v).To(ContainSubstring("How should beta be checked for updates?"))
		Expect(v).To(ContainSubstring("checks whether upstream declares one"))
		d.keys("up", "enter") // version tracking: upstream has no version either
		v = d.view()
		Expect(v).To(ContainSubstring("How should beta be checked for updates?"))
		Expect(v).To(ContainSubstring("no version, installed or upstream"))

		d.keys("down", "down", "enter") // Untracked
		Expect(d.view()).To(ContainSubstring("beta now uses untracked"))
		e, _ := lockfile().Get("beta")
		Expect(e.Tracking).To(Equal(lock.TrackNone))
		Expect(e.Hash).To(BeEmpty())

		d.keys("c", "up", "enter")
		e, _ = lockfile().Get("beta")
		Expect(e.Tracking).To(Equal(lock.TrackHash))
		Expect(e.Hash).NotTo(BeEmpty())

		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned skill", "2.0.0"),
		}, "version beta")).To(Succeed())
		d.keys("c", "up", "enter") // version tracking, now that upstream declares one
		Expect(d.view()).To(ContainSubstring("beta now uses version 0.0.0"))
		e, _ = lockfile().Get("beta")
		Expect(e.Tracking).To(Equal(lock.TrackVersion))
		Expect(e.Version).To(Equal(install.UnknownVersion))
	})

	It("explains why a pinned skill cannot change its tracking mode", func() {
		lf := lockfile()
		lf.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code"}, Tracking: lock.TrackVersion, Version: "1.0.0", Pinned: true})
		Expect(lf.Save()).To(Succeed())
		d.keys("down", "down", "down", "enter", "c") // Installed skills
		Expect(d.view()).To(ContainSubstring("unpin it first"))
		d.keys("down", "enter")
		e, _ := lockfile().Get("alpha")
		Expect(e.Tracking).To(Equal(lock.TrackVersion))
	})

	It("creates the lockfile from the installed skills screen", func() {
		d.keys("down", "down", "down", "enter") // Installed skills
		// The lockfile path comes first, so the note can wrap.
		Expect(d.flatView()).To(ContainSubstring("(not created yet)"))
		d.keys("i")
		Expect(d.flatView()).To(ContainSubstring("created the lockfile"))
		Expect(lockfile().Exists()).To(BeTrue())
		Expect(d.flatView()).NotTo(ContainSubstring("(not created yet)"))
	})

	It("shows and restores the skills of a skills CLI lockfile", func() {
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(filepath.Join(project, "skills-lock.json"), []byte(`{"version":2,"skills":{
			"alpha":{"source":"`+testutil.FileURL(origin)+`","sourceType":"git","commit":"`+head.Hash().String()+`","skillPath":"skills/alpha/SKILL.md","computedHash":"x"},
			"docs":{"source":"https://example.com","sourceType":"well-known","computedHash":"y"}}}`), 0o644)).To(Succeed())
		d.keys("down", "down", "down", "enter") // Installed skills
		v := d.view()
		Expect(v).To(ContainSubstring("skills-lock.json"))
		Expect(v).To(MatchRegexp(`alpha.*missing`))
		Expect(v).To(MatchRegexp(`docs.*skills CLI only`))
		d.keys("r")
		Expect(d.view()).To(ContainSubstring("restored alpha"))
		Expect(filepath.Join(project, ".agents", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
		Expect(d.view()).NotTo(MatchRegexp(`alpha.*missing`))
		d.keys("down", "d") // docs
		Expect(d.view()).To(ContainSubstring("npx skills remove docs"))
	})

	It("renders while missing skills are restored in the background", func() {
		head, err := repo.Head()
		Expect(err).NotTo(HaveOccurred())
		Expect(os.WriteFile(filepath.Join(project, "skills-lock.json"), []byte(`{"version":2,"skills":{
			"alpha":{"source":"`+testutil.FileURL(origin)+`","sourceType":"git","commit":"`+head.Hash().String()+`","skillPath":"skills/alpha/SKILL.md","computedHash":"x"}}}`), 0o644)).To(Succeed())
		d.keys("down", "down", "down", "enter") // Installed skills
		_, cmd := d.m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
		Expect(cmd).NotTo(BeNil())
		done := make(chan tea.Msg)
		go func() { done <- cmd() }()
		var msg tea.Msg
		for msg == nil {
			Expect(d.view()).To(ContainSubstring("restoring"), "rendering must not read the lockfile the restore changes")
			select {
			case msg = <-done:
			default:
			}
		}
		d.send(msg)
		Expect(d.view()).To(ContainSubstring("restored alpha"))
	})

	It("keeps a lockfile created elsewhere while the screen was open", func() {
		d.keys("down", "down", "down", "enter") // Installed skills
		lf := lockfile()
		lf.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code"}, Tracking: lock.TrackNone})
		Expect(lf.Save()).To(Succeed())
		d.keys("i")
		v := d.view()
		Expect(v).To(ContainSubstring("already exists"))
		Expect(v).To(ContainSubstring("alpha"))
		Expect(lockfile().Skills).To(HaveLen(1))
	})

	It("shows why a lockfile created elsewhere cannot be loaded", func() {
		d.keys("down", "down", "down", "enter") // Installed skills
		Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("version: 99\n"), 0o644)).To(Succeed())
		d.keys("i")
		Expect(d.view()).To(ContainSubstring("please upgrade"))
		d.keys("i") // nothing loaded: ignored
		Expect(d.view()).To(ContainSubstring("please upgrade"))
	})

	It("does not crash creating a lockfile when it could not be loaded", func() {
		Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("version: 99\n"), 0o644)).To(Succeed())
		d.keys("down", "down", "down", "enter") // Installed skills
		Expect(d.view()).To(ContainSubstring("please upgrade"))
		d.keys("i")
		Expect(d.view()).To(ContainSubstring("please upgrade"))
	})

	It("shows and removes skills that were not installed by faehigkeiten", func() {
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
		})).To(Succeed())
		d.keys("down", "down", "down", "enter") // Installed skills
		v := d.view()
		Expect(v).To(ContainSubstring("handmade"))
		Expect(v).To(ContainSubstring("not managed"))
		d.keys("d")
		Expect(d.view()).To(ContainSubstring("not installed by faehigkeiten"))
		d.keys("n")
		Expect(filepath.Join(project, ".claude", "skills", "handmade")).To(BeADirectory())
		d.keys("d", "y")
		Expect(d.view()).To(ContainSubstring("removed handmade"))
		Expect(filepath.Join(project, ".claude", "skills", "handmade")).NotTo(BeAnExistingFile())
	})

	Describe("managing unmanaged skills", func() {
		BeforeEach(func() {
			Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.0.0"),
				".claude/skills/beta/SKILL.md":  testutil.SkillMD("beta", "changed by hand", ""),
			})).To(Succeed())
			d.keys("down", "down", "down", "enter") // Installed skills
			Expect(d.view()).To(ContainSubstring("m manage"))
		})

		It("adopts from an identical source found in the known repositories", func() {
			d.keys("m")
			v := d.view()
			Expect(v).To(ContainSubstring("Where does this skill come from?"))
			Expect(v).To(ContainSubstring("fixture/skills"))
			Expect(v).To(ContainSubstring("identical"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Your copy is identical to upstream"))
			d.keys("enter") // Track version
			Expect(d.view()).To(ContainSubstring("alpha is now managed from origin (Track version)"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("version 1.0.0"))

			e, ok := lockfile().Get("alpha")
			Expect(ok).To(BeTrue())
			Expect(e.Path).To(Equal("skills/alpha"))
			Expect(e.Version).To(Equal("1.0.0"))
		})

		It("adopts from a repository entered by hand and keeps local changes", func() {
			d.keys("down", "m") // beta
			Expect(d.view()).To(ContainSubstring("differs from local copy"))
			d.keys("down", "enter") // Other repository…
			d.keys(origin, "enter")
			Expect(d.view()).To(ContainSubstring("Which skill in origin is it?"))
			d.keys("enter") // cursor is on beta
			Expect(d.view()).To(ContainSubstring("Your copy differs from upstream"))
			d.keys("enter") // Track content hash
			Expect(d.view()).To(ContainSubstring("beta is now managed"))

			e, _ := lockfile().Get("beta")
			Expect(e.Tracking).To(Equal(lock.TrackHash))
			data, err := os.ReadFile(filepath.Join(project, ".claude", "skills", "beta", "SKILL.md"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring("changed by hand"))
		})

		It("looks up sources while repositories are added or removed", func() {
			in, err := a.Installer(d.m.env.target)
			Expect(err).NotTo(HaveOccurred())
			f, err := app.FindUnmanaged(in, "alpha")
			Expect(err).NotTo(HaveOccurred())

			// Run each lookup like Bubble Tea would, on its own goroutine,
			// while this goroutine changes the configuration as the UI
			// does. Under -race this fails if a lookup reads Config.
			lookup := func(s screen) tea.Msg {
				cmds := tea.BatchMsg{s.Init()}
				if b, ok := cmds[0]().(tea.BatchMsg); ok {
					cmds = b
				}
				// Run every command at once so the spinner tick does not
				// delay the lookup; the routed message is its result.
				got := make(chan tea.Msg, len(cmds))
				for _, c := range cmds {
					if c == nil {
						continue
					}
					go func() {
						defer GinkgoRecover()
						if r, ok := c().(routed); ok {
							got <- r.msg
						}
					}()
				}
				// A missing local repository, so an index build that sees it
				// fails at once instead of going to the network.
				other := filepath.Join(GinkgoT().TempDir(), "missing")
				timeout := time.After(time.Minute)
				tick := time.NewTicker(time.Millisecond)
				defer tick.Stop()
				for {
					select {
					case msg := <-got:
						return msg
					case <-timeout:
						Fail("the lookup did not finish")
					case <-tick.C:
						a.Config.AddRepo(config.Repo{URL: other})
						a.Config.RemoveRepo(other)
					}
				}
			}

			msg := lookup(newAdoptScreen(d.m.env, in, f))
			Expect(msg).To(BeAssignableToTypeOf(candidatesMsg{}))
			cands := msg.(candidatesMsg)
			Expect(cands.err).NotTo(HaveOccurred())
			Expect(cands.cands).NotTo(BeEmpty())
			Expect(cands.cands[0].Entry.Repo.Name).To(Equal("fixture/skills"))

			msg = lookup(newAdoptManyScreen(d.m.env, in, []install.Found{f}))
			Expect(msg).To(BeAssignableToTypeOf(plansMsg{}))
			plans := msg.(plansMsg)
			Expect(plans.plans).To(HaveLen(1))
			Expect(plans.plans[0].resolved).To(BeTrue(), plans.plans[0].reason)
		})

		It("adopts several selected skills at once, choosing only identical sources", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "", ""),
			})).To(Succeed())
			d.keys("esc", "enter") // reopen Installed to pick up mine
			d.keys("a")            // select all unmanaged skills
			Expect(d.view()).To(ContainSubstring("3 selected"))
			d.keys("m")
			v := d.view()
			Expect(v).To(ContainSubstring("from origin • Track version"))
			Expect(v).To(ContainSubstring("beta differs from its only source"))
			Expect(v).To(ContainSubstring("no known repository contains a skill named mine"))
			d.keys("l")
			v = d.view()
			Expect(v).To(ContainSubstring("alpha is now managed from origin (Track version)"))
			Expect(v).To(ContainSubstring("beta is now managed (local only)"))
			Expect(v).To(ContainSubstring("mine is now managed (local only)"))
			d.keys("enter")
			Expect(d.view()).NotTo(ContainSubstring("not managed"))

			lf := lockfile()
			alpha, _ := lf.Get("alpha")
			Expect(alpha.Tracking).To(Equal(lock.TrackVersion))
			beta, ok := lf.Get("beta")
			Expect(ok).To(BeTrue())
			Expect(beta.Source).To(BeEmpty())
		})

		It("walks through the selected skills that need a source and can stop", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "", ""),
			})).To(Succeed())
			d.keys("esc", "enter")
			d.keys("a", "m") // beta and mine need a source
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("2 skill(s) still need a source"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Manage beta"))
			d.keys("esc") // back out: the walk stops
			v := d.view()
			Expect(v).To(ContainSubstring("alpha is now managed"))
			Expect(v).To(ContainSubstring("2 skill(s) still need a source"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Manage mine")) // beta moved to the end
			d.keys("down", "enter", "enter")                     // mine: keep local only
			Expect(d.view()).To(ContainSubstring("Manage beta"))
			d.keys("down", "down", "enter", "enter") // beta: keep local only
			v = d.view()
			Expect(v).To(ContainSubstring("beta is now managed (local only)"))
			Expect(v).To(ContainSubstring("mine is now managed (local only)"))
			Expect(v).NotTo(ContainSubstring("still need a source"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("lockfile:"))
			for _, n := range []string{"alpha", "beta", "mine"} {
				_, ok := lockfile().Get(n)
				Expect(ok).To(BeTrue(), n)
			}
		})

		It("keeps the selection when the bulk screen is cancelled", func() {
			d.keys("a", "m", "esc")
			Expect(d.view()).To(ContainSubstring("2 selected"))
		})

		It("deletes the selected skills", func() {
			d.keys("a", "d")
			Expect(d.view()).To(ContainSubstring("Delete the 2 selected skills?"))
			d.keys("y")
			Expect(d.view()).To(ContainSubstring("removed 2 skills"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeAnExistingFile())
			Expect(filepath.Join(project, ".claude", "skills", "beta")).NotTo(BeAnExistingFile())
		})

		It("notes selections hidden by the filter", func() {
			d.keys("space", "/", "beta", "enter")
			Expect(d.view()).To(ContainSubstring("1 selected (1 hidden by the filter)"))
		})

		It("keeps a skill local only", func() {
			d.keys("m", "down", "down", "enter")
			Expect(d.view()).To(ContainSubstring("alpha is now managed (local only)"))
			e, _ := lockfile().Get("alpha")
			Expect(e.Source).To(BeEmpty())
		})
	})

	It("warns about updates that would overwrite local changes and does not select them", func() {
		in, err := a.Installer(d.m.env.target)
		Expect(err).NotTo(HaveOccurred())
		co, skills, err := a.Load(context.Background(), origin, "", false)
		Expect(err).NotTo(HaveOccurred())
		claude, _ := a.Agents.Get("claude-code")
		_, err = in.Install(install.Request{Skill: skills[0], Checkout: co, Agents: []agent.Agent{claude}})
		Expect(err).NotTo(HaveOccurred())
		Expect(in.Lock.Save()).To(Succeed())

		notes := filepath.Join(project, ".claude", "skills", "alpha", "NOTES.md")
		Expect(os.WriteFile(notes, []byte("mine"), 0o644)).To(Succeed())
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.1.0"),
		}, "bump")).To(Succeed())

		d.keys("down", "down", "down", "down", "enter") // Check for updates
		v := d.view()
		Expect(v).To(ContainSubstring("Warning: 1 skill(s) with updates were modified locally"))
		Expect(v).To(ContainSubstring("[ ] alpha"))
		Expect(v).To(ContainSubstring("locally modified"))
		d.keys("enter") // nothing selected: nothing happens
		Expect(notes).To(BeAnExistingFile())

		d.keys("space", "enter") // explicitly selected: overwritten
		Expect(d.view()).To(ContainSubstring("updated 1 skill(s)"))
		Expect(notes).NotTo(BeAnExistingFile())
	})

	It("cancels the wizard when the target picker is closed", func() {
		addRepo()
		d.keys("enter", "esc")
		Expect(d.view()).To(ContainSubstring("space select"))
	})

	It("filters lists", func() {
		addRepo()
		d.keys("/", "bet")
		v := d.view()
		Expect(v).To(ContainSubstring("beta"))
		Expect(strings.Count(v, "alpha")).To(BeZero())
	})

	Describe("favourites", func() {
		favourites := func() []config.Favourite {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			return cfg.FavouriteList()
		}
		alpha := config.Favourite{Name: "alpha", Path: "skills/alpha"}

		BeforeEach(func() { alpha.URL = origin })

		It("marks and unmarks skills of a repository", func() {
			addRepo()
			d.keys("f")
			Expect(d.view()).To(ContainSubstring("★ alpha"))
			Expect(d.view()).To(ContainSubstring("added alpha to favourites"))
			Expect(favourites()).To(Equal([]config.Favourite{alpha}))
			Expect(a.Config.IsFavourite(origin, "skills/alpha")).To(BeTrue())

			d.keys("f")
			Expect(d.view()).NotTo(ContainSubstring("★"))
			Expect(favourites()).To(BeEmpty())
		})

		It("shows only favourites", func() {
			addRepo()
			d.keys("down", "f", "F") // beta
			v := d.view()
			Expect(v).To(ContainSubstring("★ favourites only"))
			Expect(v).To(ContainSubstring("★ beta"))
			Expect(strings.Count(v, "alpha")).To(BeZero())

			d.keys("f") // the last favourite
			Expect(d.view()).To(ContainSubstring("no favourites here"))

			d.keys("F")
			Expect(d.view()).To(ContainSubstring("alpha"))
			Expect(d.view()).NotTo(ContainSubstring("★ favourites only"))
		})

		It("lists favourites from the menu and opens their repository", func() {
			addRepo()
			d.keys("down", "f", "esc", "esc", "down", "down", "down", "enter") // beta, Favourite skills
			v := d.view()
			Expect(v).To(ContainSubstring("Favourite skills"))
			Expect(v).To(ContainSubstring("beta"))
			Expect(v).To(ContainSubstring("skills/beta"))

			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("› [ ] ★ beta"))
			d.keys("f", "esc") // unmarked on the skills screen
			Expect(d.view()).To(ContainSubstring("no favourites yet"))
		})

		It("removes favourites in the favourites list", func() {
			Expect(a.Config.AddFavourite(alpha)).To(BeTrue())
			Expect(a.Config.Save()).To(Succeed())
			d.keys("down", "down", "down", "down", "down", "enter", "d") // Favourite skills
			Expect(d.view()).To(ContainSubstring("removed alpha from favourites"))
			Expect(favourites()).To(BeEmpty())
		})

		It("sorts the favourites list by name and leaves out the path of root skills", func() {
			a.Config.AddFavourite(config.Favourite{Name: "zeta", URL: origin, Path: "."})
			a.Config.AddFavourite(alpha)
			Expect(a.Config.Save()).To(Succeed())
			d.keys("down", "down", "down", "down", "down", "enter") // Favourite skills
			v := d.view()
			Expect(strings.Index(v, "alpha")).To(BeNumerically("<", strings.Index(v, "zeta")))
			Expect(v).To(ContainSubstring("origin • skills/alpha"))
			Expect(v).NotTo(ContainSubstring("origin • ."))
		})

		It("marks search results and shows only favourites", func() {
			Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
			d.keys("down", "enter", "skill") // Search skills
			Expect(d.view()).To(ContainSubstring("beta"))
			d.send(tea.KeyMsg{Type: tea.KeyCtrlF})
			Expect(favourites()).To(Equal([]config.Favourite{alpha}))

			d.send(tea.KeyMsg{Type: tea.KeyCtrlO})
			v := d.view()
			Expect(v).To(ContainSubstring("★ alpha"))
			Expect(v).NotTo(ContainSubstring("beta"))
		})

		It("shows favourites marked on a skills screen opened from the search", func() {
			Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
			d.keys("down", "enter", "beta", "enter") // Search skills, open beta
			Expect(d.view()).To(ContainSubstring("› [ ] beta"))
			d.keys("f", "esc")
			Expect(d.view()).To(ContainSubstring("★ beta"))
		})

		It("marks installed skills with a source only", func() {
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
			})).To(Succeed())
			d.keys("down", "down", "down", "enter", "f") // Installed skills
			Expect(d.view()).To(ContainSubstring("manage the skill with a source"))
			Expect(favourites()).To(BeEmpty())
		})
	})

	Describe("bundles", func() {
		saved := func(name string) config.Bundle {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			b, _ := cfg.Bundle(name)
			return b
		}
		// openBundles goes from the menu, with the cursor at "Add
		// repository" as addRepo leaves it, to the bundles screen.
		openBundles := func() {
			d.keys("down", "down", "down", "down", "enter")
			Expect(d.view()).To(ContainSubstring("Bundles"))
		}
		alpha := config.BundleSkill{Name: "alpha", Path: "skills/alpha"}

		BeforeEach(func() { alpha.URL = origin })

		It("creates a bundle from skills of a repository and adds more to it", func() {
			addRepo()
			d.keys("b") // no bundles yet: asks for a name right away
			Expect(d.view()).To(ContainSubstring("A bundle is a named collection"))
			d.keys("bad name", "enter")
			Expect(d.view()).To(ContainSubstring("invalid bundle name"))
			for range "bad name" {
				d.send(tea.KeyMsg{Type: tea.KeyBackspace})
			}
			d.keys("go-starter", "tab", "Go projects", "enter")
			Expect(d.view()).To(ContainSubstring("added alpha to go-starter"))
			Expect(saved("go-starter")).To(Equal(config.Bundle{Name: "go-starter", Description: "Go projects", Skills: []config.BundleSkill{alpha}}))

			d.keys("space", "down", "space", "b") // alpha and beta
			Expect(d.view()).To(ContainSubstring("Add alpha, beta to which bundle?"))
			Expect(d.view()).To(ContainSubstring("1 skill • Go projects"))
			d.keys("enter") // the cursor starts on the existing bundle
			Expect(d.view()).To(ContainSubstring("added 1 skill to go-starter (1 already in it)"))
			Expect(saved("go-starter").Skills).To(HaveLen(2))

			d.keys("esc", "esc")
			openBundles()
			Expect(d.view()).To(ContainSubstring("go-starter"))
			Expect(d.view()).To(ContainSubstring("2 skills • Go projects"))
		})

		It("adds a pinned version from the versions screen", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
			}, "bump")).To(Succeed())
			Expect(a.Config.CreateBundle(config.Bundle{Name: "go"})).To(Succeed())
			Expect(a.Config.Save()).To(Succeed())
			addRepo()
			d.keys("v", "down", "b") // v1.0.0
			Expect(d.view()).To(ContainSubstring("Add alpha to which bundle?"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("added alpha to go"))
			skills := saved("go").Skills
			Expect(skills).To(HaveLen(1))
			Expect(skills[0].Version).To(Equal("1.0.0"))

			d.keys("up", "b", "enter") // the latest version removes the pin
			Expect(d.view()).To(ContainSubstring("updated alpha in go"))
			Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}), "the default branch is stored as no ref, as on the skills screen")

			d.keys("esc", "b", "enter") // the same skill from the skills screen
			Expect(d.view()).To(ContainSubstring("alpha is already in go"))
		})

		It("opens a bundle and installs it", func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "2.0.0"),
			}, "bump")).To(Succeed())
			pinned := alpha
			pinned.Version = "1.0.0"
			Expect(a.Config.AddToBundle("go", pinned)).To(Equal(config.BundleAdded))
			Expect(a.Config.AddToBundle("go", config.BundleSkill{Name: "beta", URL: origin, Path: "skills/beta"})).To(Equal(config.BundleAdded))
			Expect(a.Config.AddToBundle("go", config.BundleSkill{Name: "gone", URL: origin, Path: "skills/gone"})).To(Equal(config.BundleAdded))
			Expect(a.Config.Save()).To(Succeed())

			d.keys("down", "down")
			openBundles()
			d.keys("enter")
			v := d.view()
			Expect(v).To(ContainSubstring("pinned at 1.0.0"))
			Expect(v).To(ContainSubstring("latest: no version"))
			Expect(v).To(ContainSubstring("skill gone not found"))

			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
			d.keys("enter", "enter", "enter") // Project, prefilled directory, agents
			Expect(d.view()).To(ContainSubstring("Installing bundle go (2 skills)"))
			Expect(d.view()).To(ContainSubstring("How should updates be tracked?"))
			d.keys("enter") // version, otherwise hash
			v = d.view()
			Expect(v).To(MatchRegexp(`alpha\s+pinned at 1.0.0`))
			Expect(v).To(MatchRegexp(`beta\s+Track content hash`))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("✓ alpha"))
			Expect(d.view()).To(ContainSubstring("✓ beta"))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("left out 1 skill that could not be loaded"))

			e, _ := lockfile().Get("alpha")
			Expect(e.Pinned).To(BeTrue())
			Expect(e.Version).To(Equal("1.0.0"))
			Expect(e.Bundles).To(Equal([]string{"go"}))
			e, _ = lockfile().Get("beta")
			Expect(e.Tracking).To(Equal(lock.TrackHash))
			Expect(e.Bundles).To(Equal([]string{"go"}))
		})

		It("removes skills from a bundle and deletes bundles", func() {
			Expect(a.Config.AddToBundle("go", alpha)).To(Equal(config.BundleAdded))
			Expect(a.Config.Save()).To(Succeed())
			d.keys("down", "down")
			openBundles()
			d.keys("enter", "d")
			Expect(d.view()).To(ContainSubstring("removed alpha from go"))
			Expect(d.view()).To(ContainSubstring("no skills yet"))
			Expect(saved("go").Skills).To(BeEmpty())

			d.keys("esc")
			Expect(d.view()).To(ContainSubstring("0 skills"))
			d.keys("d")
			Expect(d.view()).To(ContainSubstring("Delete bundle go?"))
			d.keys("n")
			Expect(saved("go").Name).To(Equal("go"))
			d.keys("d", "y")
			Expect(d.view()).To(ContainSubstring("deleted go"))
			Expect(d.view()).To(ContainSubstring("no bundles yet"))
			Expect(saved("go").Name).To(BeEmpty())
		})

		It("extends bundles and excludes inherited skills", func() {
			beta := config.BundleSkill{Name: "beta", URL: origin, Path: "skills/beta"}
			Expect(a.Config.AddToBundle("base", alpha)).To(Equal(config.BundleAdded))
			Expect(a.Config.AddToBundle("base", beta)).To(Equal(config.BundleAdded))
			Expect(a.Config.Save()).To(Succeed())
			d.keys("down", "down")
			openBundles()
			d.keys("n", "go", "tab", "tab", "base, typo", "enter")
			Expect(d.flatView()).To(ContainSubstring("bundle go: go extends typo"), "parents are read before saving, as the CLI does")
			Expect(saved("go").Name).To(BeEmpty())
			d.keys("ctrl+u", "base", "enter")
			Expect(d.view()).To(ContainSubstring("created go"))
			Expect(saved("go").Extends).To(Equal([]config.BundleRef{{Bundle: "base"}}))
			d.keys("down", "e", "tab", "Go services", "enter")
			Expect(d.view()).To(ContainSubstring("saved go"))
			Expect(saved("go").Description).To(Equal("Go services"))
			Expect(d.flatView()).To(ContainSubstring("0 skills • extends base"))
			d.keys("e", "tab", "tab", "ctrl+u", "go", "enter")
			Expect(d.view()).To(ContainSubstring("cannot extend itself"))
			d.keys("esc")

			d.keys("enter") // open go
			Expect(d.flatView()).To(ContainSubstring("2 skills • extends base"))
			Expect(d.flatView()).To(ContainSubstring("from base"))
			d.keys("d")
			Expect(d.view()).To(ContainSubstring("excluded alpha (from base)"))
			Expect(saved("go").Exclude).To(Equal([]config.BundleExclude{{Name: "alpha"}}))
			Expect(d.view()).To(ContainSubstring("excluded"))
			Expect(d.flatView()).To(ContainSubstring("1 skill • extends base"))

			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
			d.keys("enter", "enter", "enter", "enter", "enter")
			Expect(d.view()).To(ContainSubstring("✓ beta"))
			Expect(d.view()).NotTo(ContainSubstring("✓ alpha"))
			d.keys("enter")
			_, ok := lockfile().Get("alpha")
			Expect(ok).To(BeFalse(), "excluded skills are not installed")
			e, _ := lockfile().Get("beta")
			Expect(e.Bundles).To(Equal([]string{"go"}))

			d.keys("end", "d") // the excluded row is last
			Expect(d.view()).To(ContainSubstring("included alpha again"))
			Expect(saved("go").Exclude).To(BeEmpty())
		})

		It("creates, edits, exports and imports bundles", func() {
			d.keys("down", "down")
			openBundles()
			d.keys("n", "web", "enter")
			Expect(d.view()).To(ContainSubstring("created web"))
			d.keys("e")
			Expect(d.view()).To(ContainSubstring("Edit bundle"))
			d.keys("-ui", "tab", "Frontend", "enter")
			Expect(d.view()).To(ContainSubstring("saved web-ui"))
			Expect(saved("web-ui").Description).To(Equal("Frontend"))
			Expect(a.Config.AddToBundle("web-ui", alpha)).To(Equal(config.BundleAdded))
			Expect(a.Config.Save()).To(Succeed())

			d.keys("x")
			file := filepath.Join(project, "web-ui.bundle.yaml")
			// Temporary paths can be longer than the view is wide, so the path is
			// checked on the form rather than on the screen.
			Expect(d.m.top().(*bundleFileScreen).form.value(0)).To(Equal(file))
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("exported web-ui to "))
			Expect(file).To(BeAnExistingFile())

			d.keys("i", file, "enter")
			Expect(d.view()).To(ContainSubstring("bundle already exists: web-ui; enter another name"))
			d.keys("tab", "copy", "enter")
			Expect(d.view()).To(ContainSubstring("imported copy (1 skill)"))
			Expect(saved("copy").Skills).To(Equal(saved("web-ui").Skills))
		})

		It("links a bundle repository and installs its skills", func() {
			bundleDir := filepath.Join(filepath.Dir(origin), "team-bundle")
			_, err := testutil.InitRepo(bundleDir, map[string]string{
				".bundle.json": `{"name": "team", "skills": [{"name": "ours", "path": "skills/ours"},
					{"name": "beta", "source": "` + filepath.ToSlash(origin) + `", "path": "skills/beta"}]}`,
				"skills/ours/SKILL.md": testutil.SkillMD("ours", "Our skill", "1.0.0"),
			})
			Expect(err).NotTo(HaveOccurred())

			d.keys("down", "down")
			openBundles()
			d.keys("i", "not a source", "enter")
			Expect(d.view()).To(ContainSubstring("neither a file nor a bundle repository"))
			d.m.top().(*bundleFileScreen).form.inputs[0].SetValue(bundleDir)
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("imported team from team-bundle (2 skills)"))
			Expect(saved("team")).To(Equal(config.Bundle{Name: "team", Source: bundleDir}))
			Expect(d.view()).To(ContainSubstring("from team-bundle"))

			d.keys("enter")
			v := d.view()
			Expect(v).To(ContainSubstring("2 skills from team-bundle"))
			Expect(v).To(ContainSubstring("team-bundle • skills/ours"))
			d.keys("d")
			Expect(d.view()).To(ContainSubstring("linked bundle team comes from team-bundle"))

			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("Where should skills be installed?"))
			d.keys("enter", "enter", "enter") // Project, prefilled directory, agents
			Expect(d.view()).To(ContainSubstring("Installing bundle team (2 skills)"))
			d.keys("enter", "enter") // tracking, install
			Expect(d.view()).To(ContainSubstring("✓ ours"))
			e, ok := lockfile().Get("ours")
			Expect(ok).To(BeTrue())
			Expect(e.Source).To(Equal(bundleDir))
			Expect(e.Bundles).To(Equal([]string{"team"}))

			By("not offering linked bundles to add skills to")
			Expect(a.Config.CreateBundle(config.Bundle{Name: "go"})).To(Succeed())
			picker := newBundlePicker(d.m.env, []config.BundleSkill{alpha}, func(string) {})
			Expect(picker.View()).To(ContainSubstring("go"))
			Expect(picker.View()).NotTo(ContainSubstring("team"))
		})

		It("picks the bundles to link from a repository that defines several", func() {
			bundleDir := filepath.Join(filepath.Dir(origin), "bundles")
			_, err := testutil.InitRepo(bundleDir, map[string]string{
				".bundle.yaml": "bundles:\n" +
					"  - {name: go, skills: [{name: ours, path: skills/ours}]}\n" +
					"  - {name: web, skills: [{name: ours, path: skills/ours}]}\n" +
					"  - {name: docs, skills: []}\n",
				"skills/ours/SKILL.md": testutil.SkillMD("ours", "Our skill", "1.0.0"),
			})
			Expect(err).NotTo(HaveOccurred())
			Expect(a.Config.CreateBundle(config.Bundle{Name: "docs"})).To(Succeed())
			Expect(a.Config.Save()).To(Succeed())

			d.keys("down", "down")
			openBundles()
			d.keys("i")
			d.m.top().(*bundleFileScreen).form.inputs[0].SetValue(bundleDir + "#web")
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("imported web from bundles#web (1 skill)"))
			Expect(saved("web")).To(Equal(config.Bundle{Name: "web", Source: bundleDir, RepoBundle: "web"}))

			d.keys("i")
			d.m.top().(*bundleFileScreen).form.inputs[0].SetValue(bundleDir)
			d.keys("enter")
			v := d.view()
			Expect(v).To(ContainSubstring("bundles defines 3 bundles. Which should be linked?"))
			Expect(v).To(MatchRegexp(`docs.*name taken`))
			d.keys("space", "down", "space", "enter") // go and web
			Expect(d.view()).To(ContainSubstring("bundle already exists: web"))
			d.keys("space", "enter") // go only
			Expect(d.view()).To(ContainSubstring("imported go from bundles#go (1 skill)"))
			Expect(saved("go").RepoBundle).To(Equal("go"))

			By("installing a bundle of the repository")
			d.keys("/", "go", "enter", "enter")
			Expect(d.view()).To(ContainSubstring("1 skill from bundles#go"))
		})

		It("saves the installed skills as a bundle and adds single ones", func() {
			addRepo()
			d.keys("a", "enter", "enter", "enter", "enter", "enter", "enter", "enter") // install alpha and beta
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", ""),
			})).To(Succeed())
			d.keys("esc", "esc", "down", "enter") // Installed skills
			Expect(d.view()).To(ContainSubstring("handmade"))

			d.keys("B", "mine", "enter")
			Expect(d.view()).To(ContainSubstring("added 2 skills to mine"))
			Expect(saved("mine").Skills).To(HaveLen(2))

			d.keys("down", "down", "b") // handmade
			Expect(d.view()).To(ContainSubstring("manage the skill with a source to add it to a bundle"))
			d.keys("up", "up", "b", "enter")
			Expect(d.view()).To(ContainSubstring("alpha is already in mine"))
		})

		It("adds search results to a bundle", func() {
			Expect(testutil.SeedIndex(a.Config, os.Getenv(config.EnvCacheDir), registry.Repo{Name: "fixture/skills", URL: origin})).To(Succeed())
			d.keys("down", "enter", "alpha") // Search skills
			d.send(tea.KeyMsg{Type: tea.KeyCtrlB})
			d.keys("go", "enter")
			Expect(d.view()).To(ContainSubstring("added alpha to go"))
			Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}))
		})

		It("adds favourites to a bundle", func() {
			Expect(a.Config.AddFavourite(config.Favourite{Name: "alpha", URL: origin, Path: "skills/alpha"})).To(BeTrue())
			Expect(a.Config.Save()).To(Succeed())
			d.keys("down", "down", "down", "down", "down", "enter", "b", "go", "enter") // Favourite skills
			Expect(d.view()).To(ContainSubstring("added alpha to go"))
			Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}))
		})
	})

	Describe("settings", func() {
		saved := func() *config.Config {
			cfg, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			return cfg
		}

		BeforeEach(func() {
			d.keys("G", "up", "enter") // Settings
			Expect(d.view()).To(ContainSubstring("detect agents in the target"))
		})

		It("sets and clears the default agents", func() {
			d.keys("enter", "down", "space", "enter") // Default agents: Universal (.agents)
			Expect(saved().DefaultAgentList()).To(Equal([]string{"agents"}))
			Expect(a.DefaultAgents(install.Target{Scope: agent.ScopeProject, ProjectRoot: project})).To(Equal([]string{"agents"}))
			Expect(d.view()).To(ContainSubstring("Preselected when installing: agents"))

			d.keys("enter", "c", "enter")
			Expect(saved().DefaultAgentList()).To(BeEmpty())
		})

		It("overrides builtin agents and resets them", func() {
			d.keys("down", "enter")                           // Agents
			d.keys("enter", "tab", ".claude/custom", "enter") // Claude Code: project dir
			Expect(saved().AgentOverrides()).To(HaveKeyWithValue("claude-code", config.AgentOverride{ProjectDir: ".claude/custom"}))
			c, _ := a.Agents.Get("claude-code")
			Expect(c.ProjectDir).To(Equal(".claude/custom"))
			Expect(d.view()).To(ContainSubstring("override"))

			d.keys("d")
			Expect(saved().AgentOverrides()).To(BeEmpty())
			c, _ = a.Agents.Get("claude-code")
			Expect(c.ProjectDir).To(Equal(".claude/skills"))
		})

		It("adds and deletes custom agents", func() {
			d.keys("down", "enter", "n") // Agents → new
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("the id is required"))
			d.keys("claude-code", "enter")
			Expect(d.view()).To(ContainSubstring("already exists"))
			d.send(tea.KeyMsg{Type: tea.KeyCtrlU})
			d.keys("mine", "enter")
			Expect(d.view()).To(ContainSubstring("set a project or global directory"))
			d.keys("tab", "Mine", "tab", ".mine/skills", "enter")
			m, ok := a.Agents.Get("mine")
			Expect(ok).To(BeTrue())
			Expect(m.Name).To(Equal("Mine"))
			Expect(d.view()).To(ContainSubstring("custom"))

			d.keys("esc", "up", "enter", "/", "Mine", "enter", "space", "enter") // Default agents: mine
			Expect(saved().DefaultAgentList()).To(Equal([]string{"mine"}))
			d.keys("down", "enter", "/", "Mine", "enter", "d")
			Expect(d.view()).To(ContainSubstring("deleted mine"))
			_, ok = a.Agents.Get("mine")
			Expect(ok).To(BeFalse())
			Expect(saved().AgentOverrides()).To(BeEmpty())
			Expect(saved().DefaultAgentList()).To(BeEmpty())
		})

		It("derives the name of an edited repository from its new source", func() {
			d.keys("down", "down", "enter", "n", "acme/one", "enter") // Repositories
			d.keys("enter")
			d.send(tea.KeyMsg{Type: tea.KeyCtrlU})
			d.keys("acme/two", "enter")
			Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "acme/two", URL: "https://github.com/acme/two"}}))
		})

		It("reports a repository removed while it is edited", func() {
			d.keys("down", "down", "enter", "n", "acme/one", "enter", "enter")
			cfg := saved() // removed outside the TUI
			cfg.RemoveRepo("https://github.com/acme/one")
			Expect(cfg.Save()).To(Succeed())
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("no longer configured"))
		})

		It("keeps the configuration unchanged when it cannot be saved", func() {
			blocker := filepath.Join(GinkgoT().TempDir(), "file")
			Expect(os.WriteFile(blocker, nil, 0o644)).To(Succeed())
			GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(blocker, "config"))

			d.keys("enter", "space", "enter") // Default agents: Claude Code
			Expect(d.view()).To(ContainSubstring("Agents preselected when installing"), "stays on the screen")
			Expect(a.Config.DefaultAgentList()).To(BeEmpty())

			d.keys("esc", "down", "enter", "enter", "tab", ".x", "enter") // Agents: Claude Code
			Expect(a.Config.AgentOverrides()).To(BeEmpty())
			c, _ := a.Agents.Get("claude-code")
			Expect(c.ProjectDir).To(Equal(".claude/skills"))
		})

		It("drops default agents that are not known unless they are checked", func() {
			a.Config.SetDefaultAgents([]string{"ghost", "claude-code"})
			d.keys("enter")
			Expect(d.view()).To(ContainSubstring("not a known agent"))
			d.keys("enter")
			Expect(saved().DefaultAgentList()).To(Equal([]string{"claude-code"}))

			a.Config.SetDefaultAgents([]string{"ghost"})
			d.keys("enter", "G", "space", "enter")
			Expect(saved().DefaultAgentList()).To(Equal([]string{"ghost"}))
		})

		It("clears only the agents the filter shows", func() {
			d.keys("enter", "a", "/", "cursor", "enter", "c", "enter")
			ids := saved().DefaultAgentList()
			Expect(ids).To(ContainElement("claude-code"))
			Expect(ids).NotTo(ContainElement("cursor"))
		})

		It("keeps changes made to the file outside the TUI", func() {
			cfg := saved()
			cfg.AddRepo(config.Repo{Name: "outside", URL: "https://github.com/acme/outside"})
			Expect(cfg.Save()).To(Succeed())

			d.keys("enter", "space", "enter") // Default agents: Claude Code
			Expect(saved().RepoList()).To(HaveLen(1))
			Expect(saved().DefaultAgentList()).To(Equal([]string{"claude-code"}))
			Expect(a.Config.RepoList()).To(HaveLen(1), "the running app sees it too")
		})

		DescribeTable("checks agent directories",
			func(project, global, errText string) {
				d.keys("down", "enter", "n", "mine", "tab", "tab", project, "tab", global, "enter")
				if errText != "" {
					Expect(d.view()).To(ContainSubstring(errText))
					Expect(saved().AgentOverrides()).To(BeEmpty())
					return
				}
				Expect(saved().AgentOverrides()).To(HaveKey("mine"))
			},
			Entry("outside the project", "../x", "", "must be a path inside the project"),
			Entry("absolute project dir", absDir, "", "must be a path inside the project"),
			Entry("home shorthand in project", "~/x", "", "must be a path inside the project"),
			Entry("outside home", "", "../x", "relative to your home directory"),
			Entry("absolute global dir", "", absDir, ""),
			Entry("relative dirs", ".mine/skills", ".mine/skills", ""),
		)

		It("drops a leading ~/ from global directories", func() {
			d.keys("down", "enter", "n", "mine", "tab", "tab", "tab", "~/.mine/skills", "enter")
			Expect(saved().AgentOverrides()).To(HaveKeyWithValue("mine", config.AgentOverride{GlobalDir: ".mine/skills"}))
		})

		It("rejects agent IDs that cannot be used in agent lists", func() {
			d.keys("down", "enter", "n", "my,agent", "enter")
			Expect(d.view()).To(ContainSubstring("may only contain"))
		})

		It("warns before changing or deleting agents that have installed skills", func() {
			lf := lockfile()
			lf.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code", "mine"}, Tracking: lock.TrackNone})
			Expect(lf.Save()).To(Succeed())

			d.keys("down", "enter", "enter") // Agents: Claude Code
			Expect(d.view()).To(ContainSubstring("Skills installed for claude-code (alpha)"))
			d.keys("tab", ".claude/custom", "enter")
			d.keys("d")
			Expect(d.view()).To(ContainSubstring("Press d again"))
			Expect(saved().AgentOverrides()).To(HaveKey("claude-code"))
			d.keys("d")
			Expect(saved().AgentOverrides()).To(BeEmpty())

			d.keys("n", "mine", "tab", "tab", ".mine", "enter", "/", "mine", "enter", "d")
			Expect(d.view()).To(ContainSubstring("can no longer be updated"))
			d.keys("down", "d") // moving on cancels
			Expect(saved().AgentOverrides()).To(HaveKey("mine"))
			d.keys("d", "d")
			Expect(saved().AgentOverrides()).To(BeEmpty())
		})

		It("adds, edits and removes repositories", func() {
			d.keys("down", "down", "enter") // Repositories
			Expect(d.view()).To(ContainSubstring("no repositories yet"))
			d.keys("n", origin, "tab", "dev", "enter")
			Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "origin", URL: origin, Ref: "dev"}}))
			Expect(d.view()).To(ContainSubstring(origin + " @ dev"))

			d.keys("enter", "tab", "tab", "Mine", "enter")
			Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "Mine", URL: origin, Ref: "dev"}}))

			d.keys("n", origin, "enter")
			Expect(d.view()).To(ContainSubstring("already configured"))
			d.keys("esc", "d")
			Expect(saved().RepoList()).To(BeEmpty())
			Expect(a.Config.RepoList()).To(BeEmpty())
		})
	})

	DescribeTable("fills the whole terminal",
		func(width, height int, footer string, keys ...string) {
			d.send(tea.WindowSizeMsg{Width: width, Height: height})
			d.keys(keys...)
			lines := strings.Split(d.view(), "\n")
			Expect(lines).To(HaveLen(height))
			for _, l := range lines {
				Expect(lipgloss.Width(l)).To(BeNumerically("<=", width), l)
			}
			Expect(lipgloss.Width(lines[0])).To(Equal(width), "title bar spans the width")
			Expect(lines[height-1]).To(ContainSubstring(footer), "help bar is pinned to the bottom")
		},
		Entry("menu, large terminal", 140, 50, "enter select • q quit"),
		Entry("menu, small terminal", 60, 15, "q quit"),
		Entry("long repository list is clipped", 80, 20, "enter open", "enter"),
		Entry("tiny terminal", 30, 8, "enter open", "enter"),
		Entry("settings, tiny terminal", 30, 8, "enter select", "G", "up", "enter"),
		Entry("agents, small terminal", 60, 12, "enter edit", "G", "up", "enter", "down", "enter"),
		Entry("long help keeps the global keys", 60, 20, "enter open • / filter • … • esc back • ctrl+c quit", "enter"),
	)

	It("keeps the global keys in the help bar while there is room", func() {
		const hl = "a one • b two • c three"
		Expect(fitHelp(hl, "esc back", 80)).To(Equal(hl + " • esc back"))
		Expect(fitHelp(hl, "esc back", 32)).To(Equal("a one • b two • … • esc back"))
		Expect(fitHelp(hl, "esc back", 20)).To(Equal(hl+" • esc back"), "too narrow: clipped as a whole")
	})

	It("quits from the menu", func() {
		d.keys("q")
		Expect(d.quit).To(BeTrue())
	})
})
