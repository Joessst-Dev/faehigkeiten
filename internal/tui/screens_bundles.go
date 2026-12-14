package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// addToBundle adds skills to the bundle named name, creating it if needed,
// and returns a message for the user.
func addToBundle(screenEnv *env, name string, skills []config.BundleSkill) (string, error) {
	var added, updated int
	err := commit(screenEnv, func(appConfig *config.Config) error {
		for _, bundleSkill := range skills {
			switch change, err := appConfig.AddToBundle(name, bundleSkill); {
			case err != nil:
				return err
			case change == config.BundleAdded:
				added++
			case change == config.BundleUpdated:
				updated++
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(skills) == 1 {
		switch skillName := skills[0].Name; {
		case added == 1:
			return "added " + skillName + " to " + name, nil
		case updated == 1:
			return "updated " + skillName + " in " + name, nil
		default:
			return skillName + " is already in " + name, nil
		}
	}
	msg := "added " + plural(added, "skill", "skills") + " to " + name
	if updated > 0 {
		msg += fmt.Sprintf(", updated %d", updated)
	}
	if same := len(skills) - added - updated; same > 0 {
		msg += fmt.Sprintf(" (%d already in it)", same)
	}
	return msg, nil
}

// bundleDescription describes a bundle in a list. The skills of linked bundles
// and of parents are not fetched for it.
func bundleDescription(bundle config.Bundle) string {
	description := plural(len(bundle.Skills), "skill", "skills")
	if bundle.Linked() {
		description = "from " + app.LinkedFrom(bundle)
	}
	if bundle.Inherits() {
		description += " • extends " + refsText(bundle.Extends)
	}
	if bundle.Description != "" {
		description += " • " + bundle.Description
	}
	return description
}

// bundleBadge describes which version of bundleSkill a bundle installs.
func bundleBadge(bundleSkill config.BundleSkill) string {
	if bundleSkill.Version == "" {
		return "latest"
	}
	return install.PinLabel(bundleSkill.Version)
}

// ---- add skills to a bundle ----

// newBundleItem is the value of the list row that creates a bundle.
type newBundleItem struct{}

type bundlePicker struct {
	env    *env
	skills []config.BundleSkill
	list   *pickList
	onDone func(msg string)
	err    error
}

// newBundlePicker adds skills to a bundle the user picks or creates, then
// reports the result with onDone.
func newBundlePicker(screenEnv *env, skills []config.BundleSkill, onDone func(string)) *bundlePicker {
	bundles := screenEnv.app.Config.BundleList()
	config.SortBundles(bundles)
	items := []pickItem{{Title: "+ New bundle…", Desc: "Create a bundle with " + skillNames(skills), Value: newBundleItem{}}}
	for _, bundle := range bundles {
		if bundle.Linked() {
			continue // its skills come from its bundle file
		}
		item := pickItem{Title: bundle.Name, Desc: bundleDescription(bundle), Value: bundle.Name}
		if containsAll(bundle, skills) {
			item.Badge = "already in it"
		}
		items = append(items, item)
	}
	list := newPickList(items, false)
	if len(items) > 1 {
		list.Focus(func(item pickItem) bool { _, isNew := item.Value.(newBundleItem); return !isNew })
	}
	return &bundlePicker{env: screenEnv, skills: skills, list: list, onDone: onDone}
}

// refsText lists the parents of a bundle as the bundle form takes them.
func refsText(refs []config.BundleRef) string {
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.String()
	}
	return strings.Join(names, ", ")
}

// parseRefs reads the parents of a bundle as the bundle form takes them, comma
// separated. A parent written as it was shown is kept as it was, with its ref.
func parseRefs(text string, old []config.BundleRef) ([]config.BundleRef, error) {
	var refs []config.BundleRef
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		ref, err := parseBundleRefPart(part, old)
		if err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// parseBundleRefPart reads one parent for parseRefs: the one of old when part
// is written as it was shown, otherwise a new reference with its source
// normalized.
func parseBundleRefPart(part string, old []config.BundleRef) (config.BundleRef, error) {
	if i := slices.IndexFunc(old, func(candidate config.BundleRef) bool { return candidate.String() == part }); i >= 0 {
		return old[i], nil
	}
	ref, err := config.ParseBundleRef(part)
	if err != nil {
		return config.BundleRef{}, err
	}
	if ref.Local() {
		return ref, nil
	}
	ref.Source, ref.Ref = splitRef(ref.Source)
	if ref.Source, err = source.Normalize(ref.Source); err != nil {
		return config.BundleRef{}, fmt.Errorf("%s: %w", part, err)
	}
	return ref, nil
}

// splitRef splits the branch or tag off sourceWithRef (source@ref), as
// refsText writes it. The @ of git@host:path is not one: what follows it has a
// colon, and a URL needs a path before its @ref. A directory that exists is
// never split.
func splitRef(sourceWithRef string) (string, string) {
	i := strings.LastIndex(sourceWithRef, "@")
	if i <= 0 || i == len(sourceWithRef)-1 || strings.Contains(sourceWithRef[i+1:], ":") {
		return sourceWithRef, ""
	}
	if fileInfo, err := os.Stat(sourceWithRef); err == nil && fileInfo.IsDir() {
		return sourceWithRef, ""
	}
	before := sourceWithRef[:i]
	if _, rest, ok := strings.Cut(before, "://"); ok && !strings.Contains(rest, "/") {
		return sourceWithRef, ""
	}
	return before, sourceWithRef[i+1:]
}

// skillNames lists the names of skills, or counts them when there are many.
func skillNames(skills []config.BundleSkill) string {
	if len(skills) > 3 {
		return plural(len(skills), "skill", "skills")
	}
	names := make([]string, len(skills))
	for i, bundleSkill := range skills {
		names[i] = bundleSkill.Name
	}
	return strings.Join(names, ", ")
}

// containsAll reports whether bundle holds every one of skills, as given.
func containsAll(bundle config.Bundle, skills []config.BundleSkill) bool {
	for _, bundleSkill := range skills {
		if !slices.Contains(bundle.Skills, bundleSkill) {
			return false
		}
	}
	return true
}

func (s *bundlePicker) newBundleForm() *bundleFormScreen {
	return newBundleForm(s.env, config.Bundle{}, func(appConfig *config.Config, bundle config.Bundle) error {
		if _, ok := appConfig.Bundle(bundle.Name); ok {
			return fmt.Errorf("%w: %s; pick it from the list instead", config.ErrBundleExists, bundle.Name)
		}
		return appConfig.CreateBundle(bundle)
	}, func(name string) {
		msg, err := addToBundle(s.env, name, s.skills)
		if err != nil {
			msg = err.Error()
		}
		s.onDone(msg)
	})
}

// Init asks for a name right away when there are no bundles yet.
func (s *bundlePicker) Init() tea.Cmd {
	if len(s.list.items) == 1 {
		return replace(s.newBundleForm())
	}
	return nil
}

func (s *bundlePicker) Title() string { return "Add to bundle" }
func (s *bundlePicker) Help() string  { return "enter add • / filter" }

func (s *bundlePicker) Update(msg tea.Msg) tea.Cmd {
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
		name, ok := item.Value.(string)
		if !ok {
			return replace(s.newBundleForm())
		}
		msg, err := addToBundle(s.env, name, s.skills)
		if err != nil {
			s.err = err
			return nil
		}
		s.onDone(msg)
		return pop
	}
	return nil
}

func (s *bundlePicker) View() string {
	view := "Add " + accentStyle.Render(skillNames(s.skills)) + " to which bundle?\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	if s.err != nil {
		view += "\n" + errStyle.Render(s.err.Error())
	}
	return view
}

// ---- bundle name and description ----

type bundleFormScreen struct {
	env     *env
	form    form
	old     config.Bundle // the bundle edited, empty for a new one
	save    func(appConfig *config.Config, bundle config.Bundle) error
	onSaved func(name string)
	spin    spinner.Model
	loading bool // reading the parents before saving
	left    bool // closed while loading: nothing is saved
}

// bundleCheckedMsg reports whether the parents of the bundle could be read.
type bundleCheckedMsg struct {
	bundle config.Bundle
	err    error
}

// newBundleForm asks for the name, description and parents of a bundle,
// prefilled with those of old when one is edited (a linked bundle has no
// parents of its own), and saves them with save.
func newBundleForm(screenEnv *env, old config.Bundle, save func(*config.Config, config.Bundle) error, onSaved func(string)) *bundleFormScreen {
	nameInput := formInput("name: ", old.Name, "e.g. go-starter")
	nameInput.Width = 40
	descriptionInput := formInput("description (optional): ", old.Description, "")
	inputs := []textinput.Model{nameInput, descriptionInput}
	if !old.Linked() {
		extendsInput := formInput("extends (optional): ", refsText(old.Extends), "e.g. base, my-org/bundles#go")
		extendsInput.Width = 60
		inputs = append(inputs, extendsInput)
	}
	return &bundleFormScreen{env: screenEnv, form: form{inputs: inputs}, old: old, save: save, onSaved: onSaved, spin: newSpinner()}
}

func (s *bundleFormScreen) Init() tea.Cmd { return s.form.Focus() }
func (s *bundleFormScreen) Title() string {
	if s.old.Name != "" {
		return "Edit bundle"
	}
	return "New bundle"
}
func (s *bundleFormScreen) Help() string {
	if s.loading {
		return ""
	}
	return "tab next field • enter save"
}

func (s *bundleFormScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case bundleCheckedMsg:
		s.loading = false
		if s.left {
			return nil
		}
		if msg.err != nil {
			s.form.err = fmt.Errorf("bundle %s: %w", msg.bundle.Name, msg.err)
			return nil
		}
		return s.commit(msg.bundle)
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok || s.loading {
		if ok && key.String() == "esc" {
			s.left = true
			return pop
		}
		return nil
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		return s.submit()
	}
	return s.form.Update(key)
}

// submit saves the bundle entered in the form. New parents are checked first.
func (s *bundleFormScreen) submit() tea.Cmd {
	bundle := config.Bundle{Name: s.form.value(0), Description: s.form.value(1)}
	if err := config.ValidateBundleName(bundle.Name); err != nil {
		s.form.err = err
		return nil
	}
	if len(s.form.inputs) > 2 {
		refs, err := parseRefs(s.form.value(2), s.old.Extends)
		if err != nil {
			s.form.err = err
			return nil
		}
		bundle.Extends = refs
	}
	if len(bundle.Extends) == 0 || slices.EqualFunc(bundle.Extends, s.old.Extends, config.BundleRef.Same) {
		return s.commit(bundle)
	}
	return s.checkParents(bundle)
}

// checkParents reads the parents of bundle in the background before it is
// saved.
func (s *bundleFormScreen) checkParents(bundle config.Bundle) tea.Cmd {
	// New parents are read first, as the CLI does, so that a typo or
	// an unreachable repository is not saved. The configuration
	// checks them before that, on a copy that is not saved.
	appConfig, err := config.Load()
	if err == nil {
		err = s.save(appConfig, bundle)
	}
	if err != nil {
		s.form.err = err
		return nil
	}
	unsaved := s.old
	unsaved.Name, unsaved.Description, unsaved.Extends = bundle.Name, bundle.Description, bundle.Extends
	unsaved.Skills, unsaved.Exclude = slices.Clone(unsaved.Skills), slices.Clone(unsaved.Exclude)
	s.loading, s.form.err = true, nil
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		_, err := screenEnv.app.ExpandBundle(screenEnv.ctx, unsaved, true)
		return bundleCheckedMsg{bundle: bundle, err: err}
	}))
}

// commit saves bundle and closes the form.
func (s *bundleFormScreen) commit(bundle config.Bundle) tea.Cmd {
	if err := commit(s.env, func(appConfig *config.Config) error { return s.save(appConfig, bundle) }); err != nil {
		s.form.err = err
		return nil
	}
	if s.onSaved != nil {
		s.onSaved(bundle.Name)
	}
	return pop
}

func (s *bundleFormScreen) View() string {
	if s.loading {
		return spinLine(s.spin, "reading the bundles "+s.form.value(0)+" extends")
	}
	intro := "A bundle is a named collection of skills from any repositories, installed\ntogether, for example into every new project of one kind."
	if len(s.form.inputs) > 2 {
		intro += " It can extend other bundles\n(saved ones by name, or <repository>#<bundle>, comma separated): it gets their skills too."
	}
	return s.form.View(intro)
}

// ---- bundles ----

type bundlesScreen struct {
	env     *env
	list    *pickList
	confirm string // bundle awaiting confirmation of its deletion
	msg     string
	msgErr  bool
}

func newBundlesScreen(screenEnv *env) *bundlesScreen {
	list := newPickList(nil, false)
	list.emptyMsg = "no bundles yet — press n to create one, or b on skills to add them to one"
	bundles := &bundlesScreen{env: screenEnv, list: list}
	bundles.reload()
	return bundles
}

func (s *bundlesScreen) reload() {
	bundles := s.env.app.Config.BundleList()
	config.SortBundles(bundles)
	items := make([]pickItem, 0, len(bundles))
	for _, bundle := range bundles {
		items = append(items, pickItem{Title: bundle.Name, Desc: bundleDescription(bundle), Value: bundle})
	}
	s.list.SetItems(items)
}

// notify shows msg, or err when it is set.
func (s *bundlesScreen) notify(msg string, err error) {
	s.msg, s.msgErr = msg, err != nil
	if err != nil {
		s.msg = err.Error()
	}
}

func (s *bundlesScreen) Init() tea.Cmd   { return nil }
func (s *bundlesScreen) Resume() tea.Cmd { s.reload(); return nil }
func (s *bundlesScreen) Title() string   { return "Bundles" }
func (s *bundlesScreen) Help() string {
	if s.confirm != "" {
		return "y confirm • n cancel"
	}
	return "enter open • n new • e edit • d delete • x export • i import • / filter"
}

func (s *bundlesScreen) Update(msg tea.Msg) tea.Cmd {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if s.confirm != "" {
		name := s.confirm
		s.confirm = ""
		if key.String() != "y" {
			return nil
		}
		err := commit(s.env, func(appConfig *config.Config) error {
			appConfig.DeleteBundle(name)
			return nil
		})
		s.notify("deleted "+name, err)
		s.reload()
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "n":
		return push(newBundleForm(s.env, config.Bundle{}, func(appConfig *config.Config, bundle config.Bundle) error {
			return appConfig.CreateBundle(bundle)
		}, func(name string) { s.notify("created "+name, nil) }))
	case "i":
		return push(newBundleFileScreen(s.env, "", func(msg string) { s.notify(msg, nil) }))
	}
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	bundle := item.Value.(config.Bundle)
	switch key.String() {
	case "enter":
		return push(newBundleScreen(s.env, bundle.Name))
	case "e":
		return push(newBundleForm(s.env, bundle, func(appConfig *config.Config, edited config.Bundle) error {
			if err := appConfig.RenameBundle(bundle.Name, edited.Name); err != nil {
				return err
			}
			if !bundle.Linked() {
				if err := appConfig.SetBundleExtends(edited.Name, edited.Extends); err != nil {
					return err
				}
			}
			return appConfig.SetBundleDescription(edited.Name, edited.Description)
		}, func(name string) { s.notify("saved "+name, nil) }))
	case "d":
		s.confirm = bundle.Name
	case "x":
		return push(newBundleFileScreen(s.env, bundle.Name, func(msg string) { s.notify(msg, nil) }))
	}
	return nil
}

func (s *bundlesScreen) View() string {
	view := s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-1)
	switch {
	case s.confirm != "":
		question := "Delete bundle " + s.confirm + "? Installed skills stay installed."
		if extenders := s.env.app.Config.Extenders(s.confirm); len(extenders) > 0 {
			question += " " + strings.Join(extenders, ", ") + " extend it."
		}
		view += "\n" + warnStyle.Render(question+" (y/n)")
	case s.msg == "":
	case s.msgErr:
		view += "\n" + errStyle.Render(s.msg)
	default:
		view += "\n" + okStyle.Render(s.msg)
	}
	return view
}

// ---- export and import ----

type bundleFileScreen struct {
	env     *env
	bundle  string // bundle to export; "" imports
	form    form
	spin    spinner.Model
	loading bool // fetching a bundle repository
	left    bool // closed while loading: the import is dropped
	onDone  func(msg string)
}

// bundleRepoMsg reports a bundle repository read for import, and the bundle
// of it that was named, if any.
type bundleRepoMsg struct {
	repo *app.BundleRepo
	pick string
	err  error
}

// newBundleFileScreen exports the bundle named bundle to a file, or with an
// empty bundle imports one from a file or links a bundle repository.
func newBundleFileScreen(screenEnv *env, bundle string, onDone func(string)) *bundleFileScreen {
	dir := screenEnv.target.ProjectRoot
	if screenEnv.target.Scope == agent.ScopeGlobal || dir == "" {
		dir = screenEnv.app.Home
	}
	path, prompt, placeholder := "", "file: ", filepath.Join(dir, "my-bundle.bundle.yaml")
	if bundle != "" {
		path = filepath.Join(dir, bundle+".bundle.yaml")
	} else {
		prompt, placeholder = "file or bundle repository: ", "my-org/my-bundle or "+placeholder
	}
	pathInput := formInput(prompt, path, placeholder)
	pathInput.Width = 70
	inputs := []textinput.Model{pathInput}
	if bundle == "" {
		inputs = append(inputs,
			formInput("name (optional): ", "", "keep the name in the file"),
			formInput("ref (optional): ", "", "branch or tag of a bundle repository"))
	}
	return &bundleFileScreen{env: screenEnv, bundle: bundle, form: form{inputs: inputs}, spin: newSpinner(), onDone: onDone}
}

func (s *bundleFileScreen) Init() tea.Cmd { return s.form.Focus() }
func (s *bundleFileScreen) Title() string {
	if s.bundle != "" {
		return "Export " + s.bundle
	}
	return "Import bundle"
}
func (s *bundleFileScreen) Help() string {
	switch {
	case s.loading:
		return ""
	case s.bundle != "":
		return "enter export"
	}
	return "tab next field • enter import"
}

func (s *bundleFileScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case bundleRepoMsg:
		return s.repoLoaded(msg)
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok || s.loading {
		if ok && key.String() == "esc" {
			s.left = true
			return pop
		}
		return nil
	}
	switch key.String() {
	case "esc":
		return pop
	case "enter":
		return s.submit()
	}
	return s.form.Update(key)
}

// repoLoaded links the bundle of a bundle repository read for import, or
// lets the user pick among its bundles when it has several.
func (s *bundleFileScreen) repoLoaded(msg bundleRepoMsg) tea.Cmd {
	s.loading = false
	if s.left {
		return nil
	}
	if msg.err != nil {
		s.form.err = msg.err
		return nil
	}
	repo, name := msg.repo, s.form.value(1)
	if msg.pick == "" && len(repo.File.Bundles) > 1 {
		return replace(newBundleRepoPicker(s.env, repo, name, s.onDone))
	}
	fileBundle, err := repo.Bundle(msg.pick)
	if err != nil {
		s.form.err = err
		return nil
	}
	done, err := linkBundles(s.env, repo, []config.Bundle{fileBundle}, name, "enter another name")
	if err != nil {
		s.form.err = err
		return nil
	}
	s.onDone(done)
	return pop
}

// submit exports the bundle to the file entered, or imports the file or
// bundle repository entered.
func (s *bundleFileScreen) submit() tea.Cmd {
	path := s.form.value(0)
	if path == "" {
		s.form.err = errors.New("enter a file name")
		return nil
	}
	if s.bundle == "" {
		if fileInfo, err := os.Stat(path); err != nil || fileInfo.IsDir() {
			return s.importRepo(path)
		}
	}
	var message string
	var err error
	if s.bundle != "" {
		message, err = s.export(path)
	} else {
		message, err = s.importFile(path, s.form.value(1))
	}
	if err != nil {
		s.form.err = err
		return nil
	}
	s.onDone(message)
	return pop
}

// importRepo links the bundle repository sourceURL (or one of its bundles, as
// repo#bundle), or reports that sourceURL is neither a file nor a source.
func (s *bundleFileScreen) importRepo(sourceURL string) tea.Cmd {
	if err := app.CheckImportPath(sourceURL); err != nil {
		s.form.err = err
		return nil
	}
	repo, pick := app.SplitBundleSource(sourceURL)
	if _, err := source.Normalize(repo); err != nil {
		s.form.err = fmt.Errorf("%s is neither a file nor a bundle repository", sourceURL)
		return nil
	}
	s.loading, s.form.err = true, nil
	screenEnv, ref := s.env, s.form.value(2)
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		bundleRepo, err := screenEnv.app.ReadBundleRepo(screenEnv.ctx, repo, ref, true)
		return bundleRepoMsg{repo: bundleRepo, pick: pick, err: err}
	}))
}

// linkBundles saves bundles linked to the bundles chosen of repo, the only one
// named name if it is set, unless a bundle has the name of one of them (then
// the error ends with hint), and describes what it did.
func linkBundles(screenEnv *env, repo *app.BundleRepo, chosen []config.Bundle, name, hint string) (string, error) {
	if len(chosen) > 1 && name != "" {
		return "", errors.New("a name only applies to a single bundle: choose one, or leave the name empty")
	}
	linked := make([]config.Bundle, len(chosen))
	for i, fileBundle := range chosen {
		linkedBundle, err := repo.Link(fileBundle, name)
		if err != nil {
			return "", err
		}
		linked[i] = linkedBundle
	}
	err := commit(screenEnv, func(appConfig *config.Config) error {
		for _, bundle := range linked {
			if _, exists := appConfig.Bundle(bundle.Name); exists {
				return fmt.Errorf("%w: %s; %s", config.ErrBundleExists, bundle.Name, hint)
			}
			if err := appConfig.PutBundle(bundle); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(chosen) == 1 {
		return fmt.Sprintf("imported %s from %s (%s)", linked[0].Name, app.LinkedFrom(linked[0]), plural(len(chosen[0].Skills), "skill", "skills")), nil
	}
	names := make([]string, len(linked))
	for i, bundle := range linked {
		names[i] = bundle.Name
	}
	return "imported " + strings.Join(names, ", ") + " from " + repo.Name(), nil
}

// ---- pick bundles of a bundle repository ----

type bundleRepoPicker struct {
	env    *env
	repo   *app.BundleRepo
	name   string // name for a single bundle, if any
	list   *pickList
	onDone func(msg string)
	err    error
}

// newBundleRepoPicker links the bundles of repo that the user picks, named name
// if there is one, and reports the result with onDone.
func newBundleRepoPicker(screenEnv *env, repo *app.BundleRepo, name string, onDone func(string)) *bundleRepoPicker {
	items := make([]pickItem, len(repo.File.Bundles))
	for i, bundle := range repo.File.Bundles {
		items[i] = pickItem{Title: bundle.Name, Desc: bundleDescription(bundle), Value: bundle}
		if _, exists := screenEnv.app.Config.Bundle(bundle.Name); exists && name == "" {
			items[i].Badge = "name taken"
		}
	}
	return &bundleRepoPicker{env: screenEnv, repo: repo, name: name, list: newPickList(items, true), onDone: onDone}
}

func (s *bundleRepoPicker) Init() tea.Cmd { return nil }
func (s *bundleRepoPicker) Title() string { return "Import from " + s.repo.Name() }
func (s *bundleRepoPicker) Help() string {
	return "space select • a all • enter import selected (or the current one) • / filter"
}

func (s *bundleRepoPicker) Update(msg tea.Msg) tea.Cmd {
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
		return s.link()
	}
	return nil
}

// link links the checked bundles, or the one under the cursor when none is
// checked.
func (s *bundleRepoPicker) link() tea.Cmd {
	var chosen []config.Bundle
	for _, item := range s.list.Checked() {
		chosen = append(chosen, item.Value.(config.Bundle))
	}
	if len(chosen) == 0 {
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		chosen = []config.Bundle{item.Value.(config.Bundle)}
	}
	msg, err := linkBundles(s.env, s.repo, chosen, s.name, "rename it first, or link this bundle alone under another name")
	if err != nil {
		s.err = err
		return nil
	}
	s.onDone(msg)
	return pop
}

func (s *bundleRepoPicker) View() string {
	view := s.repo.Name() + " defines " + plural(len(s.repo.File.Bundles), "bundle", "bundles") + ". Which should be linked?\n\n" +
		s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	if s.err != nil {
		view += "\n" + errStyle.Render(s.err.Error())
	}
	return view
}

// put saves the imported bundle, unless a bundle has its name.
func (s *bundleFileScreen) put(bundle config.Bundle) error {
	return commit(s.env, func(appConfig *config.Config) error {
		if _, exists := appConfig.Bundle(bundle.Name); exists {
			return fmt.Errorf("%w: %s; enter another name", config.ErrBundleExists, bundle.Name)
		}
		return appConfig.PutBundle(bundle)
	})
}

func (s *bundleFileScreen) export(path string) (string, error) {
	bundle, ok := s.env.app.Config.Bundle(s.bundle)
	if !ok {
		return "", fmt.Errorf("%w: %s", config.ErrBundleNotFound, s.bundle)
	}
	data, err := config.MarshalBundle(bundle)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return "exported " + bundle.Name + " to " + path, nil
}

func (s *bundleFileScreen) importFile(path, name string) (string, error) {
	if s.form.value(2) != "" {
		return "", errors.New("a ref only applies to bundle repositories")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	bundle, err := config.ParseBundle(data)
	if err != nil {
		return "", err
	}
	if name != "" {
		bundle.Name = name
	}
	if err := s.put(bundle); err != nil {
		return "", err
	}
	if bundle.Linked() {
		return "imported " + bundle.Name + " from " + app.LinkedFrom(bundle), nil
	}
	return fmt.Sprintf("imported %s (%s)", bundle.Name, plural(len(bundle.Skills), "skill", "skills")), nil
}

func (s *bundleFileScreen) View() string {
	if s.bundle != "" {
		return s.form.View("Write " + s.bundle + " to a file to share it. Import it with i on the bundles screen or\n`faehigkeiten bundle import`. Skills from local directories only work where they exist.")
	}
	if s.loading {
		return spinLine(s.spin, "reading the bundle file of "+s.form.value(0))
	}
	return s.form.View("Import a bundle exported with x on the bundles screen or `faehigkeiten bundle export`, or link\n" +
		"a bundle repository: a git repository or directory with a " + strings.Join(config.BundleFileNames, ", ") + "\n" +
		"file listing its skills. Linked bundles follow the repository whenever they are opened. If the\n" +
		"file defines several bundles, pick them next, or name one as repo#bundle.")
}

// ---- one bundle ----

type bundleLoadedMsg struct {
	bundle config.Bundle
	items  []app.BundleItem
	err    error
}

type bundleScreen struct {
	env     *env
	name    string
	bundle  config.Bundle
	items   []app.BundleItem
	list    *pickList
	spin    spinner.Model
	loading bool
	msg     string
	msgErr  bool
	err     error
}

func newBundleScreen(screenEnv *env, name string) *bundleScreen {
	list := newPickList(nil, false)
	list.emptyMsg = "no skills yet — press b on skills of a repository, search results, favourites or installed skills"
	return &bundleScreen{env: screenEnv, name: name, list: list, spin: newSpinner()}
}

func (s *bundleScreen) Title() string { return s.name }
func (s *bundleScreen) Help() string {
	if s.loading {
		return ""
	}
	switch {
	case s.bundle.Linked():
		return "enter install • p preview • l license • / filter • r refresh"
	case s.bundle.Inherits():
		return "enter install • p preview • d remove, exclude or include • l license • / filter • r refresh"
	}
	return "enter install • p preview • d remove from bundle • l license • / filter • r refresh"
}

func (s *bundleScreen) Init() tea.Cmd { return s.load(false) }

func (s *bundleScreen) load(refresh bool) tea.Cmd {
	bundle, ok := s.env.app.Config.Bundle(s.name)
	if !ok {
		s.err = fmt.Errorf("%w: %s", config.ErrBundleNotFound, s.name)
		return nil
	}
	s.bundle, s.loading, s.err = bundle, true, nil
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		loaded, err := screenEnv.app.LoadBundle(screenEnv.ctx, bundle, refresh)
		return bundleLoadedMsg{bundle: loaded.Bundle, items: loaded.Items, err: err}
	}))
}

func (s *bundleScreen) setItems() {
	if s.bundle.Linked() {
		s.list.emptyMsg = "the bundle file of " + app.LinkedFrom(s.bundle) + " lists no skills"
	}
	items := make([]pickItem, 0, len(s.items))
	for i, item := range s.items {
		items = append(items, bundleItemRow(i, item))
	}
	s.list.SetItems(items)
}

// bundleItemRow is the list row of item, the item at index of a bundle.
func bundleItemRow(index int, item app.BundleItem) pickItem {
	row := pickItem{Title: item.Entry.Name, Badge: bundleBadge(item.Entry), Value: index}
	description := source.DisplayName(item.Entry.URL)
	if item.Entry.Path != "." {
		description += " • " + item.Entry.Path
	}
	if item.From != "" {
		description += " • from " + item.From
	}
	if item.Excluded {
		row.Disabled, row.Badge, row.Desc = true, "excluded", description
		return row
	}
	if item.Err != nil {
		row.Disabled, row.Badge, row.Desc = true, "error", item.Err.Error()
		return row
	}
	if item.Entry.Version == "" {
		row.Badge = "latest: " + versionBadge(item.Skill.Version)
	}
	row.Desc = withLicense(description, item.Skill.License.Label())
	return row
}

// loaded returns the items whose skill was found in its source.
func (s *bundleScreen) loaded() []app.BundleItem {
	var out []app.BundleItem
	for _, item := range s.items {
		if item.Err == nil && !item.Excluded {
			out = append(out, item)
		}
	}
	return out
}

// installable counts the items that are not excluded.
func (s *bundleScreen) installable() int {
	count := 0
	for _, item := range s.items {
		if !item.Excluded {
			count++
		}
	}
	return count
}

// toggleExclude excludes the inherited item from the bundle, or includes it
// again if it is excluded.
func (s *bundleScreen) toggleExclude(item app.BundleItem) tea.Cmd {
	var all []config.BundleSkill
	for _, other := range s.items {
		if other.From != "" {
			all = append(all, other.Entry)
		}
	}
	excludes := slices.Clone(s.bundle.Exclude)
	msg := "included " + item.Entry.Name + " again"
	if item.Excluded {
		excludes = slices.DeleteFunc(excludes, func(exclude config.BundleExclude) bool { return exclude.Matches(item.Entry) })
	} else {
		excludes = append(excludes, config.ExcludeFor(item.Entry, all))
		msg = "excluded " + item.Entry.Name + " (from " + item.From + ")"
	}
	if err := commit(s.env, func(appConfig *config.Config) error { return appConfig.SetBundleExclude(s.name, excludes) }); err != nil {
		s.notify("", err)
		return nil
	}
	s.notify(msg, nil)
	return s.load(false)
}

func (s *bundleScreen) notify(msg string, err error) {
	s.msg, s.msgErr = msg, err != nil
	if err != nil {
		s.msg = err.Error()
	}
}

func (s *bundleScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case bundleLoadedMsg:
		s.loading, s.bundle, s.items, s.err = false, msg.bundle, msg.items, msg.err
		s.setItems()
		return nil
	case tea.KeyMsg:
		return s.key(msg)
	}
	return nil
}

// key handles a key press: keys for the whole bundle first, then keys for
// the item under the cursor.
func (s *bundleScreen) key(key tea.KeyMsg) tea.Cmd {
	if s.loading {
		if key.String() == "esc" {
			return pop
		}
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return pop
	case "r":
		s.notify("", nil)
		return s.load(true)
	case "enter", "i":
		return s.install()
	}
	row, ok := s.list.Current()
	if !ok {
		return nil
	}
	return s.itemKey(key, row.Value.(int))
}

// install opens the install wizard for the skills of the bundle that could be
// loaded.
func (s *bundleScreen) install() tea.Cmd {
	loaded := s.loaded()
	if len(loaded) == 0 {
		s.notify("", errors.New("no skill of this bundle could be loaded"))
		return nil
	}
	if leftOut := s.installable() - len(loaded); leftOut > 0 {
		// Shown as a warning when the wizard closes.
		s.msg, s.msgErr = fmt.Sprintf("left out %s that could not be loaded", plural(leftOut, "skill", "skills")), true
	}
	return push(newBundleWizard(s.env, s.bundle, loaded))
}

// itemKey handles a key for the item at index of s.items.
func (s *bundleScreen) itemKey(key tea.KeyMsg, index int) tea.Cmd {
	item := s.items[index]
	usable := item.Err == nil && !item.Excluded
	switch key.String() {
	case "d":
		return s.remove(item, index)
	case "l":
		if usable {
			return push(licenseOfSkill(s.env, item.Checkout, item.Skill))
		}
	case "p":
		if usable {
			// At the version the bundle installs, or a pin it keeps.
			return push(previewOfSkill(s.env, item.Checkout, item.Skill, item.Selector(), nil))
		}
	}
	return nil
}

// remove removes item, the item at index of s.items, from the bundle, or
// excludes or includes it again when it is inherited.
func (s *bundleScreen) remove(item app.BundleItem, index int) tea.Cmd {
	if s.bundle.Linked() {
		s.notify("", config.LinkedError(s.bundle))
		return nil
	}
	if item.From != "" || item.Excluded {
		return s.toggleExclude(item)
	}
	err := commit(s.env, func(appConfig *config.Config) error {
		appConfig.RemoveFromBundle(s.name, item.Entry.URL, item.Entry.Path)
		return nil
	})
	if err != nil {
		s.notify("", err)
		return nil
	}
	s.notify("removed "+item.Entry.Name+" from "+s.name, nil)
	if s.bundle.Inherits() {
		// An inherited skill it replaced comes back.
		return s.load(false)
	}
	s.items = slices.Delete(s.items, index, index+1)
	s.bundle, _ = s.env.app.Config.Bundle(s.name)
	s.setItems()
	return nil
}

func (s *bundleScreen) View() string {
	if s.err != nil {
		return errStyle.Render(s.err.Error())
	}
	if s.loading {
		return spinLine(s.spin, "fetching the skills of "+s.name)
	}
	head := plural(s.installable(), "skill", "skills")
	if s.bundle.Linked() {
		head += " from " + app.LinkedFrom(s.bundle)
	}
	if s.bundle.Inherits() {
		head += " • extends " + refsText(s.bundle.Extends)
	}
	if s.bundle.Description != "" {
		head = s.bundle.Description + " • " + head
	}
	view := subtleStyle.Render(head) + "\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	switch {
	case s.msg == "":
	case s.msgErr:
		view += "\n" + warnStyle.Render(s.msg)
	default:
		view += "\n" + okStyle.Render(s.msg)
	}
	return view
}
