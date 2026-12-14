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
	preview app.Preview
	warn    string
	err     error
}

// loadedPreview is a preview and a warning about it, if any.
type loadedPreview struct {
	preview app.Preview
	warn    string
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
	load    func() (loadedPreview, error)
	install func(app.Preview) *wizardScreen // nil: the preview cannot install
	loading bool
	spin    spinner.Model
	preview app.Preview
	warn    string
	files   *pickList
	view    viewport.Model
	reading bool // the text pane has the focus
	shown   string
	width   int // width the shown text was wrapped for
	texts   map[string]fileText
	err     error
}

func newPreviewScreen(screenEnv *env, name string, load func() (loadedPreview, error), install func(app.Preview) *wizardScreen) *previewScreen {
	files := newPickList(nil, false)
	files.emptyMsg = "no files"
	return &previewScreen{env: screenEnv, name: name, load: load, install: install, spin: newSpinner(), files: files, view: viewport.New(0, 0), texts: map[string]fileText{}}
}

// noWarn adapts loaders of previews that come without a warning.
func noWarn(load func() (app.Preview, error)) func() (loadedPreview, error) {
	return func() (loadedPreview, error) {
		preview, err := load()
		return loadedPreview{preview: preview}, err
	}
}

// installLatest installs the previewed skill like the skills screen does:
// from the checkout the preview was asked for, not a pinned commit it shows,
// so that the wizard decides about the pin for the target finally chosen.
func installLatest(screenEnv *env) func(app.Preview) *wizardScreen {
	return func(preview app.Preview) *wizardScreen {
		return newWizard(screenEnv, preview.Source, []skill.Skill{preview.SourceSkill})
	}
}

// previewOfSkill previews a skill of checkout as installing it with
// selector into the current target gives it, e.g. at a version it is pinned at.
func previewOfSkill(screenEnv *env, checkout *source.Checkout, found skill.Skill, selector app.Selector, install func(app.Preview) *wizardScreen) *previewScreen {
	return newPreviewScreen(screenEnv, found.Name, func() (loadedPreview, error) {
		installer, warn := targetInstaller(screenEnv)
		preview, err := screenEnv.app.PreviewInstall(screenEnv.ctx, installer, checkout, found, selector, false)
		return loadedPreview{preview: preview, warn: warn}, err
	}, install)
}

// targetInstaller is the installer of the current target. When its lockfile
// cannot be read it returns nil, so that pins are not taken into account, and
// a warning saying so.
func targetInstaller(screenEnv *env) (*install.Installer, string) {
	installer, err := screenEnv.app.Installer(screenEnv.target)
	if err != nil {
		return nil, "the lockfile of this target could not be read, so a pin it may hold is not taken into account: " + skill.Clean(err.Error())
	}
	return installer, ""
}

// previewOfInstalled previews a lockfile entry or unmanaged skill.
func previewOfInstalled(screenEnv *env, installer *install.Installer, installed any) *previewScreen {
	var name string
	switch installed := installed.(type) {
	case lock.Entry:
		name = installed.Name
	case install.Found:
		name = installed.Name
	default:
		return nil
	}
	return newPreviewScreen(screenEnv, name, noWarn(func() (app.Preview, error) { return app.PreviewInstalled(installer, installed) }), nil)
}

// previewOfHit previews a search result, fetching its repository.
func previewOfHit(screenEnv *env, hit any) *previewScreen {
	var sourceURL, ref, selector, name string
	switch hit := hit.(type) {
	case registry.Entry:
		sourceURL, ref, selector, name = hit.Repo.URL, hit.Repo.Ref, hit.Path, hit.Name
	case registry.RemoteSkill:
		sourceURL, selector, name = "https://github.com/"+hit.Source, hit.Name, hit.Name
	default:
		return nil
	}
	return newPreviewScreen(screenEnv, name, func() (loadedPreview, error) {
		installer, warn := targetInstaller(screenEnv)
		preview, err := screenEnv.app.PreviewSkill(screenEnv.ctx, installer, sourceURL, ref, selector, app.Selector{}, false)
		return loadedPreview{preview: preview, warn: warn}, err
	}, installLatest(screenEnv))
}

func (s *previewScreen) Title() string { return s.name + " preview" }

func (s *previewScreen) Help() string {
	if s.loading || s.err != nil {
		return ""
	}
	installHint := ""
	if s.install != nil {
		installHint = " • i install"
	}
	if s.reading {
		return "↑/↓ scroll • pgup/pgdown page • [/] previous/next file • tab files" + installHint
	}
	return "↑/↓ choose file • enter/tab read" + installHint + " • / filter"
}

func (s *previewScreen) Init() tea.Cmd {
	s.loading = true
	load := s.load
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		loaded, err := load()
		return previewLoadedMsg{loaded.preview, loaded.warn, err}
	}))
}

func (s *previewScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case previewLoadedMsg:
		s.loaded(msg)
		return nil
	case tea.KeyMsg:
		return s.handleKey(msg)
	}
	return nil
}

// loaded shows the loaded preview and lists its files.
func (s *previewScreen) loaded(msg previewLoadedMsg) {
	s.loading, s.preview, s.warn, s.err = false, msg.preview, msg.warn, msg.err
	items := make([]pickItem, 0, len(msg.preview.Files))
	for _, file := range msg.preview.Files {
		item := pickItem{Title: file.Display(), Desc: app.FormatSize(file.Size), Value: file}
		if file.Unprintable() {
			item.Badge = "unprintable name"
		}
		items = append(items, item)
	}
	s.files.SetItems(items)
	s.sync()
}

// handleKey handles a key while the preview is loading, failed or shows the
// file list; readingKey handles it while the text pane has the focus.
func (s *previewScreen) handleKey(key tea.KeyMsg) tea.Cmd {
	if s.loading || s.err != nil {
		if key.String() == "esc" || key.String() == "q" {
			return pop
		}
		return nil
	}
	if s.reading {
		return s.readingKey(key)
	}
	if handled, cmd := s.files.Update(key); handled {
		s.sync()
		return cmd
	}
	switch key.String() {
	case "esc", "q":
		return pop
	case "enter", "tab", "right", "l":
		if _, ok := s.files.Current(); ok {
			s.reading = true
		}
	case "i":
		return s.installCmd()
	}
	return nil
}

func (s *previewScreen) readingKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc", "tab", "left", "h":
		s.reading = false
		return nil
	case "q":
		return pop
	case "[", "]":
		move := tea.KeyMsg{Type: tea.KeyUp}
		if key.String() == "]" {
			move.Type = tea.KeyDown
		}
		s.files.Update(move)
		s.sync()
		return nil
	case "i":
		return s.installCmd()
	}
	var cmd tea.Cmd
	s.view, cmd = s.view.Update(key)
	return cmd
}

func (s *previewScreen) installCmd() tea.Cmd {
	if s.install == nil || s.preview.Source == nil {
		return nil
	}
	return replace(s.install(s.preview))
}

// sync shows the file under the cursor in the text pane.
func (s *previewScreen) sync() {
	item, ok := s.files.Current()
	if !ok {
		s.shown = ""
		return
	}
	file := item.Value.(skill.File)
	if file.Path == s.shown {
		return
	}
	s.shown, s.width = file.Path, 0
	if _, ok := s.texts[file.Path]; !ok {
		text, err := s.preview.Read(file.Path)
		s.texts[file.Path] = fileText{text, err}
	}
	s.view.GotoTop()
}

// content is the text pane's content for the shown file, wrapped to width.
func (s *previewScreen) content(width int) string {
	fileText := s.texts[s.shown]
	switch {
	case fileText.err != nil:
		return errStyle.Width(width).Render("Could not read " + skill.File{Path: s.shown}.Display() + ": " + skill.Clean(fileText.err.Error()))
	case fileText.text.Binary:
		return subtleStyle.Width(width).Render(fmt.Sprintf("Binary file, %s – not shown.", app.FormatSize(fileText.text.Size)))
	}
	text := lipgloss.NewStyle().Width(width).Render(strings.TrimRight(fileText.text.Text, "\n"))
	if fileText.text.Truncated {
		text = warnStyle.Width(width).Render(fmt.Sprintf("Only the first %s of %s are shown.",
			app.FormatSize(skill.MaxPreviewSize), app.FormatSize(fileText.text.Size))) + "\n\n" + text
	}
	return text
}

func (s *previewScreen) header() string {
	previewed := s.preview.Skill
	title := accentStyle.Render(previewed.Name) + " " + badgeStyle.Render(versionBadge(previewed.Version))
	if license := previewed.License.Label(); license != "" {
		title += subtleStyle.Render(" • " + license)
	}
	width := s.env.bodyWidth()
	lines := []string{title}
	if previewed.Description != "" {
		lines = append(lines, lipgloss.NewStyle().MaxWidth(width).Render(previewed.Description))
	}
	lines = append(lines, subtleStyle.MaxWidth(width).Render(s.preview.Summary()+" • "+s.preview.Origin))
	if note := s.preview.Note(); note != "" {
		lines = append(lines, warnStyle.Width(width).Render("Note: "+note))
	}
	if s.warn != "" {
		lines = append(lines, warnStyle.Width(width).Render("Warning: "+s.warn))
	}
	if count := unprintable(s.preview.Files); count > 0 {
		lines = append(lines, warnStyle.Width(width).Render(fmt.Sprintf(
			"Warning: %s with control characters in the name, shown quoted; they are installed too.", plural(count, "file", "files"))))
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
	width, height := s.env.bodyWidth(), max(3, s.env.bodyHeight()-lipgloss.Height(head)+1)
	split := width >= splitWidth
	listWidth, textWidth := width, width
	if split {
		listWidth = min(40, max(24, width/3))
		textWidth = width - listWidth - 3
	}
	// Clip long paths instead of wrapping them, then pad to the pane.
	list := lipgloss.NewStyle().MaxWidth(listWidth).MaxHeight(height).Render(s.files.View(listWidth, height))
	list = lipgloss.NewStyle().Width(listWidth).Height(height).Render(list)
	text := s.textPane(textWidth, height)
	switch {
	case split:
		separator := subtleStyle.Render(strings.TrimRight(strings.Repeat(" │ \n", height), "\n"))
		return head + lipgloss.JoinHorizontal(lipgloss.Top, list, separator, text)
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
	count := 0
	for _, file := range files {
		if file.Unprintable() {
			count++
		}
	}
	return count
}
