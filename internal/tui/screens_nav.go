package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

func newSpinner() spinner.Model {
	spin := spinner.New()
	spin.Spinner = spinner.Dot
	spin.Style = accentStyle
	return spin
}

// tick advances spin while active; otherwise it lets the spinner stop.
func tick(spin *spinner.Model, active bool, msg spinner.TickMsg) tea.Cmd {
	if !active {
		return nil
	}
	var cmd tea.Cmd
	*spin, cmd = spin.Update(msg)
	return cmd
}

// spinLine renders spin in front of text, which is still in progress.
func spinLine(spin spinner.Model, text string) string {
	return spin.View() + " " + text + " …"
}

// listWithMsg renders list above msg, if any.
func listWithMsg(screenEnv *env, list *pickList, msg string) string {
	view := list.View(screenEnv.bodyWidth(), screenEnv.bodyHeight()-1)
	if msg != "" {
		view += "\n" + warnStyle.Render(msg)
	}
	return view
}

// ---- menu ----

type menuScreen struct {
	env  *env
	list *pickList
}

const (
	menuBrowse     = "browse"
	menuSearch     = "search"
	menuFavourites = "favourites"
	menuBundles    = "bundles"
	menuAdd        = "add"
	menuInstalled  = "installed"
	menuUpdates    = "updates"
	menuTarget     = "target"
	menuSettings   = "settings"
	menuQuit       = "quit"
)

func newMenu(screenEnv *env) *menuScreen {
	return &menuScreen{env: screenEnv, list: newPickList([]pickItem{
		{Title: "Browse repositories", Desc: "Pick skills from well-known and your own skill repositories", Value: menuBrowse},
		{Title: "Search skills", Desc: "Search all known repositories (or skills.sh) by name and description", Value: menuSearch},
		{Title: "Add repository", Desc: "Install from any GitHub repo, git URL or local directory", Value: menuAdd},
		{Title: "Installed skills", Desc: "Show and remove skills installed in the current target", Value: menuInstalled},
		{Title: "Check for updates", Desc: "Compare tracked skills by version or content hash", Value: menuUpdates},
		{Title: "Favourite skills", Desc: "Skills you marked with f, from every repository", Value: menuFavourites},
		{Title: "Skill bundles", Desc: "Your named collections of skills, installed in one step", Value: menuBundles},
		{Title: "Change target", Desc: "Switch between a project directory and the global scope", Value: menuTarget},
		{Title: "Settings", Desc: "Default agents, agent directories and repositories", Value: menuSettings},
		{Title: "Quit", Value: menuQuit},
	}, false)}
}

func (s *menuScreen) Init() tea.Cmd { return nil }
func (s *menuScreen) Title() string { return "" }
func (s *menuScreen) Help() string  { return "↑/↓ move • enter select • q quit" }

func (s *menuScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "q", "esc":
		return tea.Quit
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		switch item.Value {
		case menuBrowse:
			return push(newReposScreen(s.env))
		case menuSearch:
			return push(newSearchScreen(s.env))
		case menuFavourites:
			return push(newFavouritesScreen(s.env))
		case menuBundles:
			return push(newBundlesScreen(s.env))
		case menuAdd:
			return push(newAddRepoScreen(s.env))
		case menuInstalled:
			return push(newInstalledScreen(s.env))
		case menuUpdates:
			return push(newUpdatesScreen(s.env))
		case menuTarget:
			return push(newTargetScreen(s.env))
		case menuSettings:
			return push(newSettingsScreen(s.env))
		case menuQuit:
			return tea.Quit
		}
	}
	return nil
}

func (s *menuScreen) View() string { return s.list.View(s.env.bodyWidth(), s.env.bodyHeight()) }

// ---- target ----

type targetScreen struct {
	env      *env
	list     *pickList
	path     textinput.Model
	askPath  bool
	err      error
	onChange func(choice targetChoice)
}

type targetChoice struct {
	scope agent.Scope
	root  string
}

func newTargetScreen(screenEnv *env) *targetScreen {
	return newTargetPicker(screenEnv, screenEnv.target.Scope, screenEnv.target.ProjectRoot, func(choice targetChoice) {
		if target, err := screenEnv.app.Target(choice.scope, choice.root); err == nil {
			screenEnv.target = target
		}
	})
}

// newTargetPicker asks for a scope and, for project scope, a directory.
func newTargetPicker(screenEnv *env, scope agent.Scope, root string, onChange func(targetChoice)) *targetScreen {
	list := newPickList([]pickItem{
		{Title: "Project", Desc: "Install into a project directory (skills are committed with the project)", Value: agent.ScopeProject},
		{Title: "Global", Desc: "Install for your user, available in every project (" + screenEnv.app.Home + ")", Value: agent.ScopeGlobal},
	}, false)
	list.Focus(func(item pickItem) bool { return item.Value == scope })
	pathInput := newInput()
	pathInput.Prompt = "project directory: "
	pathInput.SetValue(root)
	pathInput.Width = 60
	return &targetScreen{env: screenEnv, list: list, path: pathInput, onChange: onChange}
}

func (s *targetScreen) Init() tea.Cmd { return nil }
func (s *targetScreen) Title() string { return "Target" }
func (s *targetScreen) Help() string {
	if s.askPath {
		return "enter confirm (git root is detected automatically)"
	}
	return "↑/↓ move • enter select"
}

func (s *targetScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if s.askPath {
		return s.pathKey(key)
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		return s.choose()
	}
	return nil
}

// pathKey handles a key while the project directory is asked for.
func (s *targetScreen) pathKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		s.askPath, s.err = false, nil
		s.path.Blur()
		return nil
	case "enter":
		root, err := app.ProjectRoot(strings.TrimSpace(s.path.Value()))
		if err != nil {
			s.err = err
			return nil
		}
		s.onChange(targetChoice{scope: agent.ScopeProject, root: root})
		return pop
	}
	var cmd tea.Cmd
	s.path, cmd = s.path.Update(key)
	return cmd
}

// choose takes the scope under the cursor. For project scope it asks for the
// directory, prefilled with the git root of the working directory.
func (s *targetScreen) choose() tea.Cmd {
	item, _ := s.list.Current()
	if item.Value == agent.ScopeGlobal {
		s.onChange(targetChoice{scope: agent.ScopeGlobal})
		return pop
	}
	s.askPath = true
	if s.path.Value() == "" {
		if root, err := app.ProjectRoot(""); err == nil {
			s.path.SetValue(root)
		}
	}
	s.path.CursorEnd()
	return s.path.Focus()
}

func (s *targetScreen) View() string {
	if !s.askPath {
		return "Where should skills be installed?\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-2)
	}
	view := s.path.View()
	if s.err != nil {
		view += "\n\n" + errStyle.Render(s.err.Error())
	}
	return view
}

// ---- repositories ----

type reposScreen struct {
	env  *env
	list *pickList
	msg  string
}

func newReposScreen(screenEnv *env) *reposScreen {
	repos := &reposScreen{env: screenEnv}
	repos.list = newPickList(nil, false)
	repos.reload()
	return repos
}

func (s *reposScreen) reload() {
	var items []pickItem
	for _, repo := range s.env.app.Repos() {
		badge := ""
		switch {
		case repo.Custom:
			badge = "custom"
		case repo.Stars > 0:
			badge = fmt.Sprintf("★ %s", humanCount(repo.Stars))
		}
		description := repo.Description
		if description == "" {
			description = repo.URL
		}
		items = append(items, pickItem{Title: repo.Name, Desc: description, Badge: badge, Value: repo})
	}
	s.list.SetItems(items)
}

func humanCount(count int) string {
	if count >= 1000 {
		return fmt.Sprintf("%.1fk", float64(count)/1000)
	}
	return fmt.Sprint(count)
}

func (s *reposScreen) Init() tea.Cmd   { return nil }
func (s *reposScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *reposScreen) Title() string   { return "Repositories" }
func (s *reposScreen) Help() string {
	return "enter open • / filter • n add repository • d remove custom"
}

func (s *reposScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "n":
		return push(newAddRepoScreen(s.env))
	case "d":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		repo := item.Value.(registry.Repo)
		if !repo.Custom {
			s.msg = "builtin repositories cannot be removed"
			return nil
		}
		if err := removeRepo(s.env, repo.URL); err != nil {
			s.msg = err.Error()
			return nil
		}
		s.msg = "removed " + repo.Name
		s.reload()
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		repo := item.Value.(registry.Repo)
		return push(newSkillsScreen(s.env, repo.Name, repo.URL, repo.Ref, ""))
	}
	return nil
}

func (s *reposScreen) View() string { return listWithMsg(s.env, s.list, s.msg) }

// ---- add repository ----

type addRepoScreen struct {
	env  *env
	form form
}

func newAddRepoScreen(screenEnv *env) *addRepoScreen {
	return &addRepoScreen{env: screenEnv, form: newSourceRefForm()}
}

// newSourceRefForm asks for a repository and an optional branch or tag.
func newSourceRefForm() form {
	sourceInput := formInput("source: ", "", "owner/repo, https://…, git@…, or ./local/dir")
	sourceInput.Width = 60
	ref := formInput("branch/tag (optional): ", "", "")
	ref.Width = 30
	return form{inputs: []textinput.Model{sourceInput, ref}}
}

func (s *addRepoScreen) Init() tea.Cmd { return s.form.Focus() }
func (s *addRepoScreen) Title() string { return "Add repository" }
func (s *addRepoScreen) Help() string  { return "tab next field • enter add & open" }

func (s *addRepoScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		sourceURL, err := source.Normalize(s.form.value(0))
		if err != nil {
			s.form.err = err
			return nil
		}
		ref := s.form.value(1)
		name := source.DisplayName(sourceURL)
		err = commit(s.env, func(appConfig *config.Config) error {
			appConfig.AddRepo(config.Repo{Name: name, URL: sourceURL, Ref: ref})
			return nil
		})
		if err != nil {
			s.form.err = err
			return nil
		}
		return replace(newSkillsScreen(s.env, name, sourceURL, ref, ""))
	}
	return s.form.Update(key)
}

func (s *addRepoScreen) View() string {
	return s.form.View("Add a skill repository. It is saved to your configuration and shows up\nin the repository list.")
}
