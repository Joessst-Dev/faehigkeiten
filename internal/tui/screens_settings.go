package tui

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ---- settings ----

type settingsScreen struct {
	env  *env
	list *pickList
}

const (
	settingsDefaults = "defaults"
	settingsAgents   = "agents"
	settingsRepos    = "repos"
)

func newSettingsScreen(screenEnv *env) *settingsScreen {
	settings := &settingsScreen{env: screenEnv, list: newPickList(nil, false)}
	settings.reload()
	return settings
}

func (s *settingsScreen) reload() {
	appConfig := s.env.app.Config
	defaults := "detect agents in the target"
	if ids := appConfig.DefaultAgentList(); len(ids) > 0 {
		defaults = strings.Join(ids, ", ")
	}
	s.list.SetItems([]pickItem{
		{Title: "Default agents", Desc: "Preselected when installing: " + defaults, Value: settingsDefaults},
		{Title: "Agents", Desc: fmt.Sprintf("Skill directories of each agent (%s)", plural(len(appConfig.AgentOverrides()), "override", "overrides")), Value: settingsAgents},
		{Title: "Repositories", Desc: fmt.Sprintf("Your own skill repositories (%s)", plural(len(appConfig.RepoList()), "repository", "repositories")), Value: settingsRepos},
	})
}

func plural(count int, one, many string) string {
	if count == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", count, many)
}

func (s *settingsScreen) Init() tea.Cmd   { return nil }
func (s *settingsScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *settingsScreen) Title() string   { return "Settings" }
func (s *settingsScreen) Help() string    { return "↑/↓ move • enter select" }

func (s *settingsScreen) Update(msg tea.Msg) tea.Cmd {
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
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		switch item.Value {
		case settingsDefaults:
			return push(newDefaultAgentsScreen(s.env))
		case settingsAgents:
			return push(newAgentsScreen(s.env))
		case settingsRepos:
			return push(newSettingsReposScreen(s.env))
		}
	}
	return nil
}

func (s *settingsScreen) View() string {
	view := s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-2)
	if path, err := config.Path(); err == nil {
		view += "\n\n" + subtleStyle.Render("saved to "+path)
	}
	return view
}

// commit applies change to the configuration file as it is now, so edits
// made outside the TUI are kept, and saves it. Only then does the running app
// take over the result, so nothing sees a change that was not saved.
func commit(screenEnv *env, change func(*config.Config) error) error {
	appConfig, err := config.Load()
	if err != nil {
		return err
	}
	if err := change(appConfig); err != nil {
		return err
	}
	if err := appConfig.Save(); err != nil {
		return err
	}
	screenEnv.app.Config.Replace(appConfig)
	screenEnv.app.Agents.Reload(screenEnv.app.Config)
	return nil
}

// removeRepo removes the repository with the given URL from the configuration.
func removeRepo(screenEnv *env, url string) error {
	return commit(screenEnv, func(appConfig *config.Config) error {
		appConfig.RemoveRepo(url)
		return nil
	})
}

// installedFor returns the skills installed for the agent agentIdentifier in
// the current target and globally. Other projects are not checked.
func installedFor(screenEnv *env, agentIdentifier string) []string {
	targets := []install.Target{screenEnv.target}
	if screenEnv.target.Scope != agent.ScopeGlobal {
		if globalTarget, err := screenEnv.app.Target(agent.ScopeGlobal, ""); err == nil {
			targets = append(targets, globalTarget)
		}
	}
	var names []string
	for _, target := range targets {
		installer, err := screenEnv.app.Installer(target)
		if err != nil {
			continue
		}
		names = append(names, lockedSkillsFor(installer.Lock, agentIdentifier)...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// lockedSkillsFor returns the skills that lockfile records as installed for
// the agent agentIdentifier.
func lockedSkillsFor(lockfile *lock.File, agentIdentifier string) []string {
	var names []string
	for _, entry := range lockfile.Skills {
		if slices.Contains(entry.Agents, agentIdentifier) {
			names = append(names, entry.Name)
		}
	}
	return names
}

// installedNote names the skills installed for the agent agentIdentifier.
func installedNote(agentIdentifier string, names []string) string {
	return "Skills installed for " + agentIdentifier + " (" + strings.Join(names, ", ") + ")"
}

// ---- default agents ----

type defaultAgentsScreen struct {
	env  *env
	list *pickList
	err  error
}

func newDefaultAgentsScreen(screenEnv *env) *defaultAgentsScreen {
	preselected := screenEnv.app.Config.DefaultAgentList()
	var items []pickItem
	for _, knownAgent := range screenEnv.app.Agents.All() {
		items = append(items, pickItem{Title: knownAgent.Name, Desc: knownAgent.ID, Checked: slices.Contains(preselected, knownAgent.ID), Value: knownAgent.ID})
	}
	// Show configured IDs that are not known agents. They make installs
	// without --agent fail, so saving drops them unless they are checked.
	for _, configuredID := range preselected {
		if _, ok := screenEnv.app.Agents.Get(configuredID); !ok {
			items = append(items, pickItem{Title: configuredID, Desc: "not a known agent – check to keep", Badge: "unknown", Value: configuredID})
		}
	}
	return &defaultAgentsScreen{env: screenEnv, list: newPickList(items, true)}
}

func (s *defaultAgentsScreen) Init() tea.Cmd { return nil }
func (s *defaultAgentsScreen) Title() string { return "Default agents" }
func (s *defaultAgentsScreen) Help() string {
	return "space toggle • a all • c clear • enter save"
}

func (s *defaultAgentsScreen) Update(msg tea.Msg) tea.Cmd {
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
	case "c":
		s.list.SetVisibleChecked(false)
	case "enter":
		var ids []string
		for _, item := range s.list.Checked() {
			ids = append(ids, item.Value.(string))
		}
		err := commit(s.env, func(appConfig *config.Config) error {
			appConfig.SetDefaultAgents(ids)
			return nil
		})
		if err != nil {
			s.err = err
			return nil
		}
		return pop
	}
	return nil
}

func (s *defaultAgentsScreen) View() string {
	view := "Agents preselected when installing. With none checked, agents found in\nthe target are preselected.\n\n" +
		s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-4)
	if s.err != nil {
		view += "\n" + errStyle.Render(s.err.Error())
	}
	return view
}

// ---- agents ----

type agentsScreen struct {
	env  *env
	list *pickList
	msg  string
	// confirm is the agent whose reset or deletion waits for a second d,
	// because skills are installed for it.
	confirm string
}

func newAgentsScreen(screenEnv *env) *agentsScreen {
	agents := &agentsScreen{env: screenEnv, list: newPickList(nil, false)}
	agents.reload()
	return agents
}

func (s *agentsScreen) reload() {
	overrides := s.env.app.Config.AgentOverrides()
	var items []pickItem
	for _, knownAgent := range s.env.app.Agents.All() {
		_, overridden := overrides[knownAgent.ID]
		badge := agentBadge(knownAgent.ID, overridden)
		items = append(items, pickItem{Title: knownAgent.Name, Desc: dirOrNone(knownAgent.ProjectDir) + " • " + dirOrNone(knownAgent.GlobalDir), Badge: badge, Value: knownAgent.ID})
	}
	s.list.SetItems(items)
}

// agentBadge marks an agent whose directories the configuration overrides
// ("override"), or that the configuration defines ("custom").
func agentBadge(agentIdentifier string, overridden bool) string {
	switch {
	case !overridden:
		return ""
	case !isBuiltin(agentIdentifier):
		return "custom"
	}
	return "override"
}

func dirOrNone(dir string) string {
	if dir == "" {
		return "–"
	}
	return dir
}

func builtinAgent(agentIdentifier string) (agent.Agent, bool) {
	builtin := agent.Builtin()
	i := slices.IndexFunc(builtin, func(candidate agent.Agent) bool { return candidate.ID == agentIdentifier })
	if i < 0 {
		return agent.Agent{}, false
	}
	return builtin[i], true
}

func isBuiltin(agentIdentifier string) bool {
	_, ok := builtinAgent(agentIdentifier)
	return ok
}

func (s *agentsScreen) Init() tea.Cmd   { return nil }
func (s *agentsScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *agentsScreen) Title() string   { return "Agents" }
func (s *agentsScreen) Help() string {
	return "enter edit • n new agent • d reset/delete • / filter"
}

func (s *agentsScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	confirm := s.confirm
	s.confirm = ""
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "n":
		s.msg = ""
		return push(newAgentFormScreen(s.env, ""))
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		s.msg = ""
		return push(newAgentFormScreen(s.env, item.Value.(string)))
	case "d":
		return s.resetOrDelete(confirm)
	}
	return nil
}

// resetOrDelete resets the agent under the cursor to its builtin directories,
// or deletes it when it is not builtin. When skills are installed for it, it
// only warns, unless confirm, the agent of the previous d, is this agent.
func (s *agentsScreen) resetOrDelete(confirm string) tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	agentIdentifier := item.Value.(string)
	if _, ok := s.env.app.Config.AgentOverrides()[agentIdentifier]; !ok {
		s.msg = agentIdentifier + " uses the builtin directories"
		return nil
	}
	builtin := isBuiltin(agentIdentifier)
	if names := installedFor(s.env, agentIdentifier); len(names) > 0 && confirm != agentIdentifier {
		s.confirm = agentIdentifier
		if builtin {
			s.msg = installedNote(agentIdentifier, names) + " stay in its current directories. Press d again to reset it."
		} else {
			s.msg = installedNote(agentIdentifier, names) + " can no longer be updated or uninstalled once it is deleted. Press d again to delete it."
		}
		return nil
	}
	err := commit(s.env, func(appConfig *config.Config) error {
		appConfig.RemoveAgent(agentIdentifier)
		if !builtin {
			// A deleted agent can no longer be preselected.
			appConfig.SetDefaultAgents(slices.DeleteFunc(appConfig.DefaultAgentList(), func(configuredID string) bool { return configuredID == agentIdentifier }))
		}
		return nil
	})
	switch {
	case err != nil:
		s.msg = err.Error()
	case builtin:
		s.msg = "reset " + agentIdentifier + " to the builtin directories"
	default:
		s.msg = "deleted " + agentIdentifier
	}
	s.reload()
	return nil
}

func (s *agentsScreen) View() string {
	if s.msg == "" {
		return s.list.View(s.env.bodyWidth(), s.env.bodyHeight())
	}
	msg := warnStyle.Width(s.env.bodyWidth()).Render(s.msg)
	return s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-lipgloss.Height(msg)) + "\n" + msg
}

// ---- form ----

// form is a column of text inputs with one focused field.
type form struct {
	inputs []textinput.Model
	focus  int
	err    error
}

func (f *form) Focus() tea.Cmd { return f.inputs[f.focus].Focus() }
func (f *form) Blur()          { f.inputs[f.focus].Blur() }

func (f *form) value(i int) string { return strings.TrimSpace(f.inputs[i].Value()) }

// Update moves between fields or edits the focused one.
func (f *form) Update(key tea.KeyMsg) tea.Cmd {
	step := 0
	switch key.String() {
	case "tab", "down":
		step = 1
	case "shift+tab", "up":
		step = -1
	}
	if step != 0 {
		f.Blur()
		f.focus = (f.focus + step + len(f.inputs)) % len(f.inputs)
		return f.Focus()
	}
	var cmd tea.Cmd
	f.inputs[f.focus], cmd = f.inputs[f.focus].Update(key)
	return cmd
}

func (f *form) View(intro string) string {
	view := intro + "\n\n" + f.fields()
	if f.err != nil {
		view += "\n\n" + errStyle.Render(f.err.Error())
	}
	return view
}

// fields renders the inputs, one per line.
func (f *form) fields() string {
	lines := make([]string, len(f.inputs))
	for i, input := range f.inputs {
		lines[i] = input.View()
	}
	return strings.Join(lines, "\n")
}

func formInput(prompt, value, placeholder string) textinput.Model {
	input := newInput()
	input.Prompt = prompt
	input.Placeholder = placeholder
	input.SetValue(value)
	input.Width = 50
	return input
}

// ---- agent form ----

// agentID matches IDs usable in --agent lists and directory names.
var agentID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

const (
	agentFieldID = iota
	agentFieldName
	agentFieldProject
	agentFieldGlobal
)

type agentFormScreen struct {
	env *env
	// id is empty for a new agent.
	id      string
	builtin bool
	// installed lists skills installed for the agent; changing its
	// directories does not move them.
	installed []string
	form      form
}

func newAgentFormScreen(screenEnv *env, agentIdentifier string) *agentFormScreen {
	agentForm := &agentFormScreen{env: screenEnv, id: agentIdentifier}
	override := screenEnv.app.Config.AgentOverrides()[agentIdentifier]
	builtinDefaults, builtin := builtinAgent(agentIdentifier)
	agentForm.builtin = builtin
	idInput := formInput("id:          ", agentIdentifier, "my-agent")
	agentForm.form.inputs = []textinput.Model{
		idInput,
		formInput("name:        ", override.Name, builtinDefaults.Name),
		formInput("project dir: ", override.ProjectDir, builtinDefaults.ProjectDir),
		formInput("global dir:  ", override.GlobalDir, builtinDefaults.GlobalDir),
	}
	if agentIdentifier != "" {
		// The ID names the agent in lockfiles, so it is fixed once created.
		agentForm.form.inputs = agentForm.form.inputs[agentFieldName:]
		agentForm.installed = installedFor(screenEnv, agentIdentifier)
	}
	return agentForm
}

func (s *agentFormScreen) Init() tea.Cmd { return s.form.Focus() }
func (s *agentFormScreen) Title() string {
	if s.id == "" {
		return "New agent"
	}
	return s.id
}
func (s *agentFormScreen) Help() string { return "tab next field • enter save" }

// field returns the value of the given agentField*, accounting for the
// missing ID field when editing.
func (s *agentFormScreen) field(i int) string {
	if s.id != "" {
		i--
	}
	return s.form.value(i)
}

func (s *agentFormScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		if err := s.save(); err != nil {
			s.form.err = err
			return nil
		}
		return pop
	}
	return s.form.Update(key)
}

func (s *agentFormScreen) save() error {
	agentIdentifier := s.id
	if agentIdentifier == "" {
		agentIdentifier = s.field(agentFieldID)
		switch {
		case agentIdentifier == "":
			return fmt.Errorf("the id is required")
		case !agentID.MatchString(agentIdentifier):
			return fmt.Errorf("the id may only contain letters, digits, '.', '_' and '-'")
		}
		if _, ok := s.env.app.Agents.Get(agentIdentifier); ok {
			return fmt.Errorf("agent %s already exists", agentIdentifier)
		}
	}
	override := config.AgentOverride{
		Name:       s.field(agentFieldName),
		ProjectDir: s.field(agentFieldProject),
		GlobalDir:  s.field(agentFieldGlobal),
	}
	var err error
	if override.ProjectDir, err = cleanAgentDir(override.ProjectDir, false); err != nil {
		return fmt.Errorf("project dir: %w", err)
	}
	if override.GlobalDir, err = cleanAgentDir(override.GlobalDir, true); err != nil {
		return fmt.Errorf("global dir: %w", err)
	}
	if !s.builtin && override.ProjectDir == "" && override.GlobalDir == "" {
		return fmt.Errorf("set a project or global directory")
	}
	return commit(s.env, func(appConfig *config.Config) error {
		if s.builtin && override == (config.AgentOverride{}) {
			appConfig.RemoveAgent(agentIdentifier)
		} else {
			appConfig.SetAgent(agentIdentifier, override)
		}
		return nil
	})
}

// cleanAgentDir checks a skills directory entered for an agent and returns it
// slash-separated. Project directories must stay inside the project; global
// ones are relative to the home directory (a leading ~/ is dropped) or
// absolute.
func cleanAgentDir(dir string, global bool) (string, error) {
	if dir == "" {
		return "", nil
	}
	if global {
		if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			dir = rest
		}
		if filepath.IsAbs(dir) {
			return filepath.Clean(dir), nil
		}
	}
	native := filepath.FromSlash(dir)
	if strings.HasPrefix(dir, "~") || !filepath.IsLocal(native) {
		if global {
			return "", fmt.Errorf("%q must be relative to your home directory or absolute", dir)
		}
		return "", fmt.Errorf("%q must be a path inside the project", dir)
	}
	return filepath.ToSlash(filepath.Clean(native)), nil
}

func (s *agentFormScreen) View() string {
	intro := "Directories are relative to the project root and your home directory.\n"
	if s.builtin {
		intro += "Leave a field empty to keep the builtin value shown in grey."
	} else {
		intro += "Leave a directory empty if the agent does not support that scope."
	}
	if len(s.installed) > 0 {
		intro += "\n\n" + warnStyle.Width(s.env.bodyWidth()).Render(installedNote(s.id, s.installed)+
			" stay where they are when the directories change, but are then updated and uninstalled in the new ones. "+
			"Uninstall them first and reinstall them afterwards.")
	}
	return s.form.View(intro)
}

// ---- repositories (settings) ----

type settingsReposScreen struct {
	env  *env
	list *pickList
	msg  string
}

func newSettingsReposScreen(screenEnv *env) *settingsReposScreen {
	repos := &settingsReposScreen{env: screenEnv, list: newPickList(nil, false)}
	repos.list.emptyMsg = "no repositories yet – press n to add one"
	repos.reload()
	return repos
}

func (s *settingsReposScreen) reload() {
	var items []pickItem
	for _, repo := range s.env.app.Config.RepoList() {
		name := repo.Name
		if name == "" {
			name = source.DisplayName(repo.URL)
		}
		description := repo.URL
		if repo.Ref != "" {
			description += " @ " + repo.Ref
		}
		items = append(items, pickItem{Title: name, Desc: description, Value: repo})
	}
	s.list.SetItems(items)
}

func (s *settingsReposScreen) Init() tea.Cmd   { return nil }
func (s *settingsReposScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *settingsReposScreen) Title() string   { return "Repositories" }
func (s *settingsReposScreen) Help() string {
	return "enter edit • n add • d remove • / filter"
}

func (s *settingsReposScreen) Update(msg tea.Msg) tea.Cmd {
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
		s.msg = ""
		return push(newRepoFormScreen(s.env, nil))
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		s.msg = ""
		repo := item.Value.(config.Repo)
		return push(newRepoFormScreen(s.env, &repo))
	case "d":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		if err := removeRepo(s.env, item.Value.(config.Repo).URL); err != nil {
			s.msg = err.Error()
			return nil
		}
		s.msg = "removed " + item.Title
		s.reload()
	}
	return nil
}

func (s *settingsReposScreen) View() string { return listWithMsg(s.env, s.list, s.msg) }

// ---- repository form ----

type repoFormScreen struct {
	env *env
	// original is the repository being edited, nil for a new one.
	original *config.Repo
	form     form
}

func newRepoFormScreen(screenEnv *env, original *config.Repo) *repoFormScreen {
	var repo config.Repo
	if original != nil {
		repo = *original
		// A name derived from the source is derived again, so it follows
		// a changed source.
		if repo.Name == source.DisplayName(repo.URL) {
			repo.Name = ""
		}
	}
	return &repoFormScreen{env: screenEnv, original: original, form: form{inputs: []textinput.Model{
		formInput("source:     ", repo.URL, "owner/repo, https://…, git@…, or ./local/dir"),
		formInput("branch/tag: ", repo.Ref, "default branch"),
		formInput("name:       ", repo.Name, "derived from the source"),
	}}}
}

func (s *repoFormScreen) Init() tea.Cmd { return s.form.Focus() }
func (s *repoFormScreen) Title() string {
	if s.original == nil {
		return "Add repository"
	}
	return "Edit repository"
}
func (s *repoFormScreen) Help() string { return "tab next field • enter save" }

func (s *repoFormScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		if err := s.save(); err != nil {
			s.form.err = err
			return nil
		}
		return pop
	}
	return s.form.Update(key)
}

func (s *repoFormScreen) save() error {
	sourceURL, err := source.Normalize(s.form.value(0))
	if err != nil {
		return err
	}
	repo := config.Repo{URL: sourceURL, Ref: s.form.value(1), Name: s.form.value(2)}
	if repo.Name == "" {
		repo.Name = source.DisplayName(sourceURL)
	}
	return commit(s.env, func(appConfig *config.Config) error {
		if s.original == nil {
			if !appConfig.AddRepo(repo) {
				return fmt.Errorf("%s is already configured", sourceURL)
			}
			return nil
		}
		switch err := appConfig.UpdateRepo(s.original.URL, repo); {
		case errors.Is(err, config.ErrRepoNotFound):
			return fmt.Errorf("%s is no longer configured", s.original.URL)
		case errors.Is(err, config.ErrRepoExists):
			return fmt.Errorf("%s is already configured", sourceURL)
		default:
			return err
		}
	})
}

func (s *repoFormScreen) View() string {
	return s.form.View("Skill repositories show up when browsing and searching.")
}
