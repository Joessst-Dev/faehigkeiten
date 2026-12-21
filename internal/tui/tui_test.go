package tui

import (
	"context"
	"fmt"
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
	model *Model
	quit  bool
}

func (d *driver) send(messages ...tea.Msg) {
	queue := messages
	for len(queue) > 0 {
		msg := queue[0]
		queue = queue[1:]
		_, cmd := d.model.Update(msg)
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
		var messages []tea.Msg
		for _, batched := range msg {
			messages = append(messages, d.run(batched)...)
		}
		return messages
	default:
		return []tea.Msg{msg}
	}
}

func (d *driver) keys(keys ...string) {
	for _, key := range keys {
		switch key {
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
			d.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		}
	}
}

func (d *driver) view() string { return d.model.View() }

// flatView is the view with every run of whitespace, line breaks and padding
// included, collapsed to one space, for text that can wrap at a width that
// depends on the length of temporary paths.
func (d *driver) flatView() string { return strings.Join(strings.Fields(d.view()), " ") }

var _ = BeforeSuite(func() { cursorMode = cursor.CursorStatic })

// absoluteDir is an absolute path on every platform.
var absoluteDir, _ = filepath.Abs(filepath.Join(string(filepath.Separator), "abs", "x"))

var _ = Describe("TUI", func() {
	var (
		session     *driver
		application *app.App
		project     string
		origin      string
		repo        *git.Repository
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

		application, err = app.New()
		Expect(err).NotTo(HaveOccurred())
		target := install.Target{Scope: agent.ScopeProject, ProjectRoot: project, Home: application.Home}
		session = &driver{model: newModel(context.Background(), application, "test", target)}
		session.send(session.model.Init())
	})

	// addRepo adds the origin repository from the menu, which leaves the
	// cursor of the menu on "Add repository", and shows its skills.
	addRepo := func() {
		GinkgoHelper()
		session.keys("down", "down", "enter") // Add repository
		Expect(session.view()).To(ContainSubstring("Add a skill repository"))
		session.keys(origin, "enter")
		Expect(session.view()).To(ContainSubstring("alpha"))
		Expect(session.view()).To(ContainSubstring("beta"))
	}

	projectLock := func() *lock.File {
		GinkgoHelper()
		lockfile, err := lock.Load(filepath.Join(project, lock.FileName))
		Expect(err).NotTo(HaveOccurred())
		return lockfile
	}

	globalLock := func() *lock.File {
		GinkgoHelper()
		lockfile, err := lock.Load(filepath.Join(application.ConfigDir, lock.GlobalFileName))
		Expect(err).NotTo(HaveOccurred())
		return lockfile
	}

	alphaPinned := func() bool {
		entry, _ := projectLock().Get("alpha")
		return entry.Pinned
	}

	commitAlpha := func(description, version, message string) {
		GinkgoHelper()
		Expect(testutil.Commit(repo, origin, map[string]string{
			"skills/alpha/SKILL.md": testutil.SkillMD("alpha", description, version),
		}, message)).To(Succeed())
	}

	// installAlphaPinned installs alpha at 1.0.0 from the versions screen of
	// the added repository and returns to its skills.
	installAlphaPinned := func() {
		session.keys("v", "down", "enter", "enter", "enter", "enter", "enter", "enter")
	}

	// openInstalled opens the installed skills from the menu as it is at start.
	openInstalled := func() { session.keys("down", "down", "down", "enter") }

	// openUpdates goes from the skills of the added repository to the updates.
	openUpdates := func() { session.keys("esc", "esc", "down", "down", "enter") }

	copyHandmade := func(body string) {
		GinkgoHelper()
		Expect(testutil.WriteFiles(project, map[string]string{
			".claude/skills/handmade/SKILL.md": testutil.SkillMD("handmade", "Copied manually", "") + body,
		})).To(Succeed())
	}

	seedIndex := func(repos ...registry.Repo) {
		GinkgoHelper()
		Expect(testutil.SeedIndex(application.Config, os.Getenv(config.EnvCacheDir), repos...)).To(Succeed())
	}

	fixtureRepo := func() registry.Repo { return registry.Repo{Name: "fixture/skills", URL: origin} }

	It("shows the main menu and the current target", func() {
		// when
		view := session.view()

		// then
		Expect(view).To(ContainSubstring("Browse repositories"))
		Expect(view).To(ContainSubstring("project " + project))
	})

	It("lists the builtin repositories", func() {
		// when
		session.keys("enter")

		// then
		Expect(session.view()).To(ContainSubstring("anthropics/skills"))
	})

	It("returns from the repositories to the menu", func() {
		// given
		session.keys("enter")

		// when
		session.keys("esc")

		// then
		Expect(session.view()).To(ContainSubstring("Browse repositories"))
	})

	It("adds a repository to the configuration", func() {
		// when
		addRepo()

		// then
		Expect(application.Config.RepoList()).To(HaveLen(1))
	})

	Context("searching after adding a repository", func() {
		BeforeEach(func() {
			seedIndex()
			addRepo()
		})

		It("opens the search from the menu", func() {
			// when
			session.keys("esc", "esc", "up", "enter") // Search skills

			// then
			Expect(session.view()).To(ContainSubstring("search:"))
		})

		It("indexes newly added repositories when searching", func() {
			// given
			session.keys("esc", "esc", "up", "enter") // Search skills

			// when
			session.keys("alpha")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("Versioned skill"))
			Expect(view).NotTo(ContainSubstring("indexing repositories"))
		})

		It("previews search results", func() {
			// given
			session.keys("esc", "esc", "up", "enter") // Search skills
			session.keys("beta")

			// when
			session.send(tea.KeyMsg{Type: tea.KeyCtrlP})

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("beta preview"))
			Expect(view).To(ContainSubstring("Unversioned skill"))
		})
	})

	Context("on a search screen with an index", func() {
		var search *searchScreen

		BeforeEach(func() {
			search = newSearchScreen(session.model.env)
			search.index = registry.NewIndex()
		})

		It("shows indexing progress above the results", func() {
			// given
			search.indexStatus = registry.IndexStatus{Building: true, Done: 3, Total: 19}

			// when
			view := search.View()

			// then
			Expect(view).To(ContainSubstring("indexing repositories 3/19"))
		})

		It("hides the indexing progress once the index is built", func() {
			// given
			search.indexStatus = registry.IndexStatus{Building: false, Done: 3, Total: 19}

			// when
			view := search.View()

			// then
			Expect(view).NotTo(ContainSubstring("indexing repositories"))
		})
	})

	Context("installing a skill of an added repository", func() {
		BeforeEach(func() { addRepo() })

		It("asks where to install it", func() {
			// when
			session.keys("enter") // install alpha (cursor on first skill)

			// then
			Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
		})

		It("asks for the project directory", func() {
			// given
			session.keys("enter")

			// when
			session.keys("enter") // Project

			// then
			Expect(session.view()).To(ContainSubstring("project directory"))
		})

		It("asks which agents should get it, with Claude Code preselected", func() {
			// given
			session.keys("enter", "enter")

			// when
			session.keys("enter") // keep prefilled directory

			// then
			Expect(session.view()).To(ContainSubstring("Which agents"))
			Expect(session.view()).To(ContainSubstring("[x] Claude Code"))
		})

		It("offers version tracking for a versioned skill", func() {
			// given
			session.keys("enter", "enter", "enter")

			// when
			session.keys("enter") // agents

			// then
			Expect(session.view()).To(ContainSubstring("Track version"))
		})

		It("installs it with version tracking", func() {
			// given
			session.keys("enter", "enter", "enter", "enter")

			// when
			session.keys("enter", "enter") // tracking + confirm

			// then
			Expect(session.view()).To(ContainSubstring("✓ alpha"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
			entry, ok := projectLock().Get("alpha")
			Expect(ok).To(BeTrue())
			Expect(entry.Tracking).To(Equal(lock.TrackVersion))
			Expect(entry.Version).To(Equal("1.0.0"))
		})

		It("keeps lockfile changes made while the wizard is open", func() {
			// given
			session.keys("enter", "enter", "enter") // install alpha: target, directory
			Expect(session.view()).To(ContainSubstring("Which agents"))
			lockfile := projectLock()
			lockfile.Upsert(lock.Entry{Name: "other", Source: "x", Path: "x", Agents: []string{"claude-code"}, Tracking: lock.TrackNone})
			Expect(lockfile.Save()).To(Succeed())

			// when
			session.keys("enter", "enter", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("✓ alpha"))
			_, ok := projectLock().Get("other")
			Expect(ok).To(BeTrue(), "the install must not write back a stale lockfile")
		})

		It("cancels the wizard when the target picker is closed", func() {
			// given
			session.keys("enter")

			// when
			session.keys("esc")

			// then
			Expect(session.view()).To(ContainSubstring("space select"))
		})

		It("filters lists", func() {
			// when
			session.keys("/", "bet")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("beta"))
			Expect(strings.Count(view, "alpha")).To(BeZero())
		})

		Context("with alpha installed with version tracking and a newer version upstream", func() {
			BeforeEach(func() {
				session.keys("enter", "enter", "enter", "enter", "enter", "enter", "enter")
				commitAlpha("Versioned skill", "1.1.0", "bump")
				session.keys("esc", "esc") // back to menu
				Expect(session.view()).To(ContainSubstring("Browse repositories"))
			})

			It("offers the newer version", func() {
				// when
				session.keys("down", "down", "enter") // Check for updates (cursor stays on "Add repository")

				// then
				Expect(session.view()).To(ContainSubstring("1.0.0 → 1.1.0"))
			})

			It("updates the skill", func() {
				// given
				session.keys("down", "down", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("updated 1 skill(s)"))
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Version).To(Equal("1.1.0"))
			})
		})
	})

	Context("with a newer version of alpha upstream", func() {
		BeforeEach(func() {
			commitAlpha("Versioned skill", "2.0.0", "bump")
			addRepo()
		})

		It("lists the versions of a skill", func() {
			// when
			session.keys("v") // versions of alpha

			// then
			Expect(session.view()).To(ContainSubstring("v2.0.0"))
			Expect(session.view()).To(ContainSubstring("latest"))
		})

		It("asks where to install an older version", func() {
			// given
			session.keys("v")

			// when
			session.keys("down", "enter") // v1.0.0

			// then
			Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
		})

		It("has no tracking step for pinned installs", func() {
			// given
			session.keys("v", "down", "enter")
			session.keys("enter", "enter") // Project, prefilled directory

			// when
			session.keys("enter") // agents

			// then
			Expect(session.view()).To(ContainSubstring("pinned at 1.0.0"))
		})

		It("installs an older version pinned", func() {
			// given
			session.keys("v", "down", "enter", "enter", "enter", "enter")

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("✓ alpha"))
			Expect(os.ReadFile(filepath.Join(project, ".claude", "skills", "alpha", "SKILL.md"))).To(ContainSubstring("version: 1.0.0"))
			entry, _ := projectLock().Get("alpha")
			Expect(entry.Pinned).To(BeTrue())
			Expect(entry.Version).To(Equal("1.0.0"))
		})

		Context("with alpha installed pinned at 1.0.0", func() {
			BeforeEach(func() {
				installAlphaPinned()
				Expect(alphaPinned()).To(BeTrue())
			})

			It("shows the pin and the newer version on the updates screen", func() {
				// when
				openUpdates()

				// then
				Expect(session.view()).To(ContainSubstring("pinned • newer version available"))
			})

			It("does not update a pinned skill that is not selected", func() {
				// given
				openUpdates()

				// when
				session.keys("enter") // nothing is selected

				// then
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Version).To(Equal("1.0.0"))
			})

			It("unpins and updates it from the updates screen", func() {
				// given
				openUpdates()
				session.keys("enter")

				// when
				session.keys("u")

				// then
				Expect(session.view()).To(ContainSubstring("updated 1 skill(s)"))
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Pinned).To(BeFalse())
				Expect(entry.Version).To(Equal("2.0.0"))
			})

			It("offers the latest version on the versions screen", func() {
				// when
				session.keys("v")

				// then
				Expect(session.view()).To(ContainSubstring("latest"))
			})

			It("asks for a tracking mode when installing the latest version", func() {
				// given
				session.keys("v")

				// when
				session.keys("enter", "enter", "enter", "enter") // latest; target, directory, agents

				// then
				Expect(session.view()).To(ContainSubstring("Track version"))
			})

			It("installs the latest version unpinned from the versions screen", func() {
				// given
				session.keys("v", "enter", "enter", "enter", "enter")

				// when
				session.keys("enter", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("✓ alpha"))
				Expect(session.view()).To(ContainSubstring("version 2.0.0"))
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Pinned).To(BeFalse())
				Expect(entry.Version).To(Equal("2.0.0"))
			})

			It("shows the kept pin instead of a tracking step when it is installed again", func() {
				// when
				session.keys("enter", "enter", "enter", "enter") // install alpha from the skills screen: target, directory, agents

				// then
				Expect(session.view()).To(ContainSubstring("pinned at 1.0.0"), "the summary shows the kept pin, no tracking step")
			})

			It("keeps a pinned skill at its version when it is installed again", func() {
				// given
				session.keys("enter", "enter", "enter", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("✓ alpha"))
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Pinned).To(BeTrue())
				Expect(entry.Version).To(Equal("1.0.0"))
			})

			Context("and modified locally", func() {
				var notes string

				BeforeEach(func() {
					notes = filepath.Join(project, ".claude", "skills", "alpha", "notes.md")
					Expect(testutil.WriteFiles(project, map[string]string{".claude/skills/alpha/notes.md": "mine"})).To(Succeed())
				})

				It("shows that the pinned skill is modified locally", func() {
					// when
					openUpdates()

					// then
					Expect(session.view()).To(ContainSubstring("pinned • newer version available • locally modified"))
				})

				It("asks before unpinning it", func() {
					// given
					openUpdates()

					// when
					session.keys("u")

					// then
					Expect(session.view()).To(ContainSubstring("overwriting your changes? (y/n)"))
				})

				It("keeps the pin and the local changes when unpinning is declined", func() {
					// given
					openUpdates()
					session.keys("u")

					// when
					session.keys("n")

					// then
					Expect(alphaPinned()).To(BeTrue())
					Expect(notes).To(BeAnExistingFile())
				})

				It("unpins it once confirmed", func() {
					// given
					openUpdates()
					session.keys("u", "n")

					// when
					session.keys("u", "y")

					// then
					Expect(session.view()).To(ContainSubstring("updated 1 skill(s)"))
					Expect(alphaPinned()).To(BeFalse())
				})
			})

			Context("and upstream back at the pinned version", func() {
				BeforeEach(func() { commitAlpha("Versioned skill", "1.0.0", "revert") })

				It("offers to unpin it", func() {
					// when
					openUpdates()

					// then
					Expect(session.view()).To(ContainSubstring("press u to unpin"))
				})

				It("reports unpinning a skill that is already at the latest version", func() {
					// given
					openUpdates()

					// when
					session.keys("u")

					// then
					Expect(session.view()).To(ContainSubstring("unpinned alpha"))
					Expect(alphaPinned()).To(BeFalse())
				})
			})
		})
	})

	Context("with a commit after the repository was opened", func() {
		BeforeEach(func() {
			addRepo()
			Expect(testutil.Commit(repo, origin, map[string]string{"skills/alpha/fix.md": "fixed"}, "fix without a bump")).To(Succeed())
		})

		It("offers the latest version unpinned", func() {
			// when
			session.keys("v")

			// then
			Expect(session.view()).To(ContainSubstring("latest (unpinned)"))
		})

		It("installs the newest commit of the latest version even when the skills screen is older", func() {
			// given
			session.keys("v")

			// when
			session.keys("enter", "enter", "enter", "enter", "enter", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("✓ alpha"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha", "fix.md")).To(BeAnExistingFile())
			Expect(alphaPinned()).To(BeFalse())
		})
	})

	Context("with skills whose SKILL.md is not valid YAML", func() {
		BeforeEach(func() {
			files := map[string]string{
				"skills/broken/SKILL.md": "---\nname: [unclosed\n---\n",
				"skills/colon/SKILL.md":  "---\nname: colon\ndescription: Use when wiring: install it.\n---\n",
			}
			for i := 1; i <= 8; i++ {
				files[fmt.Sprintf("skills/wire%d/SKILL.md", i)] = fmt.Sprintf("---\nname: wire%d\ndescription: Wire %d: install it.\n---\n", i, i)
			}
			Expect(testutil.Commit(repo, origin, files, "frontmatter")).To(Succeed())
			addRepo()
		})

		It("keeps the last skill on screen below the skipped skills on a narrow terminal", func() {
			// given
			session.send(tea.WindowSizeMsg{Width: 80, Height: 14})

			// when
			session.keys("G")

			// then
			Expect(session.view()).To(ContainSubstring("Wire 8: install it."))
		})

		It("keeps every result on screen after installing several skills read leniently", func() {
			// given
			session.send(tea.WindowSizeMsg{Width: 80, Height: 24})
			session.keys("a", "enter", "down", "enter", "enter") // select all, install, global, agents

			// when
			session.keys("enter", "enter") // policy + confirm

			// then
			view := session.flatView()
			for _, name := range []string{"alpha", "beta", "colon", "wire1", "wire8"} {
				Expect(view).To(ContainSubstring("✓ "+name), name)
			}
			Expect(strings.Count(view, "other agents may skip")).To(Equal(1))
		})

		It("names the skills it skipped", func() {
			// when
			view := session.flatView()

			// then
			Expect(view).To(ContainSubstring("skipping skills/broken/SKILL.md: invalid frontmatter: yaml: line 1: did not find expected ',' or ']'"))
		})

		It("warns after installing a skill read leniently", func() {
			// given
			session.keys("down", "down", "enter", "enter", "enter", "enter") // colon, project, keep directory, agents

			// when
			session.keys("enter", "enter") // tracking + confirm

			// then
			Expect(session.flatView()).To(ContainSubstring("✓ colon"))
			Expect(session.flatView()).To(ContainSubstring("its SKILL.md is not valid YAML"))
		})
	})

	Context("installing several skills globally", func() {
		BeforeEach(func() {
			addRepo()
			session.keys("a", "enter")    // select all, install
			session.keys("down", "enter") // Global
		})

		It("offers tracking policies", func() {
			// when
			session.keys("enter") // agents (default claude-code)

			// then
			Expect(session.view()).To(ContainSubstring("Version, otherwise hash"))
		})

		It("installs them with hash tracking for unversioned ones", func() {
			// given
			session.keys("enter")

			// when
			session.keys("enter", "enter") // policy + confirm

			// then
			Expect(session.view()).To(ContainSubstring("✓ beta"))
			beta, ok := globalLock().Get("beta")
			Expect(ok).To(BeTrue())
			Expect(beta.Tracking).To(Equal(lock.TrackHash))
			Expect(beta.Hash).To(HavePrefix("sha256:"))
			Expect(filepath.Join(application.Home, ".claude", "skills", "beta", "SKILL.md")).To(BeAnExistingFile())
		})
	})

	Context("with a license in the repository", func() {
		BeforeEach(func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"LICENSE": "Apache License\nVersion 2.0, January 2004\nfull terms",
			}, "license")).To(Succeed())
			addRepo()
		})

		It("shows the license of repository skills in the list", func() {
			// when
			view := session.view()

			// then
			Expect(view).To(ContainSubstring("Versioned skill • Apache-2.0"))
		})

		It("shows the license text of a repository skill", func() {
			// when
			session.keys("l")

			// then
			Expect(session.view()).To(ContainSubstring("full terms"))
		})

		Context("with alpha installed", func() {
			BeforeEach(func() {
				session.keys("enter", "enter", "enter", "enter", "enter", "enter") // install alpha
				Expect(session.view()).To(ContainSubstring("✓ alpha"))
				session.keys("enter", "esc", "esc")
			})

			It("shows the license of installed skills in the list", func() {
				// when
				session.keys("down", "enter") // Installed skills

				// then
				Expect(session.view()).To(ContainSubstring("Apache-2.0"))
			})

			It("shows the license text of an installed skill", func() {
				// given
				session.keys("down", "enter")

				// when
				session.keys("l")

				// then
				Expect(session.view()).To(ContainSubstring("alpha license"))
				Expect(session.view()).To(ContainSubstring("full terms"))
			})

			It("returns from the license to the installed skills", func() {
				// given
				session.keys("down", "enter", "l")

				// when
				session.keys("esc")

				// then
				Expect(session.view()).To(ContainSubstring("lockfile:"))
			})
		})
	})

	Context("with several files in a skill", func() {
		BeforeEach(func() {
			Expect(testutil.Commit(repo, origin, map[string]string{
				"skills/alpha/SKILL.md":          testutil.SkillMD("alpha", "Versioned skill", "1.0.0") + "Use the helper script.\n",
				"skills/alpha/scripts/helper.sh": "#!/bin/sh\necho \x1b[2Jcleared\n",
				"skills/alpha/logo.png":          "\x89PNG\x00\x00",
			}, "files")).To(Succeed())
			addRepo()
		})

		It("previews a skill and its files before installing it", func() {
			// when
			session.keys("p")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("alpha preview"))
			Expect(view).To(ContainSubstring("3 files"))
			Expect(view).To(ContainSubstring("Use the helper script."))
			Expect(view).To(ContainSubstring("scripts/helper.sh"))
		})

		It("does not show binary files", func() {
			// given
			session.keys("p")

			// when
			session.keys("down") // logo.png

			// then
			Expect(session.view()).To(ContainSubstring("Binary file"))
		})

		It("reads the next file with control characters escaped", func() {
			// given
			session.keys("p", "down")

			// when
			session.keys("tab", "]") // read, next file

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("echo  [2Jcleared"))
			Expect(view).NotTo(ContainSubstring("\x1b[2J"))
			Expect(view).To(ContainSubstring("[/] previous/next file"))
		})

		It("returns from the preview to the skills", func() {
			// given
			session.keys("p", "down", "tab", "]")

			// when
			session.keys("tab", "esc")

			// then
			Expect(session.view()).To(ContainSubstring("enter install"))
		})

		It("installs from the preview", func() {
			// given
			session.keys("p")

			// when
			session.keys("i")

			// then
			Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
		})

		It("returns to the skills, not the preview, when the install is cancelled", func() {
			// given
			session.keys("p", "i")

			// when
			session.keys("esc")

			// then
			Expect(session.view()).To(ContainSubstring("p preview"))
		})
	})

	Context("with alpha pinned at 1.0.0 in the target and a newer version upstream", func() {
		BeforeEach(func() {
			ctx := context.Background()
			installer, err := application.Installer(session.model.env.target)
			Expect(err).NotTo(HaveOccurred())
			found, err := application.FindSkill(ctx, origin, "", "alpha", false)
			Expect(err).NotTo(HaveOccurred())
			request, err := application.Prepare(ctx, installer, found.Checkout, found.Skill, app.Selector{Version: "1.0.0"}, true)
			Expect(err).NotTo(HaveOccurred())
			claude, _ := application.Agents.Get("claude-code")
			request.Agents, request.Tracking = []agent.Agent{claude}, lock.TrackVersion
			_, err = installer.Install(request)
			Expect(err).NotTo(HaveOccurred())
			Expect(installer.Lock.Save()).To(Succeed())
			commitAlpha("Second version", "2.0.0", "v2")

			addRepo()
			Expect(session.view()).To(ContainSubstring("Second version"))
		})

		It("previews the version a pin in the target keeps", func() {
			// when
			session.keys("p")

			// then
			view := session.flatView()
			Expect(view).To(ContainSubstring("alpha is pinned at 1.0.0 in this target"))
			Expect(view).To(ContainSubstring("Versioned skill"))
			Expect(view).NotTo(ContainSubstring("Second version"))
		})

		It("asks where to install the previewed skill", func() {
			// given
			session.keys("p")

			// when
			session.keys("i")

			// then
			Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
		})

		// Installing into another target, which has no pin, gives the newest
		// version unpinned, as enter on the skills screen does.
		It("installs the newest version unpinned into a target without the pin", func() {
			// given
			session.keys("p", "i")
			session.keys("down", "enter") // Global
			session.keys("enter")         // agents (default claude-code)

			// when
			session.keys("enter", "enter") // tracking + confirm

			// then
			Expect(session.view()).To(ContainSubstring("✓ alpha"))
			entry, ok := globalLock().Get("alpha")
			Expect(ok).To(BeTrue())
			Expect(entry.Version).To(Equal("2.0.0"))
			Expect(entry.Pinned).To(BeFalse())
			latest, err := application.FindSkill(context.Background(), origin, "", "alpha", false)
			Expect(err).NotTo(HaveOccurred())
			Expect(entry.Commit).To(Equal(latest.Checkout.Commit))
		})
	})

	It("warns when the lockfile of the target cannot be read", func() {
		// given
		addRepo()
		Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("skills: [unclosed\n"), 0o644)).To(Succeed())

		// when
		session.keys("p")

		// then
		view := session.flatView()
		Expect(view).To(ContainSubstring("the lockfile of this target could not be read"))
		Expect(view).To(ContainSubstring("Versioned skill"))
	})

	It("marks files with unprintable names", func() {
		// given
		if runtime.GOOS == "windows" {
			Skip("Windows does not allow control characters in file names")
		}
		local := filepath.Join(GinkgoT().TempDir(), "local")
		Expect(testutil.WriteFiles(local, map[string]string{
			"evil/SKILL.md":         testutil.SkillMD("evil", "", ""),
			"evil/scripts/\x01x.sh": "hidden",
		})).To(Succeed())
		session.keys("down", "down", "enter", local, "enter") // Add repository

		// when
		session.keys("p")

		// then
		view := session.flatView()
		Expect(view).To(ContainSubstring(`"scripts/\x01x.sh" unprintable`))
		Expect(view).To(ContainSubstring("1 file with control characters in the name"))
		Expect(view).NotTo(ContainSubstring("\x01"))
	})

	It("previews an older version", func() {
		// given
		commitAlpha("Second version", "2.0.0", "v2")
		addRepo()
		session.keys("v")
		Expect(session.view()).To(ContainSubstring("v1.0.0"))

		// when
		session.keys("down", "p")

		// then
		view := session.view()
		Expect(view).To(ContainSubstring("Versioned skill"))
		Expect(view).NotTo(ContainSubstring("Second version"))
	})

	Context("with a skill copied by hand with a body", func() {
		BeforeEach(func() {
			copyHandmade("handmade body\n")
			openInstalled()
		})

		It("previews installed skills", func() {
			// when
			session.keys("p")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("handmade preview"))
			Expect(view).To(ContainSubstring("handmade body"))
			Expect(view).NotTo(ContainSubstring("i install"))
		})

		It("does not install from the preview of an installed skill", func() {
			// given
			session.keys("p")

			// when
			session.keys("i")

			// then
			Expect(session.view()).To(ContainSubstring("handmade preview"))
		})
	})

	Context("with a skill copied by hand", func() {
		BeforeEach(func() {
			copyHandmade("")
			openInstalled()
		})

		It("reports skills without a license", func() {
			// when
			session.keys("l")

			// then
			Expect(session.view()).To(ContainSubstring("declares no license"))
		})

		It("shows skills that were not installed by faehigkeiten", func() {
			// when
			view := session.view()

			// then
			Expect(view).To(ContainSubstring("handmade"))
			Expect(view).To(ContainSubstring("not managed"))
		})

		It("asks before deleting a skill that was not installed by faehigkeiten", func() {
			// when
			session.keys("d")

			// then
			Expect(session.view()).To(ContainSubstring("not installed by faehigkeiten"))
		})

		It("keeps the skill when deleting is declined", func() {
			// given
			session.keys("d")

			// when
			session.keys("n")

			// then
			Expect(filepath.Join(project, ".claude", "skills", "handmade")).To(BeADirectory())
		})

		It("removes skills that were not installed by faehigkeiten once confirmed", func() {
			// given
			session.keys("d", "n")

			// when
			session.keys("d", "y")

			// then
			Expect(session.view()).To(ContainSubstring("removed handmade"))
			Expect(filepath.Join(project, ".claude", "skills", "handmade")).NotTo(BeAnExistingFile())
		})
	})

	Context("with beta installed", func() {
		BeforeEach(func() {
			addRepo()
			session.keys("down", "enter", "enter", "enter", "enter") // beta → project → dir → agents
			session.keys("enter", "enter")                           // tracking (hash) + confirm
			Expect(session.view()).To(ContainSubstring("✓ beta"))
			session.keys("enter", "esc", "esc")
		})

		It("shows installed skills, managed ones without a checkbox column", func() {
			// when
			session.keys("down", "enter") // Installed skills (cursor stays on "Add repository")

			// then
			Expect(session.view()).To(ContainSubstring("› beta hash "))
		})

		It("asks before removing an installed skill", func() {
			// given
			session.keys("down", "enter")

			// when
			session.keys("d")

			// then
			Expect(session.view()).To(ContainSubstring("Remove beta"))
		})

		It("removes an installed skill", func() {
			// given
			session.keys("down", "enter", "d")

			// when
			session.keys("y")

			// then
			Expect(session.view()).To(ContainSubstring("removed beta"))
			Expect(filepath.Join(project, ".claude", "skills", "beta")).NotTo(BeAnExistingFile())
		})

		Context("changing its tracking mode", func() {
			BeforeEach(func() { session.keys("down", "enter") }) // Installed skills

			It("lists the tracking modes of an installed skill", func() {
				// when
				session.keys("c")

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("How should beta be checked for updates?"))
				Expect(view).To(ContainSubstring("checks whether upstream declares one"))
			})

			It("explains that version tracking needs a version", func() {
				// given
				session.keys("c")

				// when
				session.keys("up", "enter") // version tracking: upstream has no version either

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("How should beta be checked for updates?"))
				Expect(view).To(ContainSubstring("no version, installed or upstream"))
			})

			It("switches to untracked", func() {
				// given
				session.keys("c", "up", "enter")

				// when
				session.keys("down", "down", "enter") // Untracked

				// then
				Expect(session.view()).To(ContainSubstring("beta now uses untracked"))
				entry, _ := projectLock().Get("beta")
				Expect(entry.Tracking).To(Equal(lock.TrackNone))
				Expect(entry.Hash).To(BeEmpty())
			})

			It("switches back to hash tracking", func() {
				// given
				session.keys("c", "up", "enter", "down", "down", "enter")

				// when
				session.keys("c", "up", "enter")

				// then
				entry, _ := projectLock().Get("beta")
				Expect(entry.Tracking).To(Equal(lock.TrackHash))
				Expect(entry.Hash).NotTo(BeEmpty())
			})

			It("switches to version tracking once upstream declares a version", func() {
				// given
				session.keys("c", "up", "enter", "down", "down", "enter", "c", "up", "enter")
				Expect(testutil.Commit(repo, origin, map[string]string{
					"skills/beta/SKILL.md": testutil.SkillMD("beta", "Unversioned skill", "2.0.0"),
				}, "version beta")).To(Succeed())

				// when
				session.keys("c", "up", "enter") // version tracking, now that upstream declares one

				// then
				Expect(session.view()).To(ContainSubstring("beta now uses version 0.0.0"))
				entry, _ := projectLock().Get("beta")
				Expect(entry.Tracking).To(Equal(lock.TrackVersion))
				Expect(entry.Version).To(Equal(install.UnknownVersion))
			})
		})
	})

	Context("with alpha pinned in the lockfile", func() {
		BeforeEach(func() {
			lockfile := projectLock()
			lockfile.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code"}, Tracking: lock.TrackVersion, Version: "1.0.0", Pinned: true})
			Expect(lockfile.Save()).To(Succeed())
			openInstalled()
		})

		It("explains why a pinned skill cannot change its tracking mode", func() {
			// when
			session.keys("c")

			// then
			Expect(session.view()).To(ContainSubstring("unpin it first"))
		})

		It("keeps the tracking mode of a pinned skill", func() {
			// given
			session.keys("c")

			// when
			session.keys("down", "enter")

			// then
			entry, _ := projectLock().Get("alpha")
			Expect(entry.Tracking).To(Equal(lock.TrackVersion))
		})
	})

	Context("on the installed skills screen without a lockfile", func() {
		BeforeEach(func() { openInstalled() })

		It("notes that the lockfile is not created yet", func() {
			// when
			view := session.flatView()

			// then
			// The lockfile path comes first, so the note can wrap.
			Expect(view).To(ContainSubstring("(not created yet)"))
		})

		It("creates the lockfile", func() {
			// when
			session.keys("i")

			// then
			Expect(session.flatView()).To(ContainSubstring("created the lockfile"))
			Expect(projectLock().Exists()).To(BeTrue())
			Expect(session.flatView()).NotTo(ContainSubstring("(not created yet)"))
		})

		It("keeps a lockfile created elsewhere while the screen was open", func() {
			// given
			lockfile := projectLock()
			lockfile.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code"}, Tracking: lock.TrackNone})
			Expect(lockfile.Save()).To(Succeed())

			// when
			session.keys("i")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("already exists"))
			Expect(view).To(ContainSubstring("alpha"))
			Expect(projectLock().Skills).To(HaveLen(1))
		})

		It("shows why a lockfile created elsewhere cannot be loaded", func() {
			// given
			Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("version: 99\n"), 0o644)).To(Succeed())

			// when
			session.keys("i")

			// then
			Expect(session.view()).To(ContainSubstring("please upgrade"))
		})

		It("ignores creating the lockfile once it could not be loaded", func() {
			// given
			Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("version: 99\n"), 0o644)).To(Succeed())
			session.keys("i")

			// when
			session.keys("i") // nothing loaded: ignored

			// then
			Expect(session.view()).To(ContainSubstring("please upgrade"))
		})
	})

	Context("with a lockfile that cannot be loaded", func() {
		BeforeEach(func() {
			Expect(os.WriteFile(filepath.Join(project, lock.FileName), []byte("version: 99\n"), 0o644)).To(Succeed())
		})

		It("shows why the lockfile cannot be loaded", func() {
			// when
			openInstalled()

			// then
			Expect(session.view()).To(ContainSubstring("please upgrade"))
		})

		It("does not crash creating a lockfile when it could not be loaded", func() {
			// given
			openInstalled()

			// when
			session.keys("i")

			// then
			Expect(session.view()).To(ContainSubstring("please upgrade"))
		})
	})

	Context("with a skills CLI lockfile", func() {
		// writeSkillsLock writes a skills CLI lockfile with alpha at the head
		// of the origin and the given further skills.
		writeSkillsLock := func(moreSkills string) {
			GinkgoHelper()
			head, err := repo.Head()
			Expect(err).NotTo(HaveOccurred())
			Expect(os.WriteFile(filepath.Join(project, "skills-lock.json"), []byte(`{"version":2,"skills":{
				"alpha":{"source":"`+testutil.FileURL(origin)+`","sourceType":"git","commit":"`+head.Hash().String()+`","skillPath":"skills/alpha/SKILL.md","computedHash":"x"}`+
				moreSkills+`}}`), 0o644)).To(Succeed())
		}
		docs := `,
				"docs":{"source":"https://example.com","sourceType":"well-known","computedHash":"y"}`

		It("shows the skills of a skills CLI lockfile", func() {
			// given
			writeSkillsLock(docs)

			// when
			openInstalled()

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("skills-lock.json"))
			Expect(view).To(MatchRegexp(`alpha.*missing`))
			Expect(view).To(MatchRegexp(`docs.*skills CLI only`))
		})

		It("restores the missing skills of a skills CLI lockfile", func() {
			// given
			writeSkillsLock(docs)
			openInstalled()

			// when
			session.keys("r")

			// then
			Expect(session.view()).To(ContainSubstring("restored alpha"))
			Expect(filepath.Join(project, ".agents", "skills", "alpha", "SKILL.md")).To(BeAnExistingFile())
			Expect(session.view()).NotTo(MatchRegexp(`alpha.*missing`))
		})

		It("explains how to remove skills that only the skills CLI manages", func() {
			// given
			writeSkillsLock(docs)
			openInstalled()
			session.keys("r")

			// when
			session.keys("down", "d") // docs

			// then
			Expect(session.view()).To(ContainSubstring("npx skills remove docs"))
		})

		It("renders while missing skills are restored in the background", func() {
			// given
			writeSkillsLock("")
			openInstalled()

			// when / then
			_, restore := session.model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
			Expect(restore).NotTo(BeNil())
			done := make(chan tea.Msg)
			go func() { done <- restore() }()
			var restored tea.Msg
			for restored == nil {
				Expect(session.view()).To(ContainSubstring("restoring"), "rendering must not read the lockfile the restore changes")
				select {
				case restored = <-done:
				default:
				}
			}
		})

		It("reports the skills restored in the background once the restore finishes", func() {
			// given
			writeSkillsLock("")
			openInstalled()
			_, restore := session.model.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("r")})
			Expect(restore).NotTo(BeNil())
			restored := restore()

			// when
			session.send(restored)

			// then
			Expect(session.view()).To(ContainSubstring("restored alpha"))
		})
	})

	Describe("managing unmanaged skills", func() {
		BeforeEach(func() {
			seedIndex(fixtureRepo())
			Expect(testutil.WriteFiles(project, map[string]string{
				".claude/skills/alpha/SKILL.md": testutil.SkillMD("alpha", "Versioned skill", "1.0.0"),
				".claude/skills/beta/SKILL.md":  testutil.SkillMD("beta", "changed by hand", ""),
			})).To(Succeed())
			openInstalled()
			Expect(session.view()).To(ContainSubstring("m manage"))
		})

		unmanagedAlpha := func() (*install.Installer, install.Found) {
			GinkgoHelper()
			installer, err := application.Installer(session.model.env.target)
			Expect(err).NotTo(HaveOccurred())
			found, err := app.FindUnmanaged(installer, "alpha")
			Expect(err).NotTo(HaveOccurred())
			return installer, found
		}

		// lookUp runs the lookup of a screen like Bubble Tea would, on its own
		// goroutine, while this goroutine changes the configuration as the UI
		// does. Under -race this fails if a lookup reads Config.
		lookUp := func(lookupScreen screen) tea.Msg {
			cmds := tea.BatchMsg{lookupScreen.Init()}
			if batch, ok := cmds[0]().(tea.BatchMsg); ok {
				cmds = batch
			}
			// Run every command at once so the spinner tick does not
			// delay the lookup; the routed message is its result.
			got := make(chan tea.Msg, len(cmds))
			for _, cmd := range cmds {
				if cmd == nil {
					continue
				}
				go func() {
					defer GinkgoRecover()
					if result, ok := cmd().(routed); ok {
						got <- result.msg
					}
				}()
			}
			// A missing local repository, so an index build that sees it
			// fails at once instead of going to the network.
			other := filepath.Join(GinkgoT().TempDir(), "missing")
			timeout := time.After(time.Minute)
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case msg := <-got:
					return msg
				case <-timeout:
					Fail("the lookup did not finish")
				case <-ticker.C:
					application.Config.AddRepo(config.Repo{URL: other})
					application.Config.RemoveRepo(other)
				}
			}
		}

		It("lists the identical sources found in the known repositories", func() {
			// when
			session.keys("m")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("Where does this skill come from?"))
			Expect(view).To(ContainSubstring("fixture/skills"))
			Expect(view).To(ContainSubstring("identical"))
		})

		It("compares the copy with the chosen source", func() {
			// given
			session.keys("m")

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("Your copy is identical to upstream"))
		})

		It("adopts from an identical source found in the known repositories", func() {
			// given
			session.keys("m", "enter")

			// when
			session.keys("enter") // Track version

			// then
			Expect(session.view()).To(ContainSubstring("alpha is now managed from origin (Track version)"))
		})

		It("records the adopted skill with its source and version", func() {
			// given
			session.keys("m", "enter", "enter")

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("version 1.0.0"))
			entry, ok := projectLock().Get("alpha")
			Expect(ok).To(BeTrue())
			Expect(entry.Path).To(Equal("skills/alpha"))
			Expect(entry.Version).To(Equal("1.0.0"))
		})

		It("shows that the only known source differs from the local copy", func() {
			// when
			session.keys("down", "m") // beta

			// then
			Expect(session.view()).To(ContainSubstring("differs from local copy"))
		})

		It("asks which skill of a repository entered by hand it is", func() {
			// given
			session.keys("down", "m")
			session.keys("down", "enter") // Other repository…

			// when
			session.keys(origin, "enter")

			// then
			Expect(session.view()).To(ContainSubstring("Which skill in origin is it?"))
		})

		It("compares the copy with the skill chosen in the repository entered by hand", func() {
			// given
			session.keys("down", "m", "down", "enter", origin, "enter")

			// when
			session.keys("enter") // cursor is on beta

			// then
			Expect(session.view()).To(ContainSubstring("Your copy differs from upstream"))
		})

		It("adopts from a repository entered by hand and keeps local changes", func() {
			// given
			session.keys("down", "m", "down", "enter", origin, "enter", "enter")

			// when
			session.keys("enter") // Track content hash

			// then
			Expect(session.view()).To(ContainSubstring("beta is now managed"))
			entry, _ := projectLock().Get("beta")
			Expect(entry.Tracking).To(Equal(lock.TrackHash))
			data, err := os.ReadFile(filepath.Join(project, ".claude", "skills", "beta", "SKILL.md"))
			Expect(err).NotTo(HaveOccurred())
			Expect(string(data)).To(ContainSubstring("changed by hand"))
		})

		It("looks up the sources of one skill while repositories are added or removed", func() {
			// given
			installer, found := unmanagedAlpha()

			// when
			msg := lookUp(newAdoptScreen(session.model.env, installer, found))

			// then
			Expect(msg).To(BeAssignableToTypeOf(candidatesMsg{}))
			candidates := msg.(candidatesMsg)
			Expect(candidates.err).NotTo(HaveOccurred())
			Expect(candidates.candidates).NotTo(BeEmpty())
			Expect(candidates.candidates[0].Entry.Repo.Name).To(Equal("fixture/skills"))
		})

		It("looks up the sources of several skills while repositories are added or removed", func() {
			// given
			installer, found := unmanagedAlpha()

			// when
			msg := lookUp(newAdoptManyScreen(session.model.env, installer, []install.Found{found}))

			// then
			Expect(msg).To(BeAssignableToTypeOf(plansMsg{}))
			plans := msg.(plansMsg)
			Expect(plans.plans).To(HaveLen(1))
			Expect(plans.plans[0].resolved).To(BeTrue(), plans.plans[0].reason)
		})

		Context("with a third skill without a known source", func() {
			BeforeEach(func() {
				Expect(testutil.WriteFiles(project, map[string]string{
					".claude/skills/mine/SKILL.md": testutil.SkillMD("mine", "", ""),
				})).To(Succeed())
				session.keys("esc", "enter") // reopen Installed to pick up mine
			})

			It("selects all unmanaged skills", func() {
				// when
				session.keys("a")

				// then
				Expect(session.view()).To(ContainSubstring("3 selected"))
			})

			It("plans to adopt the selected skills, choosing only identical sources", func() {
				// given
				session.keys("a")

				// when
				session.keys("m")

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("from origin • Track version"))
				Expect(view).To(ContainSubstring("beta differs from its only source"))
				Expect(view).To(ContainSubstring("no known repository contains a skill named mine"))
			})

			It("adopts several selected skills at once", func() {
				// given
				session.keys("a", "m")

				// when
				session.keys("l")

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("alpha is now managed from origin (Track version)"))
				Expect(view).To(ContainSubstring("beta is now managed (local only)"))
				Expect(view).To(ContainSubstring("mine is now managed (local only)"))
			})

			It("records the skills adopted at once", func() {
				// given
				session.keys("a", "m", "l")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).NotTo(ContainSubstring("not managed"))
				lockfile := projectLock()
				alpha, _ := lockfile.Get("alpha")
				Expect(alpha.Tracking).To(Equal(lock.TrackVersion))
				beta, ok := lockfile.Get("beta")
				Expect(ok).To(BeTrue())
				Expect(beta.Source).To(BeEmpty())
			})

			It("reports the selected skills that still need a source", func() {
				// given
				session.keys("a", "m") // beta and mine need a source

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("2 skill(s) still need a source"))
			})

			It("walks to the first selected skill that needs a source", func() {
				// given
				session.keys("a", "m", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("Manage beta"))
			})

			It("stops the walk when a skill is backed out of", func() {
				// given
				session.keys("a", "m", "enter", "enter")

				// when
				session.keys("esc") // back out: the walk stops

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("alpha is now managed"))
				Expect(view).To(ContainSubstring("2 skill(s) still need a source"))
			})

			It("moves the skill backed out of to the end of the walk", func() {
				// given
				session.keys("a", "m", "enter", "enter", "esc")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("Manage mine")) // beta moved to the end
			})

			It("walks on to the next skill", func() {
				// given
				session.keys("a", "m", "enter", "enter", "esc", "enter")

				// when
				session.keys("down", "enter", "enter") // mine: keep local only

				// then
				Expect(session.view()).To(ContainSubstring("Manage beta"))
			})

			It("finishes the walk with the last skill", func() {
				// given
				session.keys("a", "m", "enter", "enter", "esc", "enter", "down", "enter", "enter")

				// when
				session.keys("down", "down", "enter", "enter") // beta: keep local only

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("beta is now managed (local only)"))
				Expect(view).To(ContainSubstring("mine is now managed (local only)"))
				Expect(view).NotTo(ContainSubstring("still need a source"))
			})

			It("records every skill of the walk", func() {
				// given
				session.keys("a", "m", "enter", "enter", "esc", "enter", "down", "enter", "enter", "down", "down", "enter", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("lockfile:"))
				for _, name := range []string{"alpha", "beta", "mine"} {
					_, ok := projectLock().Get(name)
					Expect(ok).To(BeTrue(), name)
				}
			})
		})

		It("keeps the selection when the bulk screen is cancelled", func() {
			// given
			session.keys("a", "m")

			// when
			session.keys("esc")

			// then
			Expect(session.view()).To(ContainSubstring("2 selected"))
		})

		It("asks before deleting the selected skills", func() {
			// given
			session.keys("a")

			// when
			session.keys("d")

			// then
			Expect(session.view()).To(ContainSubstring("Delete the 2 selected skills?"))
		})

		It("deletes the selected skills", func() {
			// given
			session.keys("a", "d")

			// when
			session.keys("y")

			// then
			Expect(session.view()).To(ContainSubstring("removed 2 skills"))
			Expect(filepath.Join(project, ".claude", "skills", "alpha")).NotTo(BeAnExistingFile())
			Expect(filepath.Join(project, ".claude", "skills", "beta")).NotTo(BeAnExistingFile())
		})

		It("notes selections hidden by the filter", func() {
			// given
			session.keys("space")

			// when
			session.keys("/", "beta", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("1 selected (1 hidden by the filter)"))
		})

		It("keeps a skill local only", func() {
			// when
			session.keys("m", "down", "down", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("alpha is now managed (local only)"))
			entry, _ := projectLock().Get("alpha")
			Expect(entry.Source).To(BeEmpty())
		})
	})

	Context("with a locally modified skill that has an update", func() {
		var notes string

		BeforeEach(func() {
			installer, err := application.Installer(session.model.env.target)
			Expect(err).NotTo(HaveOccurred())
			loaded, err := application.Load(context.Background(), origin, "", false)
			Expect(err).NotTo(HaveOccurred())
			claude, _ := application.Agents.Get("claude-code")
			_, err = installer.Install(install.Request{Skill: loaded.Skills[0], Checkout: loaded.Checkout, Agents: []agent.Agent{claude}})
			Expect(err).NotTo(HaveOccurred())
			Expect(installer.Lock.Save()).To(Succeed())

			notes = filepath.Join(project, ".claude", "skills", "alpha", "NOTES.md")
			Expect(os.WriteFile(notes, []byte("mine"), 0o644)).To(Succeed())
			commitAlpha("Versioned skill", "1.1.0", "bump")
		})

		It("warns about updates that would overwrite local changes and does not select them", func() {
			// when
			session.keys("down", "down", "down", "down", "enter") // Check for updates

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("Warning: 1 skill(s) with updates were modified locally"))
			Expect(view).To(ContainSubstring("[ ] alpha"))
			Expect(view).To(ContainSubstring("locally modified"))
		})

		It("does not update the modified skill when nothing is selected", func() {
			// given
			session.keys("down", "down", "down", "down", "enter")

			// when
			session.keys("enter") // nothing selected: nothing happens

			// then
			Expect(notes).To(BeAnExistingFile())
		})

		It("overwrites the local changes of an explicitly selected skill", func() {
			// given
			session.keys("down", "down", "down", "down", "enter", "enter")

			// when
			session.keys("space", "enter") // explicitly selected: overwritten

			// then
			Expect(session.view()).To(ContainSubstring("updated 1 skill(s)"))
			Expect(notes).NotTo(BeAnExistingFile())
		})
	})

	Describe("favourites", func() {
		favourites := func() []config.Favourite {
			GinkgoHelper()
			loaded, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			return loaded.FavouriteList()
		}
		alpha := config.Favourite{Name: "alpha", Path: "skills/alpha"}

		BeforeEach(func() { alpha.URL = origin })

		It("marks skills of a repository", func() {
			// given
			addRepo()

			// when
			session.keys("f")

			// then
			Expect(session.view()).To(ContainSubstring("★ alpha"))
			Expect(session.view()).To(ContainSubstring("added alpha to favourites"))
			Expect(favourites()).To(Equal([]config.Favourite{alpha}))
			Expect(application.Config.IsFavourite(origin, "skills/alpha")).To(BeTrue())
		})

		It("unmarks skills of a repository", func() {
			// given
			addRepo()
			session.keys("f")

			// when
			session.keys("f")

			// then
			Expect(session.view()).NotTo(ContainSubstring("★"))
			Expect(favourites()).To(BeEmpty())
		})

		It("shows only favourites", func() {
			// given
			addRepo()
			session.keys("down", "f") // beta

			// when
			session.keys("F")

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("★ favourites only"))
			Expect(view).To(ContainSubstring("★ beta"))
			Expect(strings.Count(view, "alpha")).To(BeZero())
		})

		It("notes when no favourites are left to show", func() {
			// given
			addRepo()
			session.keys("down", "f", "F")

			// when
			session.keys("f") // the last favourite

			// then
			Expect(session.view()).To(ContainSubstring("no favourites here"))
		})

		It("shows all skills again", func() {
			// given
			addRepo()
			session.keys("down", "f", "F", "f")

			// when
			session.keys("F")

			// then
			Expect(session.view()).To(ContainSubstring("alpha"))
			Expect(session.view()).NotTo(ContainSubstring("★ favourites only"))
		})

		It("lists favourites from the menu", func() {
			// given
			addRepo()
			session.keys("down", "f", "esc", "esc") // beta

			// when
			session.keys("down", "down", "down", "enter") // Favourite skills

			// then
			view := session.view()
			Expect(view).To(ContainSubstring("Favourite skills"))
			Expect(view).To(ContainSubstring("beta"))
			Expect(view).To(ContainSubstring("skills/beta"))
		})

		It("opens the repository of a favourite", func() {
			// given
			addRepo()
			session.keys("down", "f", "esc", "esc", "down", "down", "down", "enter")

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("› [ ] ★ beta"))
		})

		It("drops favourites unmarked on the skills screen from the list", func() {
			// given
			addRepo()
			session.keys("down", "f", "esc", "esc", "down", "down", "down", "enter", "enter")

			// when
			session.keys("f", "esc") // unmarked on the skills screen

			// then
			Expect(session.view()).To(ContainSubstring("no favourites yet"))
		})

		It("removes favourites in the favourites list", func() {
			// given
			Expect(application.Config.AddFavourite(alpha)).To(BeTrue())
			Expect(application.Config.Save()).To(Succeed())
			session.keys("down", "down", "down", "down", "down", "enter") // Favourite skills

			// when
			session.keys("d")

			// then
			Expect(session.view()).To(ContainSubstring("removed alpha from favourites"))
			Expect(favourites()).To(BeEmpty())
		})

		It("sorts the favourites list by name and leaves out the path of root skills", func() {
			// given
			application.Config.AddFavourite(config.Favourite{Name: "zeta", URL: origin, Path: "."})
			application.Config.AddFavourite(alpha)
			Expect(application.Config.Save()).To(Succeed())

			// when
			session.keys("down", "down", "down", "down", "down", "enter") // Favourite skills

			// then
			view := session.view()
			Expect(strings.Index(view, "alpha")).To(BeNumerically("<", strings.Index(view, "zeta")))
			Expect(view).To(ContainSubstring("origin • skills/alpha"))
			Expect(view).NotTo(ContainSubstring("origin • ."))
		})

		Context("searching the known repositories", func() {
			BeforeEach(func() { seedIndex(fixtureRepo()) })

			It("finds the skills of the known repositories", func() {
				// when
				session.keys("down", "enter", "skill") // Search skills

				// then
				Expect(session.view()).To(ContainSubstring("beta"))
			})

			It("marks search results", func() {
				// given
				session.keys("down", "enter", "skill")

				// when
				session.send(tea.KeyMsg{Type: tea.KeyCtrlF})

				// then
				Expect(favourites()).To(Equal([]config.Favourite{alpha}))
			})

			It("shows only favourite search results", func() {
				// given
				session.keys("down", "enter", "skill")
				session.send(tea.KeyMsg{Type: tea.KeyCtrlF})

				// when
				session.send(tea.KeyMsg{Type: tea.KeyCtrlO})

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("★ alpha"))
				Expect(view).NotTo(ContainSubstring("beta"))
			})

			It("opens the repository of a search result", func() {
				// when
				session.keys("down", "enter", "beta", "enter") // Search skills, open beta

				// then
				Expect(session.view()).To(ContainSubstring("› [ ] beta"))
			})

			It("shows favourites marked on a skills screen opened from the search", func() {
				// given
				session.keys("down", "enter", "beta", "enter")

				// when
				session.keys("f", "esc")

				// then
				Expect(session.view()).To(ContainSubstring("★ beta"))
			})
		})

		It("marks installed skills with a source only", func() {
			// given
			copyHandmade("")
			openInstalled()

			// when
			session.keys("f")

			// then
			Expect(session.view()).To(ContainSubstring("manage the skill with a source"))
			Expect(favourites()).To(BeEmpty())
		})
	})

	Describe("bundles", func() {
		saved := func(name string) config.Bundle {
			GinkgoHelper()
			loaded, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			bundle, _ := loaded.Bundle(name)
			return bundle
		}
		// openBundles goes from the menu, with the cursor at "Add
		// repository" as addRepo leaves it, to the bundles screen.
		openBundles := func() {
			GinkgoHelper()
			session.keys("down", "down", "down", "down", "enter")
			Expect(session.view()).To(ContainSubstring("Bundles"))
		}
		// linkSource enters source in the import form of the bundles screen.
		linkSource := func(source string) {
			session.keys("i")
			session.model.top().(*bundleFileScreen).form.inputs[0].SetValue(source)
		}
		alpha := config.BundleSkill{Name: "alpha", Path: "skills/alpha"}

		BeforeEach(func() { alpha.URL = origin })

		Context("creating a bundle from the skills of a repository", func() {
			BeforeEach(func() { addRepo() })

			It("asks for a name right away when there are no bundles yet", func() {
				// when
				session.keys("b")

				// then
				Expect(session.view()).To(ContainSubstring("A bundle is a named collection"))
			})

			It("rejects an invalid bundle name", func() {
				// given
				session.keys("b")

				// when
				session.keys("bad name", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("invalid bundle name"))
			})

			It("creates a bundle from a skill of a repository", func() {
				// given
				session.keys("b", "bad name", "enter")
				for range "bad name" {
					session.send(tea.KeyMsg{Type: tea.KeyBackspace})
				}

				// when
				session.keys("go-starter", "tab", "Go projects", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("added alpha to go-starter"))
				Expect(saved("go-starter")).To(Equal(config.Bundle{Name: "go-starter", Description: "Go projects", Skills: []config.BundleSkill{alpha}}))
			})

			Context("with the bundle go-starter", func() {
				BeforeEach(func() { session.keys("b", "go-starter", "tab", "Go projects", "enter") })

				It("asks which bundle to add several skills to", func() {
					// when
					session.keys("space", "down", "space", "b") // alpha and beta

					// then
					Expect(session.view()).To(ContainSubstring("Add alpha, beta to which bundle?"))
					Expect(session.view()).To(ContainSubstring("1 skill • Go projects"))
				})

				It("adds the skills that are not in the bundle yet", func() {
					// given
					session.keys("space", "down", "space", "b")

					// when
					session.keys("enter") // the cursor starts on the existing bundle

					// then
					Expect(session.view()).To(ContainSubstring("added 1 skill to go-starter (1 already in it)"))
					Expect(saved("go-starter").Skills).To(HaveLen(2))
				})

				It("lists the bundle with its skills", func() {
					// given
					session.keys("space", "down", "space", "b", "enter")
					session.keys("esc", "esc")

					// when
					session.keys("down", "down", "down", "down", "enter")

					// then
					Expect(session.view()).To(ContainSubstring("Bundles"))
					Expect(session.view()).To(ContainSubstring("go-starter"))
					Expect(session.view()).To(ContainSubstring("2 skills • Go projects"))
				})
			})
		})

		Context("adding a version of a skill", func() {
			BeforeEach(func() {
				commitAlpha("Versioned skill", "2.0.0", "bump")
				Expect(application.Config.CreateBundle(config.Bundle{Name: "go"})).To(Succeed())
				Expect(application.Config.Save()).To(Succeed())
				addRepo()
				session.keys("v", "down") // v1.0.0
			})

			It("asks which bundle to add the version to", func() {
				// when
				session.keys("b")

				// then
				Expect(session.view()).To(ContainSubstring("Add alpha to which bundle?"))
			})

			It("adds a pinned version from the versions screen", func() {
				// given
				session.keys("b")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("added alpha to go"))
				skills := saved("go").Skills
				Expect(skills).To(HaveLen(1))
				Expect(skills[0].Version).To(Equal("1.0.0"))
			})

			It("removes the pin when the latest version is added", func() {
				// given
				session.keys("b", "enter")

				// when
				session.keys("up", "b", "enter") // the latest version removes the pin

				// then
				Expect(session.view()).To(ContainSubstring("updated alpha in go"))
				Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}), "the default branch is stored as no ref, as on the skills screen")
			})

			It("finds the same skill added from the skills screen in the bundle", func() {
				// given
				session.keys("b", "enter", "up", "b", "enter")

				// when
				session.keys("esc", "b", "enter") // the same skill from the skills screen

				// then
				Expect(session.view()).To(ContainSubstring("alpha is already in go"))
			})
		})

		Context("with a bundle of a pinned, an unversioned and a missing skill", func() {
			BeforeEach(func() {
				commitAlpha("Versioned skill", "2.0.0", "bump")
				pinned := alpha
				pinned.Version = "1.0.0"
				Expect(application.Config.AddToBundle("go", pinned)).To(Equal(config.BundleAdded))
				Expect(application.Config.AddToBundle("go", config.BundleSkill{Name: "beta", URL: origin, Path: "skills/beta"})).To(Equal(config.BundleAdded))
				Expect(application.Config.AddToBundle("go", config.BundleSkill{Name: "gone", URL: origin, Path: "skills/gone"})).To(Equal(config.BundleAdded))
				Expect(application.Config.Save()).To(Succeed())

				session.keys("down", "down")
				openBundles()
			})

			It("opens a bundle", func() {
				// when
				session.keys("enter")

				// then
				view := session.view()
				Expect(view).To(ContainSubstring("pinned at 1.0.0"))
				Expect(view).To(ContainSubstring("latest: no version"))
				Expect(view).To(ContainSubstring("skill gone not found"))
			})

			It("asks where to install the bundle", func() {
				// given
				session.keys("enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
			})

			It("installs the skills of the bundle that could be loaded", func() {
				// given
				session.keys("enter", "enter")

				// when
				session.keys("enter", "enter", "enter") // Project, prefilled directory, agents

				// then
				Expect(session.view()).To(ContainSubstring("Installing bundle go (2 skills)"))
				Expect(session.view()).To(ContainSubstring("How should updates be tracked?"))
			})

			It("keeps the pins of the bundle and tracks the other skills by the policy", func() {
				// given
				session.keys("enter", "enter", "enter", "enter", "enter")

				// when
				session.keys("enter") // version, otherwise hash

				// then
				view := session.view()
				Expect(view).To(MatchRegexp(`alpha\s+pinned at 1.0.0`))
				Expect(view).To(MatchRegexp(`beta\s+Track content hash`))
			})

			It("installs the bundle", func() {
				// given
				session.keys("enter", "enter", "enter", "enter", "enter", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("✓ alpha"))
				Expect(session.view()).To(ContainSubstring("✓ beta"))
			})

			It("reports the skills left out and records the bundle of the installed ones", func() {
				// given
				session.keys("enter", "enter", "enter", "enter", "enter", "enter", "enter")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("left out 1 skill that could not be loaded"))
				entry, _ := projectLock().Get("alpha")
				Expect(entry.Pinned).To(BeTrue())
				Expect(entry.Version).To(Equal("1.0.0"))
				Expect(entry.Bundles).To(Equal([]string{"go"}))
				entry, _ = projectLock().Get("beta")
				Expect(entry.Tracking).To(Equal(lock.TrackHash))
				Expect(entry.Bundles).To(Equal([]string{"go"}))
			})
		})

		Context("with a bundle of one skill", func() {
			BeforeEach(func() {
				Expect(application.Config.AddToBundle("go", alpha)).To(Equal(config.BundleAdded))
				Expect(application.Config.Save()).To(Succeed())
				session.keys("down", "down")
				openBundles()
			})

			It("removes skills from a bundle", func() {
				// given
				session.keys("enter")

				// when
				session.keys("d")

				// then
				Expect(session.view()).To(ContainSubstring("removed alpha from go"))
				Expect(session.view()).To(ContainSubstring("no skills yet"))
				Expect(saved("go").Skills).To(BeEmpty())
			})

			It("lists the emptied bundle", func() {
				// given
				session.keys("enter", "d")

				// when
				session.keys("esc")

				// then
				Expect(session.view()).To(ContainSubstring("0 skills"))
			})

			It("asks before deleting a bundle", func() {
				// given
				session.keys("enter", "d", "esc")

				// when
				session.keys("d")

				// then
				Expect(session.view()).To(ContainSubstring("Delete bundle go?"))
			})

			It("keeps the bundle when deleting is declined", func() {
				// given
				session.keys("enter", "d", "esc", "d")

				// when
				session.keys("n")

				// then
				Expect(saved("go").Name).To(Equal("go"))
			})

			It("deletes bundles", func() {
				// given
				session.keys("enter", "d", "esc", "d", "n")

				// when
				session.keys("d", "y")

				// then
				Expect(session.view()).To(ContainSubstring("deleted go"))
				Expect(session.view()).To(ContainSubstring("no bundles yet"))
				Expect(saved("go").Name).To(BeEmpty())
			})
		})

		Context("extending a bundle", func() {
			// The steps of the walk through extending a bundle, in order.
			var (
				createWithTypo = []string{"n", "go", "tab", "tab", "base, typo", "enter"}
				fixParents     = []string{"ctrl+u", "base", "enter"}
				describeGo     = []string{"down", "e", "tab", "Go services", "enter"}
				extendItself   = []string{"e", "tab", "tab", "ctrl+u", "go", "enter"}
			)

			BeforeEach(func() {
				beta := config.BundleSkill{Name: "beta", URL: origin, Path: "skills/beta"}
				Expect(application.Config.AddToBundle("base", alpha)).To(Equal(config.BundleAdded))
				Expect(application.Config.AddToBundle("base", beta)).To(Equal(config.BundleAdded))
				Expect(application.Config.Save()).To(Succeed())
				session.keys("down", "down")
				openBundles()
			})

			It("reads the parents before saving a bundle", func() {
				// when
				session.keys(createWithTypo...)

				// then
				Expect(session.flatView()).To(ContainSubstring("bundle go: go extends typo"), "parents are read before saving, as the CLI does")
				Expect(saved("go").Name).To(BeEmpty())
			})

			It("creates a bundle that extends another", func() {
				// given
				session.keys(createWithTypo...)

				// when
				session.keys(fixParents...)

				// then
				Expect(session.view()).To(ContainSubstring("created go"))
				Expect(saved("go").Extends).To(Equal([]config.BundleRef{{Bundle: "base"}}))
			})

			It("edits a bundle that extends another", func() {
				// given
				session.keys(createWithTypo...)
				session.keys(fixParents...)

				// when
				session.keys(describeGo...)

				// then
				Expect(session.view()).To(ContainSubstring("saved go"))
				Expect(saved("go").Description).To(Equal("Go services"))
				Expect(session.flatView()).To(ContainSubstring("0 skills • extends base"))
			})

			It("rejects a bundle that extends itself", func() {
				// given
				session.keys(createWithTypo...)
				session.keys(fixParents...)
				session.keys(describeGo...)

				// when
				session.keys(extendItself...)

				// then
				Expect(session.view()).To(ContainSubstring("cannot extend itself"))
			})

			Context("with the bundle go extending base", func() {
				BeforeEach(func() {
					session.keys(createWithTypo...)
					session.keys(fixParents...)
					session.keys(describeGo...)
					session.keys(extendItself...)
					session.keys("esc")
				})

				It("lists the skills a bundle inherits", func() {
					// when
					session.keys("enter") // open go

					// then
					Expect(session.flatView()).To(ContainSubstring("2 skills • extends base"))
					Expect(session.flatView()).To(ContainSubstring("from base"))
				})

				It("excludes inherited skills", func() {
					// given
					session.keys("enter")

					// when
					session.keys("d")

					// then
					Expect(session.view()).To(ContainSubstring("excluded alpha (from base)"))
					Expect(saved("go").Exclude).To(Equal([]config.BundleExclude{{Name: "alpha"}}))
					Expect(session.view()).To(ContainSubstring("excluded"))
					Expect(session.flatView()).To(ContainSubstring("1 skill • extends base"))
				})

				It("asks where to install a bundle with an excluded skill", func() {
					// given
					session.keys("enter", "d")

					// when
					session.keys("enter")

					// then
					Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
				})

				It("installs the inherited skills that are not excluded", func() {
					// given
					session.keys("enter", "d", "enter")

					// when
					session.keys("enter", "enter", "enter", "enter", "enter")

					// then
					Expect(session.view()).To(ContainSubstring("✓ beta"))
					Expect(session.view()).NotTo(ContainSubstring("✓ alpha"))
				})

				It("records the bundle of the inherited skills and not the excluded ones", func() {
					// given
					session.keys("enter", "d", "enter", "enter", "enter", "enter", "enter", "enter")

					// when
					session.keys("enter")

					// then
					_, ok := projectLock().Get("alpha")
					Expect(ok).To(BeFalse(), "excluded skills are not installed")
					entry, _ := projectLock().Get("beta")
					Expect(entry.Bundles).To(Equal([]string{"go"}))
				})

				It("includes an excluded skill again", func() {
					// given
					session.keys("enter", "d", "enter", "enter", "enter", "enter", "enter", "enter", "enter")

					// when
					session.keys("end", "d") // the excluded row is last

					// then
					Expect(session.view()).To(ContainSubstring("included alpha again"))
					Expect(saved("go").Exclude).To(BeEmpty())
				})
			})
		})

		Context("on the bundles screen", func() {
			BeforeEach(func() {
				session.keys("down", "down")
				openBundles()
			})

			It("creates bundles", func() {
				// when
				session.keys("n", "web", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("created web"))
			})

			It("opens a bundle for editing", func() {
				// given
				session.keys("n", "web", "enter")

				// when
				session.keys("e")

				// then
				Expect(session.view()).To(ContainSubstring("Edit bundle"))
			})

			It("edits bundles", func() {
				// given
				session.keys("n", "web", "enter", "e")

				// when
				session.keys("-ui", "tab", "Frontend", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("saved web-ui"))
				Expect(saved("web-ui").Description).To(Equal("Frontend"))
			})

			Context("with the bundle web-ui", func() {
				var file string

				BeforeEach(func() {
					session.keys("n", "web", "enter", "e", "-ui", "tab", "Frontend", "enter")
					Expect(application.Config.AddToBundle("web-ui", alpha)).To(Equal(config.BundleAdded))
					Expect(application.Config.Save()).To(Succeed())
					file = filepath.Join(project, "web-ui.bundle.yaml")
				})

				It("proposes a file in the project to export to", func() {
					// when
					session.keys("x")

					// then
					// Temporary paths can be longer than the view is wide, so the path is
					// checked on the form rather than on the screen.
					Expect(session.model.top().(*bundleFileScreen).form.value(0)).To(Equal(file))
				})

				It("exports bundles", func() {
					// given
					session.keys("x")

					// when
					session.keys("enter")

					// then
					Expect(session.view()).To(ContainSubstring("exported web-ui to "))
					Expect(file).To(BeAnExistingFile())
				})

				It("asks for another name when an imported bundle exists", func() {
					// given
					session.keys("x", "enter")

					// when
					session.keys("i", file, "enter")

					// then
					Expect(session.view()).To(ContainSubstring("bundle already exists: web-ui; enter another name"))
				})

				It("imports bundles", func() {
					// given
					session.keys("x", "enter", "i", file, "enter")

					// when
					session.keys("tab", "copy", "enter")

					// then
					Expect(session.view()).To(ContainSubstring("imported copy (1 skill)"))
					Expect(saved("copy").Skills).To(Equal(saved("web-ui").Skills))
				})
			})
		})

		Context("with a bundle repository", func() {
			var bundleDir string

			BeforeEach(func() {
				bundleDir = filepath.Join(filepath.Dir(origin), "team-bundle")
				_, err := testutil.InitRepo(bundleDir, map[string]string{
					".bundle.json": `{"name": "team", "skills": [{"name": "ours", "path": "skills/ours"},
					{"name": "beta", "source": "` + filepath.ToSlash(origin) + `", "path": "skills/beta"}]}`,
					"skills/ours/SKILL.md": testutil.SkillMD("ours", "Our skill", "1.0.0"),
				})
				Expect(err).NotTo(HaveOccurred())
				session.keys("down", "down")
				openBundles()
			})

			It("rejects a source that is neither a file nor a bundle repository", func() {
				// when
				session.keys("i", "not a source", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("neither a file nor a bundle repository"))
			})

			It("links a bundle repository", func() {
				// given
				session.keys("i", "not a source", "enter")
				session.model.top().(*bundleFileScreen).form.inputs[0].SetValue(bundleDir)

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("imported team from team-bundle (2 skills)"))
				Expect(saved("team")).To(Equal(config.Bundle{Name: "team", Source: bundleDir}))
				Expect(session.view()).To(ContainSubstring("from team-bundle"))
			})

			Context("linked", func() {
				BeforeEach(func() {
					linkSource(bundleDir)
					session.keys("enter")
				})

				It("lists the skills of a linked bundle", func() {
					// when
					session.keys("enter")

					// then
					view := session.view()
					Expect(view).To(ContainSubstring("2 skills from team-bundle"))
					Expect(view).To(ContainSubstring("team-bundle • skills/ours"))
				})

				It("keeps the skills of a linked bundle in its repository", func() {
					// given
					session.keys("enter")

					// when
					session.keys("d")

					// then
					Expect(session.view()).To(ContainSubstring("linked bundle team comes from team-bundle"))
				})

				It("asks where to install a linked bundle", func() {
					// given
					session.keys("enter", "d")

					// when
					session.keys("enter")

					// then
					Expect(session.view()).To(ContainSubstring("Where should skills be installed?"))
				})

				It("installs the skills of a linked bundle", func() {
					// given
					session.keys("enter", "d", "enter")

					// when
					session.keys("enter", "enter", "enter") // Project, prefilled directory, agents

					// then
					Expect(session.view()).To(ContainSubstring("Installing bundle team (2 skills)"))
				})

				It("installs the skills of a linked bundle from its repository", func() {
					// given
					session.keys("enter", "d", "enter", "enter", "enter", "enter")

					// when
					session.keys("enter", "enter") // tracking, install

					// then
					Expect(session.view()).To(ContainSubstring("✓ ours"))
					entry, ok := projectLock().Get("ours")
					Expect(ok).To(BeTrue())
					Expect(entry.Source).To(Equal(bundleDir))
					Expect(entry.Bundles).To(Equal([]string{"team"}))
				})

				It("does not offer linked bundles to add skills to", func() {
					// given
					Expect(application.Config.CreateBundle(config.Bundle{Name: "go"})).To(Succeed())
					picker := newBundlePicker(session.model.env, []config.BundleSkill{alpha}, func(string) {})

					// when
					view := picker.View()

					// then
					Expect(view).To(ContainSubstring("go"))
					Expect(view).NotTo(ContainSubstring("team"))
				})
			})
		})

		Context("with a repository that defines several bundles", func() {
			var bundleDir string

			BeforeEach(func() {
				bundleDir = filepath.Join(filepath.Dir(origin), "bundles")
				_, err := testutil.InitRepo(bundleDir, map[string]string{
					".bundle.yaml": "bundles:\n" +
						"  - {name: go, skills: [{name: ours, path: skills/ours}]}\n" +
						"  - {name: web, skills: [{name: ours, path: skills/ours}]}\n" +
						"  - {name: docs, skills: []}\n",
					"skills/ours/SKILL.md": testutil.SkillMD("ours", "Our skill", "1.0.0"),
				})
				Expect(err).NotTo(HaveOccurred())
				Expect(application.Config.CreateBundle(config.Bundle{Name: "docs"})).To(Succeed())
				Expect(application.Config.Save()).To(Succeed())
				session.keys("down", "down")
				openBundles()
			})

			It("links the bundle named in the source", func() {
				// given
				linkSource(bundleDir + "#web")

				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("imported web from bundles#web (1 skill)"))
				Expect(saved("web")).To(Equal(config.Bundle{Name: "web", Source: bundleDir, RepoBundle: "web"}))
			})

			Context("with web linked", func() {
				BeforeEach(func() {
					linkSource(bundleDir + "#web")
					session.keys("enter")
				})

				It("asks which bundles to link", func() {
					// given
					linkSource(bundleDir)

					// when
					session.keys("enter")

					// then
					view := session.view()
					Expect(view).To(ContainSubstring("bundles defines 3 bundles. Which should be linked?"))
					Expect(view).To(MatchRegexp(`docs.*name taken`))
				})

				It("rejects picking a bundle that exists", func() {
					// given
					linkSource(bundleDir)
					session.keys("enter")

					// when
					session.keys("space", "down", "space", "enter") // go and web

					// then
					Expect(session.view()).To(ContainSubstring("bundle already exists: web"))
				})

				It("links the bundles picked", func() {
					// given
					linkSource(bundleDir)
					session.keys("enter", "space", "down", "space", "enter")

					// when
					session.keys("space", "enter") // go only

					// then
					Expect(session.view()).To(ContainSubstring("imported go from bundles#go (1 skill)"))
					Expect(saved("go").RepoBundle).To(Equal("go"))
				})

				It("opens a bundle of the repository", func() {
					// given
					linkSource(bundleDir)
					session.keys("enter", "space", "down", "space", "enter", "space", "enter")

					// when
					session.keys("/", "go", "enter", "enter")

					// then
					Expect(session.view()).To(ContainSubstring("1 skill from bundles#go"))
				})
			})
		})

		Context("with installed skills", func() {
			BeforeEach(func() {
				addRepo()
				session.keys("a", "enter", "enter", "enter", "enter", "enter", "enter", "enter") // install alpha and beta
				copyHandmade("")
				session.keys("esc", "esc", "down", "enter") // Installed skills
				Expect(session.view()).To(ContainSubstring("handmade"))
			})

			It("saves the installed skills with a source as a bundle", func() {
				// when
				session.keys("B", "mine", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("added 2 skills to mine"))
				Expect(saved("mine").Skills).To(HaveLen(2))
			})

			It("adds only installed skills with a source to a bundle", func() {
				// given
				session.keys("B", "mine", "enter")

				// when
				session.keys("down", "down", "b") // handmade

				// then
				Expect(session.view()).To(ContainSubstring("manage the skill with a source to add it to a bundle"))
			})

			It("adds single installed skills to a bundle", func() {
				// given
				session.keys("B", "mine", "enter", "down", "down", "b")

				// when
				session.keys("up", "up", "b", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("alpha is already in mine"))
			})
		})

		It("adds search results to a bundle", func() {
			// given
			seedIndex(fixtureRepo())
			session.keys("down", "enter", "alpha") // Search skills
			session.send(tea.KeyMsg{Type: tea.KeyCtrlB})

			// when
			session.keys("go", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("added alpha to go"))
			Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}))
		})

		It("adds favourites to a bundle", func() {
			// given
			Expect(application.Config.AddFavourite(config.Favourite{Name: "alpha", URL: origin, Path: "skills/alpha"})).To(BeTrue())
			Expect(application.Config.Save()).To(Succeed())
			session.keys("down", "down", "down", "down", "down", "enter", "b") // Favourite skills

			// when
			session.keys("go", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("added alpha to go"))
			Expect(saved("go").Skills).To(Equal([]config.BundleSkill{alpha}))
		})
	})

	Describe("settings", func() {
		saved := func() *config.Config {
			GinkgoHelper()
			loaded, err := config.Load()
			Expect(err).NotTo(HaveOccurred())
			return loaded
		}

		BeforeEach(func() {
			session.keys("G", "up", "enter") // Settings
			Expect(session.view()).To(ContainSubstring("detect agents in the target"))
		})

		It("sets the default agents", func() {
			// when
			session.keys("enter", "down", "space", "enter") // Default agents: Universal (.agents)

			// then
			Expect(saved().DefaultAgentList()).To(Equal([]string{"agents"}))
			Expect(application.DefaultAgents(install.Target{Scope: agent.ScopeProject, ProjectRoot: project})).To(Equal([]string{"agents"}))
			Expect(session.view()).To(ContainSubstring("Preselected when installing: agents"))
		})

		It("clears the default agents", func() {
			// given
			session.keys("enter", "down", "space", "enter")

			// when
			session.keys("enter", "c", "enter")

			// then
			Expect(saved().DefaultAgentList()).To(BeEmpty())
		})

		It("overrides builtin agents", func() {
			// given
			session.keys("down", "enter") // Agents

			// when
			session.keys("enter", "tab", ".claude/custom", "enter") // Claude Code: project dir

			// then
			Expect(saved().AgentOverrides()).To(HaveKeyWithValue("claude-code", config.AgentOverride{ProjectDir: ".claude/custom"}))
			claude, _ := application.Agents.Get("claude-code")
			Expect(claude.ProjectDir).To(Equal(".claude/custom"))
			Expect(session.view()).To(ContainSubstring("override"))
		})

		It("resets overridden builtin agents", func() {
			// given
			session.keys("down", "enter", "enter", "tab", ".claude/custom", "enter")

			// when
			session.keys("d")

			// then
			Expect(saved().AgentOverrides()).To(BeEmpty())
			claude, _ := application.Agents.Get("claude-code")
			Expect(claude.ProjectDir).To(Equal(".claude/skills"))
		})

		Context("adding a custom agent", func() {
			BeforeEach(func() { session.keys("down", "enter", "n") }) // Agents → new

			It("requires an id", func() {
				// when
				session.keys("enter")

				// then
				Expect(session.view()).To(ContainSubstring("the id is required"))
			})

			It("rejects the id of an agent that exists", func() {
				// given
				session.keys("enter")

				// when
				session.keys("claude-code", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("already exists"))
			})

			It("requires a project or global directory", func() {
				// given
				session.keys("enter", "claude-code", "enter")
				session.send(tea.KeyMsg{Type: tea.KeyCtrlU})

				// when
				session.keys("mine", "enter")

				// then
				Expect(session.view()).To(ContainSubstring("set a project or global directory"))
			})

			Context("with the agent mine", func() {
				BeforeEach(func() {
					session.keys("enter", "claude-code", "enter")
					session.send(tea.KeyMsg{Type: tea.KeyCtrlU})
					session.keys("mine", "enter")
				})

				It("adds custom agents", func() {
					// when
					session.keys("tab", "Mine", "tab", ".mine/skills", "enter")

					// then
					mine, ok := application.Agents.Get("mine")
					Expect(ok).To(BeTrue())
					Expect(mine.Name).To(Equal("Mine"))
					Expect(session.view()).To(ContainSubstring("custom"))
				})

				It("makes custom agents default agents", func() {
					// given
					session.keys("tab", "Mine", "tab", ".mine/skills", "enter")

					// when
					session.keys("esc", "up", "enter", "/", "Mine", "enter", "space", "enter") // Default agents: mine

					// then
					Expect(saved().DefaultAgentList()).To(Equal([]string{"mine"}))
				})

				It("deletes custom agents and drops them from the default agents", func() {
					// given
					session.keys("tab", "Mine", "tab", ".mine/skills", "enter")
					session.keys("esc", "up", "enter", "/", "Mine", "enter", "space", "enter")

					// when
					session.keys("down", "enter", "/", "Mine", "enter", "d")

					// then
					Expect(session.view()).To(ContainSubstring("deleted mine"))
					_, ok := application.Agents.Get("mine")
					Expect(ok).To(BeFalse())
					Expect(saved().AgentOverrides()).To(BeEmpty())
					Expect(saved().DefaultAgentList()).To(BeEmpty())
				})
			})
		})

		It("derives the name of an edited repository from its new source", func() {
			// given
			session.keys("down", "down", "enter", "n", "acme/one", "enter") // Repositories
			session.keys("enter")
			session.send(tea.KeyMsg{Type: tea.KeyCtrlU})

			// when
			session.keys("acme/two", "enter")

			// then
			Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "acme/two", URL: "https://github.com/acme/two"}}))
		})

		It("reports a repository removed while it is edited", func() {
			// given
			session.keys("down", "down", "enter", "n", "acme/one", "enter", "enter")
			outside := saved() // removed outside the TUI
			outside.RemoveRepo("https://github.com/acme/one")
			Expect(outside.Save()).To(Succeed())

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("no longer configured"))
		})

		Context("when the configuration cannot be saved", func() {
			BeforeEach(func() {
				blocker := filepath.Join(GinkgoT().TempDir(), "file")
				Expect(os.WriteFile(blocker, nil, 0o644)).To(Succeed())
				GinkgoT().Setenv(config.EnvConfigDir, filepath.Join(blocker, "config"))
			})

			It("keeps the default agents unchanged", func() {
				// when
				session.keys("enter", "space", "enter") // Default agents: Claude Code

				// then
				Expect(session.view()).To(ContainSubstring("Agents preselected when installing"), "stays on the screen")
				Expect(application.Config.DefaultAgentList()).To(BeEmpty())
			})

			It("keeps the agents unchanged", func() {
				// given
				session.keys("enter", "space", "enter")

				// when
				session.keys("esc", "down", "enter", "enter", "tab", ".x", "enter") // Agents: Claude Code

				// then
				Expect(application.Config.AgentOverrides()).To(BeEmpty())
				claude, _ := application.Agents.Get("claude-code")
				Expect(claude.ProjectDir).To(Equal(".claude/skills"))
			})
		})

		It("marks default agents that are not known", func() {
			// given
			application.Config.SetDefaultAgents([]string{"ghost", "claude-code"})

			// when
			session.keys("enter")

			// then
			Expect(session.view()).To(ContainSubstring("not a known agent"))
		})

		It("drops default agents that are not known unless they are checked", func() {
			// given
			application.Config.SetDefaultAgents([]string{"ghost", "claude-code"})
			session.keys("enter")

			// when
			session.keys("enter")

			// then
			Expect(saved().DefaultAgentList()).To(Equal([]string{"claude-code"}))
		})

		It("keeps default agents that are not known when they are checked", func() {
			// given
			application.Config.SetDefaultAgents([]string{"ghost", "claude-code"})
			session.keys("enter", "enter")
			application.Config.SetDefaultAgents([]string{"ghost"})

			// when
			session.keys("enter", "G", "space", "enter")

			// then
			Expect(saved().DefaultAgentList()).To(Equal([]string{"ghost"}))
		})

		It("clears only the agents the filter shows", func() {
			// when
			session.keys("enter", "a", "/", "cursor", "enter", "c", "enter")

			// then
			ids := saved().DefaultAgentList()
			Expect(ids).To(ContainElement("claude-code"))
			Expect(ids).NotTo(ContainElement("cursor"))
		})

		It("keeps changes made to the file outside the TUI", func() {
			// given
			outside := saved()
			outside.AddRepo(config.Repo{Name: "outside", URL: "https://github.com/acme/outside"})
			Expect(outside.Save()).To(Succeed())

			// when
			session.keys("enter", "space", "enter") // Default agents: Claude Code

			// then
			Expect(saved().RepoList()).To(HaveLen(1))
			Expect(saved().DefaultAgentList()).To(Equal([]string{"claude-code"}))
			Expect(application.Config.RepoList()).To(HaveLen(1), "the running app sees it too")
		})

		DescribeTable("rejects agent directories",
			func(projectDir, globalDir, errText string) {
				// when
				session.keys("down", "enter", "n", "mine", "tab", "tab", projectDir, "tab", globalDir, "enter")

				// then
				Expect(session.view()).To(ContainSubstring(errText))
				Expect(saved().AgentOverrides()).To(BeEmpty())
			},
			Entry("outside the project", "../x", "", "must be a path inside the project"),
			Entry("absolute project dir", absoluteDir, "", "must be a path inside the project"),
			Entry("home shorthand in project", "~/x", "", "must be a path inside the project"),
			Entry("outside home", "", "../x", "relative to your home directory"),
		)

		DescribeTable("accepts agent directories",
			func(projectDir, globalDir string) {
				// when
				session.keys("down", "enter", "n", "mine", "tab", "tab", projectDir, "tab", globalDir, "enter")

				// then
				Expect(saved().AgentOverrides()).To(HaveKey("mine"))
			},
			Entry("absolute global dir", "", absoluteDir),
			Entry("relative dirs", ".mine/skills", ".mine/skills"),
		)

		It("drops a leading ~/ from global directories", func() {
			// when
			session.keys("down", "enter", "n", "mine", "tab", "tab", "tab", "~/.mine/skills", "enter")

			// then
			Expect(saved().AgentOverrides()).To(HaveKeyWithValue("mine", config.AgentOverride{GlobalDir: ".mine/skills"}))
		})

		It("rejects agent IDs that cannot be used in agent lists", func() {
			// when
			session.keys("down", "enter", "n", "my,agent", "enter")

			// then
			Expect(session.view()).To(ContainSubstring("may only contain"))
		})

		Context("with skills installed for an agent", func() {
			BeforeEach(func() {
				lockfile := projectLock()
				lockfile.Upsert(lock.Entry{Name: "alpha", Source: origin, Path: "skills/alpha", Agents: []string{"claude-code", "mine"}, Tracking: lock.TrackNone})
				Expect(lockfile.Save()).To(Succeed())
				session.keys("down", "enter") // Agents
			})

			It("warns before changing an agent that has installed skills", func() {
				// when
				session.keys("enter") // Claude Code

				// then
				Expect(session.view()).To(ContainSubstring("Skills installed for claude-code (alpha)"))
			})

			It("asks to press d again before resetting it", func() {
				// given
				session.keys("enter", "tab", ".claude/custom", "enter")

				// when
				session.keys("d")

				// then
				Expect(session.view()).To(ContainSubstring("Press d again"))
				Expect(saved().AgentOverrides()).To(HaveKey("claude-code"))
			})

			It("resets it when d is pressed again", func() {
				// given
				session.keys("enter", "tab", ".claude/custom", "enter", "d")

				// when
				session.keys("d")

				// then
				Expect(saved().AgentOverrides()).To(BeEmpty())
			})

			It("warns before deleting an agent that has installed skills", func() {
				// given
				session.keys("enter", "tab", ".claude/custom", "enter", "d", "d")
				session.keys("n", "mine", "tab", "tab", ".mine", "enter", "/", "mine", "enter")

				// when
				session.keys("d")

				// then
				Expect(session.view()).To(ContainSubstring("can no longer be updated"))
			})

			It("cancels deleting it when the cursor moves", func() {
				// given
				session.keys("enter", "tab", ".claude/custom", "enter", "d", "d")
				session.keys("n", "mine", "tab", "tab", ".mine", "enter", "/", "mine", "enter", "d")

				// when
				session.keys("down", "d") // moving on cancels

				// then
				Expect(saved().AgentOverrides()).To(HaveKey("mine"))
			})

			It("deletes it when d is pressed twice", func() {
				// given
				session.keys("enter", "tab", ".claude/custom", "enter", "d", "d")
				session.keys("n", "mine", "tab", "tab", ".mine", "enter", "/", "mine", "enter", "d", "down", "d")

				// when
				session.keys("d", "d")

				// then
				Expect(saved().AgentOverrides()).To(BeEmpty())
			})
		})

		Context("on the repositories screen", func() {
			BeforeEach(func() { session.keys("down", "down", "enter") }) // Repositories

			It("shows that there are no repositories yet", func() {
				// when
				view := session.view()

				// then
				Expect(view).To(ContainSubstring("no repositories yet"))
			})

			It("adds repositories", func() {
				// when
				session.keys("n", origin, "tab", "dev", "enter")

				// then
				Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "origin", URL: origin, Ref: "dev"}}))
				Expect(session.view()).To(ContainSubstring(origin + " @ dev"))
			})

			It("edits repositories", func() {
				// given
				session.keys("n", origin, "tab", "dev", "enter")

				// when
				session.keys("enter", "tab", "tab", "Mine", "enter")

				// then
				Expect(saved().RepoList()).To(Equal([]config.Repo{{Name: "Mine", URL: origin, Ref: "dev"}}))
			})

			It("rejects a repository that is configured already", func() {
				// given
				session.keys("n", origin, "tab", "dev", "enter", "enter", "tab", "tab", "Mine", "enter")

				// when
				session.keys("n", origin, "enter")

				// then
				Expect(session.view()).To(ContainSubstring("already configured"))
			})

			It("removes repositories", func() {
				// given
				session.keys("n", origin, "tab", "dev", "enter", "enter", "tab", "tab", "Mine", "enter", "n", origin, "enter")

				// when
				session.keys("esc", "d")

				// then
				Expect(saved().RepoList()).To(BeEmpty())
				Expect(application.Config.RepoList()).To(BeEmpty())
			})
		})
	})

	DescribeTable("fills the whole terminal",
		func(width, height int, footer string, keys ...string) {
			// given
			session.send(tea.WindowSizeMsg{Width: width, Height: height})
			session.keys(keys...)

			// when
			lines := strings.Split(session.view(), "\n")

			// then
			Expect(lines).To(HaveLen(height))
			for _, line := range lines {
				Expect(lipgloss.Width(line)).To(BeNumerically("<=", width), line)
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

	const screenHelp = "a one • b two • c three"

	DescribeTable("keeps the global keys in the help bar while there is room",
		func(width int, want string) {
			// when
			fitted := fitHelp(screenHelp, "esc back", width)

			// then
			Expect(fitted).To(Equal(want))
		},
		Entry("with room for all keys", 80, screenHelp+" • esc back"),
		Entry("with room for some keys", 32, "a one • b two • … • esc back"),
		Entry("too narrow: clipped as a whole", 20, screenHelp+" • esc back"),
	)

	It("quits from the menu", func() {
		// when
		session.keys("q")

		// then
		Expect(session.quit).To(BeTrue())
	})
})
