package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ---- skills of one repository ----

type skillsLoadedMsg struct {
	checkout *source.Checkout
	skills   []skill.Skill
	// invalid are the skills whose SKILL.md could not be parsed.
	invalid []skill.Invalid
	err     error
}

type skillsScreen struct {
	env            *env
	name           string
	sourceURL, ref string
	focus          string
	loading        bool
	spin           spinner.Model
	list           *pickList
	checkout       *source.Checkout
	// invalid are the skills of the source skipped because their SKILL.md
	// could not be parsed.
	invalid []skill.Invalid
	msg     string
	err     error
}

// newSkillsScreen lists the skills of a source; focus optionally names a
// skill (by name or path) to put the cursor on.
func newSkillsScreen(screenEnv *env, name, sourceURL, ref, focus string) *skillsScreen {
	list := newPickList(nil, true)
	list.emptyMsg = "no SKILL.md found in this repository"
	return &skillsScreen{env: screenEnv, name: name, sourceURL: sourceURL, ref: ref, focus: focus, spin: newSpinner(), list: list}
}

func (s *skillsScreen) Title() string { return s.name }
func (s *skillsScreen) Help() string {
	if s.loading {
		return ""
	}
	return "space select • a all • enter install • p preview • v versions • l license • f favourite • F favourites only • b add to bundle • / filter • r refresh"
}

func (s *skillsScreen) Init() tea.Cmd { return s.load(false) }

func (s *skillsScreen) load(refresh bool) tea.Cmd {
	s.loading, s.err = true, nil
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		loaded, err := screenEnv.app.Load(screenEnv.ctx, s.sourceURL, s.ref, refresh)
		return skillsLoadedMsg{checkout: loaded.Checkout, skills: loaded.Skills, invalid: loaded.Invalid, err: err}
	}))
}

func (s *skillsScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading, msg)
	case skillsLoadedMsg:
		s.loaded(msg)
		return nil
	case tea.KeyMsg:
		return s.handleKey(msg)
	}
	return nil
}

// loaded lists the loaded skills and puts the cursor on the focused one.
func (s *skillsScreen) loaded(msg skillsLoadedMsg) {
	s.loading = false
	if msg.err != nil {
		s.err = msg.err
		return
	}
	s.checkout, s.invalid = msg.checkout, msg.invalid
	items := make([]pickItem, 0, len(msg.skills))
	for _, found := range msg.skills {
		items = append(items, pickItem{
			Title:   found.Name,
			Desc:    withLicense(found.Description, found.License.Label()),
			Badge:   versionBadge(found.Version),
			Starred: s.env.app.Config.IsFavourite(s.checkout.URL, found.Path),
			Value:   found,
		})
	}
	s.list.SetItems(items)
	if s.focus == "" {
		return
	}
	s.list.Focus(func(item pickItem) bool {
		listed := item.Value.(skill.Skill)
		return strings.EqualFold(listed.Name, s.focus) || listed.Path == s.focus
	})
}

func (s *skillsScreen) handleKey(key tea.KeyMsg) tea.Cmd {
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
		return s.load(true)
	case "f":
		s.toggleFavourite()
	case "F":
		s.list.SetFavouritesOnly(!s.list.FavouritesOnly())
	case "b":
		return s.addToBundle()
	case "v":
		if current, ok := s.currentSkill(); ok {
			return push(newVersionsScreen(s.env, s.checkout, s.ref, current))
		}
	case "l":
		if current, ok := s.currentSkill(); ok {
			return push(licenseOfSkill(s.env, s.checkout, current))
		}
	case "p":
		if current, ok := s.currentSkill(); ok {
			return push(previewOfSkill(s.env, s.checkout, current, app.Selector{}, installLatest(s.env)))
		}
	case "enter":
		return s.install()
	}
	return nil
}

// currentSkill returns the skill under the cursor, once the checkout is loaded.
func (s *skillsScreen) currentSkill() (skill.Skill, bool) {
	item, ok := s.list.Current()
	if !ok || s.checkout == nil {
		return skill.Skill{}, false
	}
	return item.Value.(skill.Skill), true
}

// toggleFavourite marks or unmarks the skill under the cursor as a favourite.
func (s *skillsScreen) toggleFavourite() {
	item, ok := s.list.Current()
	if !ok || s.checkout == nil {
		return
	}
	current := item.Value.(skill.Skill)
	notice, err := toggleStar(s.env, s.list, item, config.Favourite{Name: current.Name, URL: s.checkout.URL, Ref: s.ref, Path: current.Path})
	if err != nil {
		notice = err.Error()
	}
	s.msg = notice
}

// addToBundle opens the bundle picker for the picked skills.
func (s *skillsScreen) addToBundle() tea.Cmd {
	picked := s.pickedSkills()
	if len(picked) == 0 || s.checkout == nil {
		return nil
	}
	skills := make([]config.BundleSkill, len(picked))
	for i, pickedSkill := range picked {
		skills[i] = app.NewBundleSkill(s.checkout, s.ref, pickedSkill, "")
	}
	return push(newBundlePicker(s.env, skills, func(notice string) { s.msg = notice }))
}

// install opens the install wizard for the picked skills.
func (s *skillsScreen) install() tea.Cmd {
	if s.checkout == nil {
		return nil
	}
	if picked := s.pickedSkills(); len(picked) > 0 {
		return push(newWizard(s.env, s.checkout, picked))
	}
	return nil
}

// pickedSkills returns the checked skills, or the one under the cursor when
// none are checked.
func (s *skillsScreen) pickedSkills() []skill.Skill {
	var picked []skill.Skill
	for _, item := range s.list.Checked() {
		picked = append(picked, item.Value.(skill.Skill))
	}
	if len(picked) > 0 {
		return picked
	}
	if item, ok := s.list.Current(); ok {
		picked = []skill.Skill{item.Value.(skill.Skill)}
	}
	return picked
}

// withLicense appends a license label to a list item description.
func withLicense(description, label string) string {
	switch {
	case label == "":
		return description
	case description == "":
		return label
	}
	return description + " • " + label
}

func versionBadge(version string) string {
	if version == "" {
		return "no version"
	}
	return "v" + strings.TrimPrefix(version, "v")
}

func (s *skillsScreen) View() string {
	if s.loading {
		return spinLine(s.spin, "fetching "+s.sourceURL)
	}
	if s.err != nil {
		return errStyle.Render("Could not load repository: "+s.err.Error()) + "\n\n" + subtleStyle.Render("press r to retry")
	}
	head := subtleStyle.Render(fmt.Sprintf("%s @ %s • %d skills", s.checkout.URL, checkoutLabel(s.checkout), len(s.list.items)))
	listHeight := s.env.bodyHeight() - 2
	if len(s.invalid) > 0 {
		note := warnStyle.Width(s.env.bodyWidth()).Render(skippedNote(s.invalid))
		head += "\n" + note
		listHeight -= lipgloss.Height(note)
	}
	if s.msg == "" {
		return head + "\n\n" + s.list.View(s.env.bodyWidth(), listHeight)
	}
	return head + "\n\n" + s.list.View(s.env.bodyWidth(), listHeight-1) + "\n" + warnStyle.Render(s.msg)
}

// skippedNote tells that the skills in invalid, at least one, are skipped
// because their SKILL.md could not be parsed: the first one and how many more.
func skippedNote(invalid []skill.Invalid) string {
	note := "skipping " + invalid[0].String()
	if len(invalid) > 1 {
		note += fmt.Sprintf(" (and %d more)", len(invalid)-1)
	}
	return note
}

func checkoutLabel(checkout *source.Checkout) string {
	if checkout.Commit == "" {
		return "local"
	}
	ref := checkout.Ref
	if ref == "" {
		ref = "HEAD"
	}
	return ref + " " + source.ShortCommit(checkout.Commit)
}

// ---- versions of one skill ----

type (
	versionsLoadedMsg struct {
		versions []source.Version
		err      error
	}
	latestLoadedMsg struct {
		checkout *source.Checkout
		skill    skill.Skill
		err      error
	}
)

type versionsScreen struct {
	env      *env
	checkout *source.Checkout
	ref      string // the ref the skills screen was opened with, "" for the default branch
	skill    skill.Skill
	busy     string
	spin     spinner.Model
	list     *pickList
	msg      string
	err      error
}

// newVersionsScreen lists the versions in the history of a skill's SKILL.md
// in the checkout and installs the chosen one: the current version
// unpinned, older ones pinned.
func newVersionsScreen(screenEnv *env, checkout *source.Checkout, ref string, versioned skill.Skill) *versionsScreen {
	list := newPickList(nil, false)
	return &versionsScreen{env: screenEnv, checkout: checkout, ref: ref, skill: versioned, spin: newSpinner(), list: list}
}

func (s *versionsScreen) Title() string { return s.skill.Name + " versions" }
func (s *versionsScreen) Help() string {
	if s.busy != "" {
		return ""
	}
	return "enter install • p preview • b add to bundle • / filter"
}

func (s *versionsScreen) Init() tea.Cmd {
	s.busy = "reading history"
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		versions, err := screenEnv.app.Versions(screenEnv.ctx, s.checkout.URL, s.checkout.Ref, s.skill.Path, true)
		return versionsLoadedMsg{versions, err}
	}))
}

func (s *versionsScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.busy != "", msg)
	case versionsLoadedMsg:
		s.loaded(msg)
		return nil
	case latestLoadedMsg:
		s.busy = ""
		if msg.err != nil {
			s.err = msg.err
			return nil
		}
		return replace(s.latestWizard(msg.checkout, msg.skill))
	case tea.KeyMsg:
		return s.handleKey(msg)
	}
	return nil
}

// loaded lists the versions read from the history.
func (s *versionsScreen) loaded(msg versionsLoadedMsg) {
	s.busy, s.err = "", msg.err
	items := make([]pickItem, 0, len(msg.versions))
	for _, version := range msg.versions {
		item := pickItem{
			Title: versionBadge(version.Version),
			Desc:  source.ShortCommit(version.Commit) + " • " + version.Date.Format(time.DateOnly),
			Badge: "pinned",
			Value: version,
		}
		if version.Latest {
			item.Badge = "latest (unpinned)"
		}
		items = append(items, item)
	}
	s.list.SetItems(items)
}

func (s *versionsScreen) handleKey(key tea.KeyMsg) tea.Cmd {
	if s.busy != "" {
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
	case "b":
		if version, ok := s.currentVersion(); ok {
			return s.addToBundle(version)
		}
	case "p":
		if version, ok := s.currentVersion(); ok {
			return push(s.preview(version))
		}
	case "enter":
		if version, ok := s.currentVersion(); ok {
			return s.install(version)
		}
	}
	return nil
}

// currentVersion returns the version under the cursor.
func (s *versionsScreen) currentVersion() (source.Version, bool) {
	item, ok := s.list.Current()
	if !ok {
		return source.Version{}, false
	}
	return item.Value.(source.Version), true
}

// addToBundle opens the bundle picker for the skill at version.
func (s *versionsScreen) addToBundle(version source.Version) tea.Cmd {
	bundleVersion := version.Version
	if version.Latest {
		bundleVersion = app.Latest // installs the newest version, unpinned
	}
	// The ref the skills screen stores too, so adding the skill from
	// either screen gives the same entry.
	bundleSkill := app.NewBundleSkill(s.checkout, s.ref, s.skill, bundleVersion)
	return push(newBundlePicker(s.env, []config.BundleSkill{bundleSkill}, func(notice string) { s.msg = notice }))
}

// install opens the install wizard for the skill at version: older versions
// pinned, the latest one from its newest commit.
func (s *versionsScreen) install(version source.Version) tea.Cmd {
	if !version.Latest {
		wizard := newWizard(s.env, s.checkout, []skill.Skill{s.skill})
		// The commit is known, so the install needs no second walk.
		wizard.setSelection(app.Selector{Version: version.Version, Commit: version.Commit})
		return replace(wizard)
	}
	// The skills screen may show an older checkout than the history,
	// even with the same version, so install the newest commit.
	s.busy, s.err = "fetching "+versionBadge(version.Version), nil
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		latest, err := screenEnv.app.LoadCommit(screenEnv.ctx, s.checkout.URL, s.checkout.Ref, s.skill.Path, version.Commit)
		return latestLoadedMsg{latest.Checkout, latest.Skill, err}
	}))
}

// preview shows the skill as it is at version; installing it from there
// works like enter on version.
func (s *versionsScreen) preview(version source.Version) *previewScreen {
	screenEnv, checkout := s.env, s.checkout
	if !version.Latest {
		selector := app.Selector{Version: version.Version, Commit: version.Commit}
		return previewOfSkill(screenEnv, checkout, s.skill, selector, func(app.Preview) *wizardScreen {
			wizard := newWizard(screenEnv, checkout, []skill.Skill{s.skill})
			wizard.setSelection(selector)
			return wizard
		})
	}
	// As enter does, the newest commit, which the checkout may be older than.
	path := s.skill.Path
	return newPreviewScreen(screenEnv, s.skill.Name, noWarn(func() (app.Preview, error) {
		latest, err := screenEnv.app.LoadCommit(screenEnv.ctx, checkout.URL, checkout.Ref, path, version.Commit)
		if err != nil {
			return app.Preview{}, err
		}
		return app.NewPreview(latest.Checkout, latest.Skill)
	}), func(preview app.Preview) *wizardScreen { return s.latestWizard(preview.Checkout, preview.Skill) })
}

// latestWizard installs the latest version like the skills screen does, but
// replacing a pin instead of keeping it.
func (s *versionsScreen) latestWizard(checkout *source.Checkout, latest skill.Skill) *wizardScreen {
	wizard := newWizard(s.env, checkout, []skill.Skill{latest})
	wizard.setSelection(app.Selector{Version: app.Latest})
	return wizard
}

func (s *versionsScreen) View() string {
	if s.busy != "" {
		return spinLine(s.spin, s.busy)
	}
	var view strings.Builder
	view.WriteString(subtleStyle.Render("Older versions are installed pinned: they are not updated until you unpin them. The latest version removes a pin."))
	view.WriteString("\n\n")
	if s.err != nil {
		view.WriteString(errStyle.Render(s.err.Error()))
		return view.String()
	}
	view.WriteString(s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-3))
	if s.msg != "" {
		view.WriteString("\n" + okStyle.Render(s.msg))
	}
	return view.String()
}

// ---- search ----

type (
	// indexTickMsg polls the background indexer while it builds.
	indexTickMsg     struct{}
	remoteResultsMsg struct {
		query string
		hits  []registry.RemoteSkill
		err   error
	}
)

type searchScreen struct {
	env         *env
	input       textinput.Model
	list        *pickList
	spin        spinner.Model
	loading     bool
	index       *registry.Index
	indexStatus registry.IndexStatus
	indexErr    error // from the last index build; err is for remote search
	polling     bool
	remote      bool
	lastQuery   string
	msg         string // result of the last action
	err         error
}

func newSearchScreen(screenEnv *env) *searchScreen {
	input := newInput()
	input.Prompt = "search: "
	input.Placeholder = "e.g. pdf, golang testing, terraform"
	input.Width = 50
	list := newPickList(nil, false)
	list.emptyMsg = "no matches"
	return &searchScreen{env: screenEnv, input: input, list: list, spin: newSpinner()}
}

func (s *searchScreen) Title() string { return "Search" }
func (s *searchScreen) Help() string {
	mode, favouriteKeys := "tab search skills.sh", "ctrl+f favourite • ctrl+o favourites only • ctrl+b add to bundle • "
	if s.remote {
		mode, favouriteKeys = "tab search known repositories", "" // skills.sh hits cannot be favourites or added to bundles
	}
	return "↑/↓ move • enter open • ctrl+p preview • ctrl+l license • " + favouriteKeys + mode + " • ctrl+r refresh index"
}

// Resume shows favourites marked or unmarked on a screen opened from here.
func (s *searchScreen) Resume() tea.Cmd {
	if !s.remote {
		s.refreshLocal()
	}
	return nil
}

func (s *searchScreen) Init() tea.Cmd {
	return tea.Batch(s.input.Focus(), s.loadIndex(false))
}

// loadIndex starts the background indexer and shows its results as they
// arrive.
func (s *searchScreen) loadIndex(refresh bool) tea.Cmd {
	s.env.app.Indexer().Start(s.env.ctx, refresh, nil)
	return s.syncIndex(true)
}

// syncIndex picks up the indexer's current state (always when force is set,
// otherwise only when it changed) and keeps one polling loop running while
// it builds.
func (s *searchScreen) syncIndex(force bool) tea.Cmd {
	index, status := s.env.app.Indexer().Snapshot()
	if !force && !status.Building && status.Gen != s.indexStatus.Gen && errors.Is(status.Err, context.Canceled) && s.env.ctx.Err() == nil {
		// Another caller cancelled the shared build (e.g. it left its
		// screen); finish it for this screen.
		s.env.app.Indexer().Start(s.env.ctx, false, nil)
		index, status = s.env.app.Indexer().Snapshot()
	}
	if force || status.Gen != s.indexStatus.Gen {
		s.showIndex(index, status)
	}
	s.indexStatus = status
	if !status.Building || s.polling {
		return nil
	}
	s.polling = true
	poll := tea.Tick(150*time.Millisecond, func(time.Time) tea.Msg { return routed{to: s, msg: indexTickMsg{}} })
	if s.loading {
		return poll // the spinner is already ticking
	}
	return tea.Batch(poll, s.spin.Tick)
}

// showIndex searches index, built as status says, from now on.
func (s *searchScreen) showIndex(index *registry.Index, status registry.IndexStatus) {
	s.index, s.indexErr = index, nil
	if status.Err != nil && !errors.Is(status.Err, context.Canceled) {
		s.indexErr = status.Err
	}
	if !s.remote {
		s.refreshLocal()
	}
}

func (s *searchScreen) searchRemote() tea.Cmd {
	query := strings.TrimSpace(s.input.Value())
	if query == "" {
		return nil
	}
	var spin tea.Cmd
	if !s.loading && !s.indexStatus.Building {
		spin = s.spin.Tick // otherwise the spinner is already ticking
	}
	s.lastQuery, s.loading, s.err = query, true, nil
	screenEnv := s.env
	return tea.Batch(spin, async(s, func() tea.Msg {
		hits, err := screenEnv.app.Remote.Search(screenEnv.ctx, query, 50)
		return remoteResultsMsg{query, hits, err}
	}))
}

func (s *searchScreen) refreshLocal() {
	if s.index == nil {
		return
	}
	hits := s.index.Search(s.input.Value())
	items := make([]pickItem, 0, min(len(hits), 200))
	for _, hit := range hits {
		if len(items) == 200 {
			break
		}
		favourite := s.env.app.Config.IsFavourite(hit.Repo.URL, hit.Path)
		if s.list.FavouritesOnly() && !favourite {
			continue // before the cap, so that no favourite is cut off
		}
		items = append(items, pickItem{
			Title:   hit.Name,
			Desc:    withLicense(hit.Repo.Name+" — "+hit.Description, hit.License),
			Badge:   versionBadge(hit.Version),
			Starred: favourite,
			Value:   hit,
		})
	}
	s.list.SetItems(items)
}

func (s *searchScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.loading || s.indexStatus.Building, msg)
	case indexTickMsg:
		s.polling = false
		return s.syncIndex(false)
	case remoteResultsMsg:
		s.remoteResults(msg)
		return nil
	case tea.KeyMsg:
		return s.handleKey(msg)
	}
	return nil
}

// remoteResults lists the hits of a skills.sh search, unless the screen has
// switched back to the known repositories.
func (s *searchScreen) remoteResults(msg remoteResultsMsg) {
	s.loading = false
	if !s.remote {
		return
	}
	if msg.err != nil {
		s.err = fmt.Errorf("skills.sh: %w", msg.err)
		s.list.SetItems(nil)
		return
	}
	items := make([]pickItem, 0, len(msg.hits))
	for _, hit := range msg.hits {
		items = append(items, pickItem{Title: hit.Name, Desc: hit.Source, Badge: fmt.Sprintf("%s installs", humanCount(hit.Installs)), Value: hit})
	}
	s.list.SetItems(items)
}

func (s *searchScreen) handleKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		return pop
	case "up", "down", "pgup", "pgdown":
		_, cmd := s.list.Update(key)
		return cmd
	case "tab":
		return s.toggleRemote()
	case "ctrl+l":
		return s.openLicense()
	case "ctrl+p":
		return s.openPreview()
	case "ctrl+f":
		s.toggleFavourite()
		return nil
	case "ctrl+b":
		return s.addToBundle()
	case "ctrl+o":
		if !s.remote {
			s.list.SetFavouritesOnly(!s.list.FavouritesOnly())
			s.refreshLocal()
		}
		return nil
	case "ctrl+r":
		if s.remote {
			return s.searchRemote()
		}
		return s.loadIndex(true)
	case "enter":
		return s.open()
	}
	var cmd tea.Cmd
	s.input, cmd = s.input.Update(key)
	if !s.remote {
		s.refreshLocal()
	}
	return cmd
}

// toggleRemote switches between searching the known repositories and
// skills.sh.
func (s *searchScreen) toggleRemote() tea.Cmd {
	s.remote = !s.remote
	s.err = nil
	s.list.SetItems(nil)
	if s.remote {
		s.list.SetFavouritesOnly(false) // skills.sh hits cannot be favourites
		s.lastQuery = ""
		return s.searchRemote()
	}
	s.refreshLocal()
	return nil
}

// openLicense shows the license of the hit under the cursor.
func (s *searchScreen) openLicense() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if license := licenseOfHit(s.env, item.Value); license != nil {
		return push(license)
	}
	return nil
}

// openPreview previews the hit under the cursor.
func (s *searchScreen) openPreview() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if preview := previewOfHit(s.env, item.Value); preview != nil {
		return push(preview)
	}
	return nil
}

// toggleFavourite marks or unmarks the hit under the cursor as a favourite;
// only hits of the known repositories can be favourites.
func (s *searchScreen) toggleFavourite() {
	item, ok := s.list.Current()
	if !ok {
		return
	}
	hit, ok := item.Value.(registry.Entry)
	if !ok {
		s.err = errors.New("open the skill to mark it as a favourite")
		return
	}
	_, s.err = toggleStar(s.env, s.list, item, config.Favourite{Name: hit.Name, URL: hit.Repo.URL, Ref: hit.Repo.Ref, Path: hit.Path})
}

// addToBundle opens the bundle picker for the hit under the cursor; only hits
// of the known repositories can be added.
func (s *searchScreen) addToBundle() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	hit, ok := item.Value.(registry.Entry)
	if !ok {
		s.err = errors.New("open the skill to add it to a bundle")
		return nil
	}
	s.err = nil
	bundleSkill := config.BundleSkill{Name: hit.Name, URL: hit.Repo.URL, Ref: hit.Repo.Ref, Path: hit.Path}
	return push(newBundlePicker(s.env, []config.BundleSkill{bundleSkill}, func(notice string) { s.msg = notice }))
}

// open searches skills.sh for a changed query, or opens the repository of the
// hit under the cursor.
func (s *searchScreen) open() tea.Cmd {
	if s.remote && strings.TrimSpace(s.input.Value()) != s.lastQuery {
		return s.searchRemote()
	}
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	switch hit := item.Value.(type) {
	case registry.Entry:
		return push(newSkillsScreen(s.env, hit.Repo.Name, hit.Repo.URL, hit.Repo.Ref, hit.Path))
	case registry.RemoteSkill:
		return push(newSkillsScreen(s.env, hit.Source, "https://github.com/"+hit.Source, "", hit.Name))
	}
	return nil
}

func (s *searchScreen) View() string {
	mode := "known repositories"
	if s.remote {
		mode = "skills.sh (press enter to search)"
	}
	view := s.input.View() + "\n" + subtleStyle.Render("searching "+mode) + "\n\n"
	switch {
	case s.loading:
		view += spinLine(s.spin, "searching") + "\n"
	case s.indexStatus.Building && s.indexStatus.Total > 0 && !s.remote:
		view += spinLine(s.spin, fmt.Sprintf("indexing repositories %d/%d", s.indexStatus.Done, s.indexStatus.Total)) + "\n"
	}
	switch {
	case s.err != nil:
		view += errStyle.Render(s.err.Error()) + "\n"
	case s.msg != "":
		view += okStyle.Render(s.msg) + "\n"
	}
	if s.indexErr != nil && !s.remote {
		view += errStyle.Render(s.indexErr.Error()) + "\n"
	}
	if s.index != nil && !s.remote && len(s.index.Errors) > 0 {
		view += warnStyle.Render(fmt.Sprintf("%d repositories could not be indexed", len(s.index.Errors))) + "\n"
	}
	return view + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-5)
}
