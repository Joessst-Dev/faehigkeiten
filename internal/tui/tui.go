// Package tui implements the interactive terminal UI.
package tui

import (
	"context"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
)

// screen is one view on the navigation stack. Screens are pointers and
// mutate themselves in Update.
type screen interface {
	Init() tea.Cmd
	Update(msg tea.Msg) tea.Cmd
	View() string
	Title() string
	Help() string
}

// resumer is implemented by screens that refresh when they become visible again.
type resumer interface {
	Resume() tea.Cmd
}

type (
	pushMsg    struct{ screen screen }
	popMsg     struct{}
	replaceMsg struct{ screen screen }
	// routed delivers an async result to the screen that started it.
	routed struct {
		to  screen
		msg tea.Msg
	}
)

// env is shared by all screens.
type env struct {
	app     *app.App
	ctx     context.Context
	target  install.Target
	width   int
	height  int
	version string
}

func push(next screen) tea.Cmd    { return func() tea.Msg { return pushMsg{next} } }
func replace(next screen) tea.Cmd { return func() tea.Msg { return replaceMsg{next} } }
func pop() tea.Msg                { return popMsg{} }

// async runs work in the background and routes its result to origin.
func async(origin screen, work func() tea.Msg) tea.Cmd {
	return func() tea.Msg { return routed{to: origin, msg: work()} }
}

// Model is the root bubbletea model.
type Model struct {
	env   *env
	stack []screen
}

// New creates the root model with the default target (project at the
// working directory's git root, or global if that fails).
func New(ctx context.Context, application *app.App, version string) *Model {
	target, err := application.Target(agent.ScopeProject, "")
	if err != nil {
		target, _ = application.Target(agent.ScopeGlobal, "")
	}
	return newModel(ctx, application, version, target)
}

func newModel(ctx context.Context, application *app.App, version string, target install.Target) *Model {
	screenEnv := &env{app: application, ctx: ctx, version: version, target: target, width: 100, height: 40}
	return &Model{env: screenEnv, stack: []screen{newMenu(screenEnv)}}
}

// Run starts the TUI.
func Run(ctx context.Context, application *app.App, version string) error {
	// Index in the background right away, so search is ready (or at least
	// partially populated) by the time it is opened.
	application.Indexer().Start(ctx, false, nil)
	program := tea.NewProgram(New(ctx, application, version), tea.WithAltScreen(), tea.WithContext(ctx))
	_, err := program.Run()
	return err
}

func (m *Model) top() screen { return m.stack[len(m.stack)-1] }

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd { return m.top().Init() }

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.env.width, m.env.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, tea.Quit
		}
	case pushMsg:
		m.stack = append(m.stack, msg.screen)
		return m, msg.screen.Init()
	case replaceMsg:
		m.stack[len(m.stack)-1] = msg.screen
		return m, msg.screen.Init()
	case popMsg:
		if len(m.stack) == 1 {
			return m, tea.Quit
		}
		m.stack = m.stack[:len(m.stack)-1]
		if resumable, ok := m.top().(resumer); ok {
			return m, resumable.Resume()
		}
		return m, nil
	case routed:
		return m, m.deliver(msg)
	}
	return m, m.top().Update(msg)
}

// deliver passes an async result to the screen that started it, unless that
// screen was closed meanwhile.
func (m *Model) deliver(msg routed) tea.Cmd {
	for _, stacked := range m.stack {
		if stacked == msg.to {
			return stacked.Update(msg.msg)
		}
	}
	return nil
}

var (
	accent    = lipgloss.AdaptiveColor{Light: "#5A3FC0", Dark: "#B39DFF"}
	subtle    = lipgloss.AdaptiveColor{Light: "#6B6B6B", Dark: "#8A8A8A"}
	okColor   = lipgloss.AdaptiveColor{Light: "#1E7D32", Dark: "#7CD992"}
	warnColor = lipgloss.AdaptiveColor{Light: "#B26A00", Dark: "#FFC66D"}
	errColor  = lipgloss.AdaptiveColor{Light: "#C62828", Dark: "#FF8A80"}

	barBackground = lipgloss.AdaptiveColor{Light: "#ECE8F8", Dark: "#2B2640"}
	barStyle      = lipgloss.NewStyle().Background(barBackground).Foreground(subtle)
	footerStyle   = lipgloss.NewStyle().Background(barBackground).Foreground(subtle).Padding(0, 1)
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#FFFFFF")).Background(accent).Padding(0, 1)
	crumbStyle    = lipgloss.NewStyle().Background(barBackground).Foreground(subtle)
	subtleStyle   = lipgloss.NewStyle().Foreground(subtle)
	accentStyle   = lipgloss.NewStyle().Foreground(accent).Bold(true)
	okStyle       = lipgloss.NewStyle().Foreground(okColor)
	warnStyle     = lipgloss.NewStyle().Foreground(warnColor)
	errStyle      = lipgloss.NewStyle().Foreground(errColor)
)

// Layout: title bar, target line, blank, body, blank, help bar.
const chromeLines = 5

// View implements tea.Model. It always fills the whole terminal: the body is
// padded or clipped to the space between the title bar and the help bar.
func (m *Model) View() string {
	width := m.env.width
	var crumbs []string
	for _, stacked := range m.stack[1:] {
		crumbs = append(crumbs, stacked.Title())
	}
	left := titleStyle.Render("faehigkeiten") + " " + crumbStyle.Render(strings.Join(crumbs, " › "))
	right := barStyle.Render(m.env.version + " ")
	gap := max(0, width-lipgloss.Width(left)-lipgloss.Width(right))
	header := barStyle.MaxWidth(width).Render(left + barStyle.Render(strings.Repeat(" ", gap)) + right)

	target := subtleStyle.MaxWidth(width).Render(" target: " + describeTarget(m.env.target))

	help := "ctrl+c quit"
	if len(m.stack) > 1 {
		help = "esc back • " + help
	}
	if screenHelp := m.top().Help(); strings.HasSuffix(screenHelp, " quit") {
		help = screenHelp // the screen already explains how to quit
	} else if screenHelp != "" {
		help = fitHelp(screenHelp, help, width-footerStyle.GetHorizontalPadding())
	}
	footer := footerStyle.Width(width).MaxWidth(width).MaxHeight(1).Render(help)

	body := lipgloss.NewStyle().
		Padding(0, 1).
		Width(width).MaxWidth(width).
		Height(m.env.bodyHeight()).MaxHeight(m.env.bodyHeight()).
		Render(m.top().View())

	return lipgloss.JoinVertical(lipgloss.Left, header, target, "", body, "", footer)
}

// fitHelp joins a screen's help screenHelp and the global keys in base into
// one line of at most width columns. It drops keys from the end of screenHelp, marking the gap
// with "…", so that base stays visible, unless that leaves less than half the
// line for screenHelp; then the line is clipped as a whole.
func fitHelp(screenHelp, base string, width int) string {
	full := screenHelp + " • " + base
	if lipgloss.Width(full) <= width {
		return full
	}
	tail := " • … • " + base
	room := width - lipgloss.Width(tail)
	if room < width/2 {
		return full
	}
	keys := strings.Split(screenHelp, " • ")
	for len(keys) > 0 && lipgloss.Width(strings.Join(keys, " • ")) > room {
		keys = keys[:len(keys)-1]
	}
	if len(keys) == 0 {
		return full
	}
	return strings.Join(keys, " • ") + tail
}

// bodyHeight is the number of lines available to a screen's content.
func (e *env) bodyHeight() int {
	return max(3, e.height-chromeLines)
}

// bodyWidth is the number of columns available to a screen's content.
func (e *env) bodyWidth() int {
	return max(20, e.width-2)
}

func describeTarget(target install.Target) string {
	if target.Scope == agent.ScopeGlobal {
		return "global (" + target.Home + ")"
	}
	return "project " + target.ProjectRoot
}
