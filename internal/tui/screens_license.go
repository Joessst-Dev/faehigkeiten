package tui

import (
	"errors"
	"fmt"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ---- license text of a skill ----

// licenseText is the text a license screen shows and, when the text is not
// of the shown version, a note saying where it comes from.
type licenseText struct {
	text string
	note string
}

type licenseLoadedMsg struct {
	license licenseText
	err     error
}

type licenseScreen struct {
	env     *env
	name    string
	load    func() (licenseText, error)
	loading bool
	spin    spinner.Model
	view    viewport.Model
	text    string
	note    string // where the text comes from, when not the installed version
	width   int    // width text was wrapped for
	err     error
}

func newLicenseScreen(screenEnv *env, name string, load func() (licenseText, error)) *licenseScreen {
	return &licenseScreen{env: screenEnv, name: name, load: load, spin: newSpinner(), view: viewport.New(0, 0)}
}

// licenseOfSkill shows the license of a skill in a checkout.
func licenseOfSkill(screenEnv *env, checkout *source.Checkout, found skill.Skill) *licenseScreen {
	return newLicenseScreen(screenEnv, found.Name, noNote(func() (string, error) { return app.LicenseText(checkout.Dir, found.License) }))
}

// licenseOfInstalled shows the license of a lockfile entry or unmanaged skill.
func licenseOfInstalled(screenEnv *env, installer *install.Installer, installed any) *licenseScreen {
	switch installed := installed.(type) {
	case lock.Entry:
		return newLicenseScreen(screenEnv, installed.Name, func() (licenseText, error) {
			license, err := screenEnv.app.EntryLicenseText(screenEnv.ctx, installer, installed)
			return licenseText{text: license.Text, note: license.Note}, err
		})
	case install.Found:
		return newLicenseScreen(screenEnv, installed.Name, noNote(func() (string, error) { return app.FoundLicenseText(installed) }))
	}
	return nil
}

// licenseOfHit shows the license of a search result, fetching its repository.
func licenseOfHit(screenEnv *env, hit any) *licenseScreen {
	var sourceURL, ref, selector, name string
	switch hit := hit.(type) {
	case registry.Entry:
		sourceURL, ref, selector, name = hit.Repo.URL, hit.Repo.Ref, hit.Path, hit.Name
	case registry.RemoteSkill:
		sourceURL, selector, name = "https://github.com/"+hit.Source, hit.Name, hit.Name
	default:
		return nil
	}
	return newLicenseScreen(screenEnv, name, noNote(func() (string, error) {
		return screenEnv.app.SkillLicenseText(screenEnv.ctx, sourceURL, ref, selector)
	}))
}

// noNote adapts loaders of texts that always describe the shown version.
func noNote(load func() (string, error)) func() (licenseText, error) {
	return func() (licenseText, error) {
		text, err := load()
		return licenseText{text: text}, err
	}
}

func (s *licenseScreen) Title() string { return s.name + " license" }
func (s *licenseScreen) Help() string {
	if s.loading || s.err != nil {
		return ""
	}
	return "↑/↓ scroll • pgup/pgdown page"
}

func (s *licenseScreen) Init() tea.Cmd {
	s.loading = true
	load := s.load
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		license, err := load()
		return licenseLoadedMsg{license, err}
	}))
}

func (s *licenseScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case licenseLoadedMsg:
		s.loading, s.text, s.note, s.err = false, msg.license.text, msg.license.note, msg.err
		s.width = 0
		return nil
	case tea.KeyMsg:
		switch msg.String() {
		case "esc", "q":
			return pop
		}
		var cmd tea.Cmd
		s.view, cmd = s.view.Update(msg)
		return cmd
	}
	return nil
}

func (s *licenseScreen) View() string {
	if s.loading {
		return spinLine(s.spin, "loading license")
	}
	if errors.Is(s.err, app.ErrNoLicense) {
		return subtleStyle.Render(fmt.Sprintf("%s declares no license and has no license file.", s.name))
	}
	if s.err != nil {
		return errStyle.Render("Could not load the license: " + s.err.Error())
	}
	width := s.env.bodyWidth()
	head := ""
	if s.note != "" {
		head = warnStyle.Width(width).Render("Note: "+s.note) + "\n\n"
	}
	s.view.Width, s.view.Height = width, max(1, s.env.bodyHeight()-lipgloss.Height(head)+1)
	if s.width != width {
		s.width = width
		s.view.SetContent(lipgloss.NewStyle().Width(width).Render(s.text))
	}
	return head + s.view.View()
}
