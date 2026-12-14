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
func addToBundle(e *env, name string, skills []config.BundleSkill) (string, error) {
	var added, updated int
	err := commit(e, func(cfg *config.Config) error {
		for _, s := range skills {
			switch ch, err := cfg.AddToBundle(name, s); {
			case err != nil:
				return err
			case ch == config.BundleAdded:
				added++
			case ch == config.BundleUpdated:
				updated++
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if len(skills) == 1 {
		switch n := skills[0].Name; {
		case added == 1:
			return "added " + n + " to " + name, nil
		case updated == 1:
			return "updated " + n + " in " + name, nil
		default:
			return n + " is already in " + name, nil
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

// bundleDesc describes a bundle in a list. The skills of linked bundles and
// of parents are not fetched for it.
func bundleDesc(b config.Bundle) string {
	desc := plural(len(b.Skills), "skill", "skills")
	if b.Linked() {
		desc = "from " + app.LinkedFrom(b)
	}
	if b.Inherits() {
		desc += " • extends " + refsText(b.Extends)
	}
	if b.Description != "" {
		desc += " • " + b.Description
	}
	return desc
}

// bundleBadge describes which version of s a bundle installs.
func bundleBadge(s config.BundleSkill) string {
	if s.Version == "" {
		return "latest"
	}
	return install.PinLabel(s.Version)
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
func newBundlePicker(e *env, skills []config.BundleSkill, onDone func(string)) *bundlePicker {
	bundles := e.app.Config.BundleList()
	config.SortBundles(bundles)
	items := []pickItem{{Title: "+ New bundle…", Desc: "Create a bundle with " + skillNames(skills), Value: newBundleItem{}}}
	for _, b := range bundles {
		if b.Linked() {
			continue // its skills come from its bundle file
		}
		it := pickItem{Title: b.Name, Desc: bundleDesc(b), Value: b.Name}
		if containsAll(b, skills) {
			it.Badge = "already in it"
		}
		items = append(items, it)
	}
	l := newPickList(items, false)
	if len(items) > 1 {
		l.Focus(func(it pickItem) bool { _, isNew := it.Value.(newBundleItem); return !isNew })
	}
	return &bundlePicker{env: e, skills: skills, list: l, onDone: onDone}
}

// refsText lists the parents of a bundle as the bundle form takes them.
func refsText(refs []config.BundleRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.String()
	}
	return strings.Join(names, ", ")
}

// parseRefs reads the parents of a bundle as the bundle form takes them, comma
// separated. A parent written as it was shown is kept as it was, with its ref.
func parseRefs(text string, old []config.BundleRef) ([]config.BundleRef, error) {
	var refs []config.BundleRef
	for _, f := range strings.Split(text, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if i := slices.IndexFunc(old, func(r config.BundleRef) bool { return r.String() == f }); i >= 0 {
			refs = append(refs, old[i])
			continue
		}
		r, err := config.ParseBundleRef(f)
		if err != nil {
			return nil, err
		}
		if !r.Local() {
			r.Source, r.Ref = splitRef(r.Source)
			if r.Source, err = source.Normalize(r.Source); err != nil {
				return nil, fmt.Errorf("%s: %w", f, err)
			}
		}
		refs = append(refs, r)
	}
	return refs, nil
}

// splitRef splits the branch or tag off src@ref, as refsText writes it. The
// @ of git@host:path is not one: what follows it has a colon, and a URL needs
// a path before its @ref. A directory that exists is never split.
func splitRef(src string) (string, string) {
	i := strings.LastIndex(src, "@")
	if i <= 0 || i == len(src)-1 || strings.Contains(src[i+1:], ":") {
		return src, ""
	}
	if fi, err := os.Stat(src); err == nil && fi.IsDir() {
		return src, ""
	}
	before := src[:i]
	if _, rest, ok := strings.Cut(before, "://"); ok && !strings.Contains(rest, "/") {
		return src, ""
	}
	return before, src[i+1:]
}

// skillNames lists the names of skills, or counts them when there are many.
func skillNames(skills []config.BundleSkill) string {
	if len(skills) > 3 {
		return plural(len(skills), "skill", "skills")
	}
	names := make([]string, len(skills))
	for i, s := range skills {
		names[i] = s.Name
	}
	return strings.Join(names, ", ")
}

// containsAll reports whether b holds every one of skills, as given.
func containsAll(b config.Bundle, skills []config.BundleSkill) bool {
	for _, s := range skills {
		if !slices.Contains(b.Skills, s) {
			return false
		}
	}
	return true
}

func (s *bundlePicker) newBundleForm() *bundleFormScreen {
	return newBundleForm(s.env, config.Bundle{}, func(cfg *config.Config, b config.Bundle) error {
		if _, ok := cfg.Bundle(b.Name); ok {
			return fmt.Errorf("%w: %s; pick it from the list instead", config.ErrBundleExists, b.Name)
		}
		return cfg.CreateBundle(b)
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
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if handled, cmd := s.list.Update(k); handled {
		return cmd
	}
	switch k.String() {
	case "esc":
		return pop
	case "enter":
		it, ok := s.list.Current()
		if !ok {
			return nil
		}
		name, ok := it.Value.(string)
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
	v := "Add " + accentStyle.Render(skillNames(s.skills)) + " to which bundle?\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	if s.err != nil {
		v += "\n" + errStyle.Render(s.err.Error())
	}
	return v
}

// ---- bundle name and description ----

type bundleFormScreen struct {
	env     *env
	form    form
	old     config.Bundle // the bundle edited, empty for a new one
	save    func(cfg *config.Config, b config.Bundle) error
	onSaved func(name string)
	spin    spinner.Model
	loading bool // reading the parents before saving
	left    bool // closed while loading: nothing is saved
}

// bundleCheckedMsg reports whether the parents of the bundle b could be read.
type bundleCheckedMsg struct {
	b   config.Bundle
	err error
}

// newBundleForm asks for the name, description and parents of a bundle,
// prefilled with those of old when one is edited (a linked bundle has no
// parents of its own), and saves them with save.
func newBundleForm(e *env, old config.Bundle, save func(*config.Config, config.Bundle) error, onSaved func(string)) *bundleFormScreen {
	n := formInput("name: ", old.Name, "e.g. go-starter")
	n.Width = 40
	d := formInput("description (optional): ", old.Description, "")
	inputs := []textinput.Model{n, d}
	if !old.Linked() {
		x := formInput("extends (optional): ", refsText(old.Extends), "e.g. base, my-org/bundles#go")
		x.Width = 60
		inputs = append(inputs, x)
	}
	return &bundleFormScreen{env: e, form: form{inputs: inputs}, old: old, save: save, onSaved: onSaved, spin: newSpinner()}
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
			s.form.err = fmt.Errorf("bundle %s: %w", msg.b.Name, msg.err)
			return nil
		}
		return s.commit(msg.b)
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok || s.loading {
		if ok && k.String() == "esc" {
			s.left = true
			return pop
		}
		return nil
	}
	switch k.String() {
	case "esc":
		return pop
	case "enter":
		b := config.Bundle{Name: s.form.value(0), Description: s.form.value(1)}
		if err := config.ValidateBundleName(b.Name); err != nil {
			s.form.err = err
			return nil
		}
		if len(s.form.inputs) > 2 {
			refs, err := parseRefs(s.form.value(2), s.old.Extends)
			if err != nil {
				s.form.err = err
				return nil
			}
			b.Extends = refs
		}
		if len(b.Extends) == 0 || slices.EqualFunc(b.Extends, s.old.Extends, config.BundleRef.Same) {
			return s.commit(b)
		}
		// New parents are read first, as the CLI does, so that a typo or
		// an unreachable repository is not saved. The configuration
		// checks them before that, on a copy that is not saved.
		cfg, err := config.Load()
		if err == nil {
			err = s.save(cfg, b)
		}
		if err != nil {
			s.form.err = err
			return nil
		}
		chk := s.old
		chk.Name, chk.Description, chk.Extends = b.Name, b.Description, b.Extends
		chk.Skills, chk.Exclude = slices.Clone(chk.Skills), slices.Clone(chk.Exclude)
		s.loading, s.form.err = true, nil
		e := s.env
		return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
			_, err := e.app.ExpandBundle(e.ctx, chk, true)
			return bundleCheckedMsg{b: b, err: err}
		}))
	}
	return s.form.Update(k)
}

// commit saves b and closes the form.
func (s *bundleFormScreen) commit(b config.Bundle) tea.Cmd {
	if err := commit(s.env, func(cfg *config.Config) error { return s.save(cfg, b) }); err != nil {
		s.form.err = err
		return nil
	}
	if s.onSaved != nil {
		s.onSaved(b.Name)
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

func newBundlesScreen(e *env) *bundlesScreen {
	l := newPickList(nil, false)
	l.emptyMsg = "no bundles yet — press n to create one, or b on skills to add them to one"
	s := &bundlesScreen{env: e, list: l}
	s.reload()
	return s
}

func (s *bundlesScreen) reload() {
	bundles := s.env.app.Config.BundleList()
	config.SortBundles(bundles)
	items := make([]pickItem, 0, len(bundles))
	for _, b := range bundles {
		items = append(items, pickItem{Title: b.Name, Desc: bundleDesc(b), Value: b})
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
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if s.confirm != "" {
		name := s.confirm
		s.confirm = ""
		if k.String() != "y" {
			return nil
		}
		err := commit(s.env, func(cfg *config.Config) error {
			cfg.DeleteBundle(name)
			return nil
		})
		s.notify("deleted "+name, err)
		s.reload()
		return nil
	}
	if handled, cmd := s.list.Update(k); handled {
		return cmd
	}
	switch k.String() {
	case "esc":
		return pop
	case "n":
		return push(newBundleForm(s.env, config.Bundle{}, func(cfg *config.Config, b config.Bundle) error {
			return cfg.CreateBundle(b)
		}, func(name string) { s.notify("created "+name, nil) }))
	case "i":
		return push(newBundleFileScreen(s.env, "", func(msg string) { s.notify(msg, nil) }))
	}
	it, ok := s.list.Current()
	if !ok {
		return nil
	}
	b := it.Value.(config.Bundle)
	switch k.String() {
	case "enter":
		return push(newBundleScreen(s.env, b.Name))
	case "e":
		return push(newBundleForm(s.env, b, func(cfg *config.Config, nb config.Bundle) error {
			if err := cfg.RenameBundle(b.Name, nb.Name); err != nil {
				return err
			}
			if !b.Linked() {
				if err := cfg.SetBundleExtends(nb.Name, nb.Extends); err != nil {
					return err
				}
			}
			return cfg.SetBundleDescription(nb.Name, nb.Description)
		}, func(name string) { s.notify("saved "+name, nil) }))
	case "d":
		s.confirm = b.Name
	case "x":
		return push(newBundleFileScreen(s.env, b.Name, func(msg string) { s.notify(msg, nil) }))
	}
	return nil
}

func (s *bundlesScreen) View() string {
	v := s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-1)
	switch {
	case s.confirm != "":
		q := "Delete bundle " + s.confirm + "? Installed skills stay installed."
		if ext := s.env.app.Config.Extenders(s.confirm); len(ext) > 0 {
			q += " " + strings.Join(ext, ", ") + " extend it."
		}
		v += "\n" + warnStyle.Render(q+" (y/n)")
	case s.msg == "":
	case s.msgErr:
		v += "\n" + errStyle.Render(s.msg)
	default:
		v += "\n" + okStyle.Render(s.msg)
	}
	return v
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
func newBundleFileScreen(e *env, bundle string, onDone func(string)) *bundleFileScreen {
	dir := e.target.ProjectRoot
	if e.target.Scope == agent.ScopeGlobal || dir == "" {
		dir = e.app.Home
	}
	path, prompt, placeholder := "", "file: ", filepath.Join(dir, "my-bundle.bundle.yaml")
	if bundle != "" {
		path = filepath.Join(dir, bundle+".bundle.yaml")
	} else {
		prompt, placeholder = "file or bundle repository: ", "my-org/my-bundle or "+placeholder
	}
	p := formInput(prompt, path, placeholder)
	p.Width = 70
	inputs := []textinput.Model{p}
	if bundle == "" {
		inputs = append(inputs,
			formInput("name (optional): ", "", "keep the name in the file"),
			formInput("ref (optional): ", "", "branch or tag of a bundle repository"))
	}
	return &bundleFileScreen{env: e, bundle: bundle, form: form{inputs: inputs}, spin: newSpinner(), onDone: onDone}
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
		s.loading = false
		if s.left {
			return nil
		}
		if msg.err != nil {
			s.form.err = msg.err
			return nil
		}
		r, name := msg.repo, s.form.value(1)
		if msg.pick == "" && len(r.File.Bundles) > 1 {
			return replace(newBundleRepoPicker(s.env, r, name, s.onDone))
		}
		fb, err := r.Bundle(msg.pick)
		if err == nil {
			var done string
			if done, err = linkBundles(s.env, r, []config.Bundle{fb}, name, "enter another name"); err == nil {
				s.onDone(done)
				return pop
			}
		}
		s.form.err = err
		return nil
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok || s.loading {
		if ok && k.String() == "esc" {
			s.left = true
			return pop
		}
		return nil
	}
	switch k.String() {
	case "esc":
		return pop
	case "enter":
		path := s.form.value(0)
		if path == "" {
			s.form.err = errors.New("enter a file name")
			return nil
		}
		if s.bundle == "" {
			if fi, err := os.Stat(path); err != nil || fi.IsDir() {
				return s.importRepo(path)
			}
		}
		var msg string
		var err error
		if s.bundle != "" {
			msg, err = s.export(path)
		} else {
			msg, err = s.importFile(path, s.form.value(1))
		}
		if err != nil {
			s.form.err = err
			return nil
		}
		s.onDone(msg)
		return pop
	}
	return s.form.Update(k)
}

// importRepo links the bundle repository src (or one of its bundles, as
// repo#bundle), or reports that src is neither a file nor a source.
func (s *bundleFileScreen) importRepo(src string) tea.Cmd {
	if err := app.CheckImportPath(src); err != nil {
		s.form.err = err
		return nil
	}
	repo, pick := app.SplitBundleSource(src)
	if _, err := source.Normalize(repo); err != nil {
		s.form.err = fmt.Errorf("%s is neither a file nor a bundle repository", src)
		return nil
	}
	s.loading, s.form.err = true, nil
	e, ref := s.env, s.form.value(2)
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		r, err := e.app.ReadBundleRepo(e.ctx, repo, ref, true)
		return bundleRepoMsg{repo: r, pick: pick, err: err}
	}))
}

// linkBundles saves bundles linked to the bundles chosen of r, the only one
// named name if it is set, unless a bundle has the name of one of them (then
// the error ends with hint), and describes what it did.
func linkBundles(e *env, r *app.BundleRepo, chosen []config.Bundle, name, hint string) (string, error) {
	if len(chosen) > 1 && name != "" {
		return "", errors.New("a name only applies to a single bundle: choose one, or leave the name empty")
	}
	linked := make([]config.Bundle, len(chosen))
	for i, fb := range chosen {
		b, err := r.Link(fb, name)
		if err != nil {
			return "", err
		}
		linked[i] = b
	}
	err := commit(e, func(cfg *config.Config) error {
		for _, b := range linked {
			if _, exists := cfg.Bundle(b.Name); exists {
				return fmt.Errorf("%w: %s; %s", config.ErrBundleExists, b.Name, hint)
			}
			if err := cfg.PutBundle(b); err != nil {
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
	for i, b := range linked {
		names[i] = b.Name
	}
	return "imported " + strings.Join(names, ", ") + " from " + r.Name(), nil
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

// newBundleRepoPicker links the bundles of r that the user picks, named name
// if there is one, and reports the result with onDone.
func newBundleRepoPicker(e *env, r *app.BundleRepo, name string, onDone func(string)) *bundleRepoPicker {
	items := make([]pickItem, len(r.File.Bundles))
	for i, b := range r.File.Bundles {
		items[i] = pickItem{Title: b.Name, Desc: bundleDesc(b), Value: b}
		if _, exists := e.app.Config.Bundle(b.Name); exists && name == "" {
			items[i].Badge = "name taken"
		}
	}
	return &bundleRepoPicker{env: e, repo: r, name: name, list: newPickList(items, true), onDone: onDone}
}

func (s *bundleRepoPicker) Init() tea.Cmd { return nil }
func (s *bundleRepoPicker) Title() string { return "Import from " + s.repo.Name() }
func (s *bundleRepoPicker) Help() string {
	return "space select • a all • enter import selected (or the current one) • / filter"
}

func (s *bundleRepoPicker) Update(msg tea.Msg) tea.Cmd {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return nil
	}
	if handled, cmd := s.list.Update(k); handled {
		return cmd
	}
	switch k.String() {
	case "esc":
		return pop
	case "enter":
		var chosen []config.Bundle
		for _, it := range s.list.Checked() {
			chosen = append(chosen, it.Value.(config.Bundle))
		}
		if len(chosen) == 0 {
			it, ok := s.list.Current()
			if !ok {
				return nil
			}
			chosen = []config.Bundle{it.Value.(config.Bundle)}
		}
		msg, err := linkBundles(s.env, s.repo, chosen, s.name, "rename it first, or link this bundle alone under another name")
		if err != nil {
			s.err = err
			return nil
		}
		s.onDone(msg)
		return pop
	}
	return nil
}

func (s *bundleRepoPicker) View() string {
	v := s.repo.Name() + " defines " + plural(len(s.repo.File.Bundles), "bundle", "bundles") + ". Which should be linked?\n\n" +
		s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	if s.err != nil {
		v += "\n" + errStyle.Render(s.err.Error())
	}
	return v
}

// put saves the imported bundle b, unless a bundle has its name.
func (s *bundleFileScreen) put(b config.Bundle) error {
	return commit(s.env, func(cfg *config.Config) error {
		if _, exists := cfg.Bundle(b.Name); exists {
			return fmt.Errorf("%w: %s; enter another name", config.ErrBundleExists, b.Name)
		}
		return cfg.PutBundle(b)
	})
}

func (s *bundleFileScreen) export(path string) (string, error) {
	b, ok := s.env.app.Config.Bundle(s.bundle)
	if !ok {
		return "", fmt.Errorf("%w: %s", config.ErrBundleNotFound, s.bundle)
	}
	data, err := config.MarshalBundle(b)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return "exported " + b.Name + " to " + path, nil
}

func (s *bundleFileScreen) importFile(path, name string) (string, error) {
	if s.form.value(2) != "" {
		return "", errors.New("a ref only applies to bundle repositories")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	b, err := config.ParseBundle(data)
	if err != nil {
		return "", err
	}
	if name != "" {
		b.Name = name
	}
	if err := s.put(b); err != nil {
		return "", err
	}
	if b.Linked() {
		return "imported " + b.Name + " from " + app.LinkedFrom(b), nil
	}
	return fmt.Sprintf("imported %s (%s)", b.Name, plural(len(b.Skills), "skill", "skills")), nil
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

func newBundleScreen(e *env, name string) *bundleScreen {
	l := newPickList(nil, false)
	l.emptyMsg = "no skills yet — press b on skills of a repository, search results, favourites or installed skills"
	return &bundleScreen{env: e, name: name, list: l, spin: newSpinner()}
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
	b, ok := s.env.app.Config.Bundle(s.name)
	if !ok {
		s.err = fmt.Errorf("%w: %s", config.ErrBundleNotFound, s.name)
		return nil
	}
	s.bundle, s.loading, s.err = b, true, nil
	e := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		b, items, err := e.app.LoadBundle(e.ctx, b, refresh)
		return bundleLoadedMsg{bundle: b, items: items, err: err}
	}))
}

func (s *bundleScreen) setItems() {
	if s.bundle.Linked() {
		s.list.emptyMsg = "the bundle file of " + app.LinkedFrom(s.bundle) + " lists no skills"
	}
	items := make([]pickItem, 0, len(s.items))
	for i, it := range s.items {
		row := pickItem{Title: it.Entry.Name, Badge: bundleBadge(it.Entry), Value: i}
		desc := source.DisplayName(it.Entry.URL)
		if it.Entry.Path != "." {
			desc += " • " + it.Entry.Path
		}
		if it.From != "" {
			desc += " • from " + it.From
		}
		if it.Excluded {
			row.Disabled, row.Badge, row.Desc = true, "excluded", desc
			items = append(items, row)
			continue
		}
		if it.Err != nil {
			row.Disabled, row.Badge, row.Desc = true, "error", it.Err.Error()
		} else {
			if it.Entry.Version == "" {
				row.Badge = "latest: " + versionBadge(it.Skill.Version)
			}
			row.Desc = withLicense(desc, it.Skill.License.Label())
		}
		items = append(items, row)
	}
	s.list.SetItems(items)
}

// loaded returns the items whose skill was found in its source.
func (s *bundleScreen) loaded() []app.BundleItem {
	var out []app.BundleItem
	for _, it := range s.items {
		if it.Err == nil && !it.Excluded {
			out = append(out, it)
		}
	}
	return out
}

// installable counts the items that are not excluded.
func (s *bundleScreen) installable() int {
	n := 0
	for _, it := range s.items {
		if !it.Excluded {
			n++
		}
	}
	return n
}

// toggleExclude excludes the inherited item it from the bundle, or includes it
// again if it is excluded.
func (s *bundleScreen) toggleExclude(it app.BundleItem) tea.Cmd {
	var all []config.BundleSkill
	for _, x := range s.items {
		if x.From != "" {
			all = append(all, x.Entry)
		}
	}
	ex := slices.Clone(s.bundle.Exclude)
	msg := "included " + it.Entry.Name + " again"
	if it.Excluded {
		ex = slices.DeleteFunc(ex, func(e config.BundleExclude) bool { return e.Matches(it.Entry) })
	} else {
		ex = append(ex, config.ExcludeFor(it.Entry, all))
		msg = "excluded " + it.Entry.Name + " (from " + it.From + ")"
	}
	if err := commit(s.env, func(cfg *config.Config) error { return cfg.SetBundleExclude(s.name, ex) }); err != nil {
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
		if s.loading {
			if msg.String() == "esc" {
				return pop
			}
			return nil
		}
		if handled, cmd := s.list.Update(msg); handled {
			return cmd
		}
		switch msg.String() {
		case "esc":
			return pop
		case "r":
			s.notify("", nil)
			return s.load(true)
		case "enter", "i":
			loaded := s.loaded()
			if len(loaded) == 0 {
				s.notify("", errors.New("no skill of this bundle could be loaded"))
				return nil
			}
			if n := s.installable() - len(loaded); n > 0 {
				// Shown as a warning when the wizard closes.
				s.msg, s.msgErr = fmt.Sprintf("left out %s that could not be loaded", plural(n, "skill", "skills")), true
			}
			return push(newBundleWizard(s.env, s.bundle, loaded))
		}
		cur, ok := s.list.Current()
		if !ok {
			return nil
		}
		it := s.items[cur.Value.(int)]
		switch msg.String() {
		case "d":
			if s.bundle.Linked() {
				s.notify("", config.LinkedError(s.bundle))
				return nil
			}
			if it.From != "" || it.Excluded {
				return s.toggleExclude(it)
			}
			err := commit(s.env, func(cfg *config.Config) error {
				cfg.RemoveFromBundle(s.name, it.Entry.URL, it.Entry.Path)
				return nil
			})
			if err != nil {
				s.notify("", err)
				return nil
			}
			s.notify("removed "+it.Entry.Name+" from "+s.name, nil)
			if s.bundle.Inherits() {
				// An inherited skill it replaced comes back.
				return s.load(false)
			}
			s.items = slices.Delete(s.items, cur.Value.(int), cur.Value.(int)+1)
			s.bundle, _ = s.env.app.Config.Bundle(s.name)
			s.setItems()
		case "l":
			if it.Err == nil && !it.Excluded {
				return push(licenseOfSkill(s.env, it.Checkout, it.Skill))
			}
		case "p":
			if it.Err == nil && !it.Excluded {
				// At the version the bundle installs, or a pin it keeps.
				return push(previewOfSkill(s.env, it.Checkout, it.Skill, it.Selector(), nil))
			}
		}
	}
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
	v := subtleStyle.Render(head) + "\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3)
	switch {
	case s.msg == "":
	case s.msgErr:
		v += "\n" + warnStyle.Render(s.msg)
	default:
		v += "\n" + okStyle.Render(s.msg)
	}
	return v
}
