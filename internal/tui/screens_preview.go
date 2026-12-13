package tui

import (
	"fmt"
	"strings"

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

// ---- preview of a skill and its files ----

type previewLoadedMsg struct {
	p    app.Preview
	warn string
	err  error
}

// fileText is a file read for the preview, or why it could not be read.
type fileText struct {
	text skill.Text
	err  error
}

// splitWidth is the narrowest body that shows the file list and the text side
// by side; narrower bodies show the focused pane only.
const splitWidth = 70

type previewScreen struct {
	env  *env
	name string
	// load returns the preview and a warning about it, if any.
	load    func() (app.Preview, string, error)
	install func(app.Preview) *wizardScreen // nil: the preview cannot install
	loading bool
	spin    spinner.Model
	p       app.Preview
	warn    string
	files   *pickList
	view    viewport.Model
	reading bool // the text pane has the focus
	shown   string
	width   int // width the shown text was wrapped for
	texts   map[string]fileText
	err     error
}

func newPreviewScreen(e *env, name string, load func() (app.Preview, string, error), install func(app.Preview) *wizardScreen) *previewScreen {
	l := newPickList(nil, false)
	l.emptyMsg = "no files"
	return &previewScreen{env: e, name: name, load: load, install: install, spin: newSpinner(), files: l, view: viewport.New(0, 0), texts: map[string]fileText{}}
}

// noWarn adapts loaders of previews that come without a warning.
func noWarn(load func() (app.Preview, error)) func() (app.Preview, string, error) {
	return func() (app.Preview, string, error) {
		p, err := load()
		return p, "", err
	}
}

// installLatest installs the previewed skill like the skills screen does:
// from the checkout the preview was asked for, not a pinned commit it shows,
// so that the wizard decides about the pin for the target finally chosen.
func installLatest(e *env) func(app.Preview) *wizardScreen {
	return func(p app.Preview) *wizardScreen { return newWizard(e, p.Source, []skill.Skill{p.SourceSkill}) }
}

// previewOfSkill previews a skill of the checkout co as installing it with
// sel into the current target gives it, e.g. at a version it is pinned at.
func previewOfSkill(e *env, co *source.Checkout, s skill.Skill, sel app.Selector, install func(app.Preview) *wizardScreen) *previewScreen {
	return newPreviewScreen(e, s.Name, func() (app.Preview, string, error) {
		in, warn := targetInstaller(e)
		p, err := e.app.PreviewInstall(e.ctx, in, co, s, sel, false)
		return p, warn, err
	}, install)
}

// targetInstaller is the installer of the current target. When its lockfile
// cannot be read it returns nil, so that pins are not taken into account, and
// a warning saying so.
func targetInstaller(e *env) (*install.Installer, string) {
	in, err := e.app.Installer(e.target)
	if err != nil {
		return nil, "the lockfile of this target could not be read, so a pin it may hold is not taken into account: " + skill.Clean(err.Error())
	}
	return in, ""
}

// previewOfInstalled previews a lockfile entry or unmanaged skill.
func previewOfInstalled(e *env, in *install.Installer, v any) *previewScreen {
	var name string
	switch v := v.(type) {
	case lock.Entry:
		name = v.Name
	case install.Found:
		name = v.Name
	default:
		return nil
	}
	return newPreviewScreen(e, name, noWarn(func() (app.Preview, error) { return app.PreviewInstalled(in, v) }), nil)
}

// previewOfHit previews a search result, fetching its repository.
func previewOfHit(e *env, v any) *previewScreen {
	var src, ref, sel, name string
	switch v := v.(type) {
	case registry.Entry:
		src, ref, sel, name = v.Repo.URL, v.Repo.Ref, v.Path, v.Name
	case registry.RemoteSkill:
		src, sel, name = "https://github.com/"+v.Source, v.Name, v.Name
	default:
		return nil
	}
	return newPreviewScreen(e, name, func() (app.Preview, string, error) {
		in, warn := targetInstaller(e)
		p, err := e.app.PreviewSkill(e.ctx, in, src, ref, sel, app.Selector{}, false)
		return p, warn, err
	}, installLatest(e))
}

func (s *previewScreen) Title() string { return s.name + " preview" }

func (s *previewScreen) Help() string {
	if s.loading || s.err != nil {
		return ""
	}
	inst := ""
	if s.install != nil {
		inst = " • i install"
	}
	if s.reading {
		return "↑/↓ scroll • pgup/pgdown page • [/] previous/next file • tab files" + inst
	}
	return "↑/↓ choose file • enter/tab read" + inst + " • / filter"
}

func (s *previewScreen) Init() tea.Cmd {
	s.loading = true
	load := s.load
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		p, warn, err := load()
		return previewLoadedMsg{p, warn, err}
	}))
}

func (s *previewScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case previewLoadedMsg:
		s.loading, s.p, s.warn, s.err = false, msg.p, msg.warn, msg.err
		items := make([]pickItem, 0, len(msg.p.Files))
		for _, f := range msg.p.Files {
			it := pickItem{Title: f.Display(), Desc: app.FormatSize(f.Size), Value: f}
			if f.Unprintable() {
				it.Badge = "unprintable name"
			}
			items = append(items, it)
		}
		s.files.SetItems(items)
		s.sync()
		return nil
	case tea.KeyMsg:
		if s.loading || s.err != nil {
			if msg.String() == "esc" || msg.String() == "q" {
				return pop
			}
			return nil
		}
		if s.reading {
			return s.readingKey(msg)
		}
		if handled, cmd := s.files.Update(msg); handled {
			s.sync()
			return cmd
		}
		switch msg.String() {
		case "esc", "q":
			return pop
		case "enter", "tab", "right", "l":
			if _, ok := s.files.Current(); ok {
				s.reading = true
			}
		case "i":
			return s.installCmd()
		}
	}
	return nil
}

func (s *previewScreen) readingKey(k tea.KeyMsg) tea.Cmd {
	switch k.String() {
	case "esc", "tab", "left", "h":
		s.reading = false
		return nil
	case "q":
		return pop
	case "[", "]":
		key := tea.KeyMsg{Type: tea.KeyUp}
		if k.String() == "]" {
			key.Type = tea.KeyDown
		}
		s.files.Update(key)
		s.sync()
		return nil
	case "i":
		return s.installCmd()
	}
	var cmd tea.Cmd
	s.view, cmd = s.view.Update(k)
	return cmd
}

func (s *previewScreen) installCmd() tea.Cmd {
	if s.install == nil || s.p.Source == nil {
		return nil
	}
	return replace(s.install(s.p))
}

// sync shows the file under the cursor in the text pane.
func (s *previewScreen) sync() {
	it, ok := s.files.Current()
	if !ok {
		s.shown = ""
		return
	}
	f := it.Value.(skill.File)
	if f.Path == s.shown {
		return
	}
	s.shown, s.width = f.Path, 0
	if _, ok := s.texts[f.Path]; !ok {
		t, err := s.p.Read(f.Path)
		s.texts[f.Path] = fileText{t, err}
	}
	s.view.GotoTop()
}

// content is the text pane's content for the shown file, wrapped to width.
func (s *previewScreen) content(width int) string {
	ft := s.texts[s.shown]
	switch {
	case ft.err != nil:
		return errStyle.Width(width).Render("Could not read " + skill.File{Path: s.shown}.Display() + ": " + skill.Clean(ft.err.Error()))
	case ft.text.Binary:
		return subtleStyle.Width(width).Render(fmt.Sprintf("Binary file, %s – not shown.", app.FormatSize(ft.text.Size)))
	}
	text := lipgloss.NewStyle().Width(width).Render(strings.TrimRight(ft.text.Text, "\n"))
	if ft.text.Truncated {
		text = warnStyle.Width(width).Render(fmt.Sprintf("Only the first %s of %s are shown.",
			app.FormatSize(skill.MaxPreviewSize), app.FormatSize(ft.text.Size))) + "\n\n" + text
	}
	return text
}

func (s *previewScreen) header() string {
	sk := s.p.Skill
	title := accentStyle.Render(sk.Name) + " " + badgeStyle.Render(versionBadge(sk.Version))
	if l := sk.License.Label(); l != "" {
		title += subtleStyle.Render(" • " + l)
	}
	w := s.env.bodyWidth()
	lines := []string{title}
	if sk.Description != "" {
		lines = append(lines, lipgloss.NewStyle().MaxWidth(w).Render(sk.Description))
	}
	lines = append(lines, subtleStyle.MaxWidth(w).Render(s.p.Summary()+" • "+s.p.Origin))
	if note := s.p.Note(); note != "" {
		lines = append(lines, warnStyle.Width(w).Render("Note: "+note))
	}
	if s.warn != "" {
		lines = append(lines, warnStyle.Width(w).Render("Warning: "+s.warn))
	}
	if n := unprintable(s.p.Files); n > 0 {
		lines = append(lines, warnStyle.Width(w).Render(fmt.Sprintf(
			"Warning: %s with control characters in the name, shown quoted; they are installed too.", plural(n, "file", "files"))))
	}
	return strings.Join(lines, "\n")
}

func (s *previewScreen) View() string {
	if s.loading {
		return spinLine(s.spin, "loading "+s.name)
	}
	if s.err != nil {
		return errStyle.Render("Could not load the skill: " + s.err.Error())
	}
	head := s.header() + "\n\n"
	w, h := s.env.bodyWidth(), max(3, s.env.bodyHeight()-lipgloss.Height(head)+1)
	split := w >= splitWidth
	listW, textW := w, w
	if split {
		listW = min(40, max(24, w/3))
		textW = w - listW - 3
	}
	// Clip long paths instead of wrapping them, then pad to the pane.
	list := lipgloss.NewStyle().MaxWidth(listW).MaxHeight(h).Render(s.files.View(listW, h))
	list = lipgloss.NewStyle().Width(listW).Height(h).Render(list)
	text := s.textPane(textW, h)
	switch {
	case split:
		sep := subtleStyle.Render(strings.TrimRight(strings.Repeat(" │ \n", h), "\n"))
		return head + lipgloss.JoinHorizontal(lipgloss.Top, list, sep, text)
	case s.reading:
		return head + text
	}
	return head + list
}

// textPane renders the shown file's path above its text, in width columns
// and height lines.
func (s *previewScreen) textPane(width, height int) string {
	if s.shown == "" {
		return subtleStyle.Render("no file selected")
	}
	pathStyle := subtleStyle
	if s.reading {
		pathStyle = accentStyle
	}
	top := pathStyle.MaxWidth(width).Render(skill.File{Path: s.shown}.Display())
	s.view.Width, s.view.Height = width, max(1, height-1)
	if s.width != width {
		s.width = width
		s.view.SetContent(s.content(width))
	}
	if !s.view.AtTop() || !s.view.AtBottom() {
		top += subtleStyle.Render(fmt.Sprintf(" %3.f%%", s.view.ScrollPercent()*100))
	}
	return lipgloss.NewStyle().Width(width).MaxWidth(width).Render(top + "\n" + s.view.View())
}

// unprintable counts the files whose names cannot be printed as they are.
func unprintable(files []skill.File) int {
	n := 0
	for _, f := range files {
		if f.Unprintable() {
			n++
		}
	}
	return n
}
