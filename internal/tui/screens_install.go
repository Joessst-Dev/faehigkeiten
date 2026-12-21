package tui

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/update"
)

// ---- install wizard ----

type wizardStep int

const (
	stepTarget wizardStep = iota
	stepAgents
	stepTracking
	stepConfirm
	stepRunning
	stepDone
)

// trackingPolicy decides the tracking mode per skill when installing several.
type trackingPolicy struct {
	label, description string
	pick               func(skill.Skill) lock.Tracking
}

var policies = []trackingPolicy{
	{"Version, otherwise hash", "Track versioned skills by version and all others by content hash", func(candidate skill.Skill) lock.Tracking {
		if candidate.HasVersion() {
			return lock.TrackVersion
		}
		return lock.TrackHash
	}},
	{"Version, otherwise untracked", "Track versioned skills by version; skip update checks for the rest", install.DefaultTracking},
	{"Hash for all", "Track every skill by content hash", func(skill.Skill) lock.Tracking { return lock.TrackHash }},
	{"Untracked", "Never check these skills for updates", func(skill.Skill) lock.Tracking { return lock.TrackNone }},
}

type installResult struct {
	name  string
	entry lock.Entry
	// warning is a note on the installed skill, e.g. that its SKILL.md was
	// read leniently.
	warning string
	err     error
}

type installDoneMsg struct {
	results []installResult
	saveErr error
}

// wizardItem is a skill the wizard installs, from the checkout, with the
// version selector passed to app.Prepare.
type wizardItem struct {
	checkout *source.Checkout
	skill    skill.Skill
	selector app.Selector
}

type wizardScreen struct {
	env    *env
	items  []wizardItem
	step   wizardStep
	target install.Target
	agents *pickList
	track  *pickList
	spin   spinner.Model
	result installDoneMsg
	force  bool
	// heading says what is installed; bundle names the bundle it comes from.
	heading, bundle string
	// refreshHistory updates the cached history of each source before
	// looking up versions; the versions screen already did that.
	refreshHistory bool
	// pins maps the indexes of items that will be installed pinned to their
	// version. Pinned skills need no tracking mode.
	pins map[int]string
	err  error
}

// newWizard installs skills of the checkout.
func newWizard(screenEnv *env, checkout *source.Checkout, skills []skill.Skill) *wizardScreen {
	items := make([]wizardItem, len(skills))
	names := make([]string, len(skills))
	for i, chosen := range skills {
		items[i], names[i] = wizardItem{checkout: checkout, skill: chosen}, chosen.Name
	}
	heading := fmt.Sprintf("Installing %s from %s", accentStyle.Render(strings.Join(names, ", ")), source.DisplayName(checkout.URL))
	return newWizardFor(screenEnv, items, heading)
}

// newBundleWizard installs the skills of the bundle that could be loaded.
func newBundleWizard(screenEnv *env, bundle config.Bundle, loaded []app.BundleItem) *wizardScreen {
	items := make([]wizardItem, len(loaded))
	for i, item := range loaded {
		items[i] = wizardItem{checkout: item.Checkout, skill: item.Skill, selector: item.Selector()}
	}
	heading := fmt.Sprintf("Installing bundle %s (%s)", accentStyle.Render(bundle.Name), plural(len(items), "skill", "skills"))
	wizard := newWizardFor(screenEnv, items, heading)
	wizard.bundle, wizard.refreshHistory = bundle.Name, true
	return wizard
}

func newWizardFor(screenEnv *env, items []wizardItem, heading string) *wizardScreen {
	wizard := &wizardScreen{env: screenEnv, items: items, heading: heading, target: screenEnv.target, spin: newSpinner()}
	wizard.track = newPickList(wizard.trackingItems(), false)
	return wizard
}

// setSelection installs every skill with selector.
func (w *wizardScreen) setSelection(selector app.Selector) {
	for i := range w.items {
		w.items[i].selector = selector
	}
}

func (w *wizardScreen) trackingItems() []pickItem {
	if len(w.items) == 1 {
		only := w.items[0].skill
		return trackingOptions(only, func(tracking lock.Tracking) string { return trackingDescription(tracking, only) })
	}
	var items []pickItem
	for i, policy := range policies {
		items = append(items, pickItem{Title: policy.label, Desc: policy.description, Value: i})
	}
	return items
}

// trackingOptions lists the tracking modes available for candidate, described
// by description.
func trackingOptions(candidate skill.Skill, description func(lock.Tracking) string) []pickItem {
	var items []pickItem
	for _, tracking := range install.AvailableTracking(candidate) {
		items = append(items, pickItem{Title: trackingLabel(tracking), Desc: description(tracking), Value: tracking})
	}
	return items
}

func trackingLabel(tracking lock.Tracking) string {
	switch tracking {
	case lock.TrackVersion:
		return "Track version"
	case lock.TrackHash:
		return "Track content hash"
	}
	return "Untracked"
}

func trackingDescription(tracking lock.Tracking, tracked skill.Skill) string {
	switch tracking {
	case lock.TrackVersion:
		return "Updates are offered when the version in SKILL.md increases (now " + tracked.Version + ")"
	case lock.TrackHash:
		return "Stores a SHA-256 of the skill in the lockfile; updates are offered when upstream content changes"
	}
	return "No update checks for this skill"
}

func (w *wizardScreen) Title() string { return "Install" }

func (w *wizardScreen) Help() string {
	switch w.step {
	case stepAgents:
		return "space toggle • a all • enter continue"
	case stepTracking:
		return "↑/↓ move • enter continue"
	case stepConfirm:
		return "enter install"
	case stepDone:
		return "enter done"
	}
	return ""
}

func (w *wizardScreen) Init() tea.Cmd {
	return push(newTargetPicker(w.env, w.target.Scope, w.target.ProjectRoot, w.chooseTarget))
}

// chooseTarget installs into the target chosen in the target picker and moves
// on to the agents.
func (w *wizardScreen) chooseTarget(choice targetChoice) {
	target, err := w.env.app.Target(choice.scope, choice.root)
	if err != nil {
		w.err = err
		return
	}
	w.target = target
	// The lockfile is read again when installing, so changes made by
	// others in the meantime are kept.
	installer, err := w.env.app.Installer(target)
	if err != nil {
		w.err = err
		return
	}
	w.pins = w.pinsFor(installer)
	w.step = stepAgents
	w.agents = w.agentItems()
}

// Resume is called when the target picker closes; cancelling it cancels the wizard.
func (w *wizardScreen) Resume() tea.Cmd {
	if w.step == stepTarget {
		return pop
	}
	return nil
}

func (w *wizardScreen) agentItems() *pickList {
	preselected := w.env.app.DefaultAgents(w.target)
	var items []pickItem
	for _, candidate := range w.env.app.Agents.All() {
		dir, err := candidate.Dir(w.target.Scope, w.target.ProjectRoot, w.target.Home)
		if err != nil {
			continue
		}
		items = append(items, pickItem{Title: candidate.Name, Desc: dir, Checked: slices.Contains(preselected, candidate.ID), Value: candidate})
	}
	return newPickList(items, true)
}

func (w *wizardScreen) chosenAgents() []agent.Agent {
	var chosen []agent.Agent
	for _, item := range w.agents.Checked() {
		chosen = append(chosen, item.Value.(agent.Agent))
	}
	return chosen
}

// pinsFor lists the items that installing with installer pins.
func (w *wizardScreen) pinsFor(installer *install.Installer) map[int]string {
	pins := map[int]string{}
	for i, item := range w.items {
		if pin := app.PinFor(installer, item.checkout, item.skill, item.selector); pin.Pinned {
			pins[i] = pin.Version
		}
	}
	return pins
}

// allPinned reports whether every skill is installed pinned, so no tracking
// mode needs to be chosen.
func (w *wizardScreen) allPinned() bool { return len(w.pins) == len(w.items) }

// planLabel describes how the i-th item will be installed and tracked.
func (w *wizardScreen) planLabel(i int) string {
	if version, ok := w.pins[i]; ok {
		return install.PinLabel(version)
	}
	return trackingLabel(w.trackingFor(i))
}

func (w *wizardScreen) trackingFor(i int) lock.Tracking {
	if _, ok := w.pins[i]; ok {
		return lock.TrackVersion
	}
	item, _ := w.track.Current()
	if tracking, ok := item.Value.(lock.Tracking); ok {
		return tracking
	}
	return policies[item.Value.(int)].pick(w.items[i].skill)
}

func (w *wizardScreen) run() tea.Cmd {
	w.step = stepRunning
	screenEnv, items, target, agents, force, bundle, refresh := w.env, w.items, w.target, w.chosenAgents(), w.force, w.bundle, w.refreshHistory
	tracking := make([]lock.Tracking, len(items))
	for i := range items {
		tracking[i] = w.trackingFor(i)
	}
	return tea.Batch(w.spin.Tick, async(w, func() tea.Msg {
		installer, err := screenEnv.app.Installer(target)
		if err != nil {
			return installDoneMsg{saveErr: err}
		}
		refresher := app.HistoryRefresher{}
		var results []installResult
		for i, item := range items {
			request, err := screenEnv.app.Prepare(screenEnv.ctx, installer, item.checkout, item.skill, item.selector, refresh && refresher.Refresh(item.checkout, item.selector))
			if err != nil {
				results = append(results, installResult{name: item.skill.Name, err: err})
				continue
			}
			request.Agents, request.Tracking, request.Force, request.Bundle = agents, tracking[i], force, bundle
			entry, err := installer.Install(request)
			results = append(results, installResult{name: item.skill.Name, entry: entry, err: err, warning: request.Skill.LenientWarning("its SKILL.md")})
		}
		return installDoneMsg{results: results, saveErr: installer.Lock.Save()}
	}))
}

func (w *wizardScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&w.spin, w.step == stepRunning, msg)
	case installDoneMsg:
		w.step, w.result = stepDone, msg
		return nil
	case tea.KeyMsg:
		return w.key(msg)
	}
	return nil
}

func (w *wizardScreen) key(key tea.KeyMsg) tea.Cmd {
	switch w.step {
	case stepAgents:
		return w.agentsKey(key)
	case stepTracking:
		return w.trackingKey(key)
	case stepConfirm:
		return w.confirmKey(key)
	case stepDone:
		return w.doneKey(key)
	}
	return nil
}

// agentsKey handles a key on the step that chooses the agents.
func (w *wizardScreen) agentsKey(key tea.KeyMsg) tea.Cmd {
	if handled, cmd := w.agents.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		w.step = stepTarget
		return w.Init()
	case "enter":
		if len(w.agents.Checked()) == 0 {
			w.err = errors.New("select at least one agent")
			return nil
		}
		w.err = nil
		w.step = stepTracking
		if w.allPinned() {
			w.step = stepConfirm
		}
	}
	return nil
}

// trackingKey handles a key on the step that chooses the tracking mode.
func (w *wizardScreen) trackingKey(key tea.KeyMsg) tea.Cmd {
	if handled, cmd := w.track.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		w.step = stepAgents
	case "enter":
		w.step = stepConfirm
	}
	return nil
}

// confirmKey handles a key on the step that shows what will be installed.
func (w *wizardScreen) confirmKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		w.step = stepTracking
		if w.allPinned() {
			w.step = stepAgents
		}
	case "enter", "y":
		return w.run()
	}
	return nil
}

// doneKey handles a key on the step that shows the results.
func (w *wizardScreen) doneKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "f":
		if w.hasConflicts() {
			w.force = true
			return w.run()
		}
	case "enter", "esc", "q":
		return pop
	}
	return nil
}

func (w *wizardScreen) hasConflicts() bool {
	for _, result := range w.result.results {
		if errors.Is(result.err, install.ErrConflict) {
			return true
		}
	}
	return false
}

func (w *wizardScreen) View() string {
	var view strings.Builder
	view.WriteString(w.heading + "\n")
	fmt.Fprintf(&view, "%s\n\n", subtleStyle.Render("into "+describeTarget(w.target)))
	height := w.env.bodyHeight() - 4
	switch w.step {
	case stepTarget:
		view.WriteString(subtleStyle.Render("choose a target …"))
	case stepAgents:
		view.WriteString("Which agents should get the skill?\n\n")
		view.WriteString(w.agents.View(w.env.bodyWidth(), height-2))
	case stepTracking:
		view.WriteString("How should updates be tracked?\n\n")
		view.WriteString(w.track.View(w.env.bodyWidth(), height-2))
	case stepConfirm:
		w.writeConfirm(&view)
	case stepRunning:
		view.WriteString(spinLine(w.spin, "installing"))
	case stepDone:
		w.writeDone(&view)
	}
	if w.err != nil {
		view.WriteString("\n\n")
		view.WriteString(errStyle.Render(w.err.Error()))
	}
	return view.String()
}

// writeConfirm writes the chosen agents and how each skill will be installed.
func (w *wizardScreen) writeConfirm(view *strings.Builder) {
	var agents []string
	for _, chosen := range w.chosenAgents() {
		agents = append(agents, chosen.Name)
	}
	fmt.Fprintf(view, "Agents:   %s\n", strings.Join(agents, ", "))
	for i, item := range w.items {
		fmt.Fprintf(view, "%-24s %s\n", item.skill.Name, subtleStyle.Render(w.planLabel(i)))
	}
	view.WriteString("\nPress enter to install.")
}

// writeDone writes the result of installing each skill and saving the lockfile.
func (w *wizardScreen) writeDone(view *strings.Builder) {
	for _, result := range w.result.results {
		if result.err != nil {
			fmt.Fprintf(view, "%s %s: %s\n", errStyle.Render("✗"), result.name, result.err)
			continue
		}
		label := install.Describe(result.entry)
		marker := ""
		if result.warning != "" {
			marker = warnStyle.Render(" (read leniently)")
		}
		fmt.Fprintf(view, "%s %s %s%s\n", okStyle.Render("✓"), result.name, subtleStyle.Render(label), marker)
	}
	if summary := lenientSummary(w.result.results); summary != "" {
		fmt.Fprintf(view, "\n%s\n", warnStyle.Render(summary))
	}
	if w.result.saveErr != nil {
		fmt.Fprintf(view, "\n%s\n", errStyle.Render("lockfile: "+w.result.saveErr.Error()))
	}
	if w.hasConflicts() {
		view.WriteString("\n")
		view.WriteString(warnStyle.Render("Some directories already exist. Press f to overwrite them."))
	}
}

// lenientSummary tells that the skills of results installed from a SKILL.md
// read leniently may be skipped by other agents: the warning of one of them,
// or a count of several, so that the results stay on screen.
func lenientSummary(results []installResult) string {
	var lenient []installResult
	for _, result := range results {
		if result.err == nil && result.warning != "" {
			lenient = append(lenient, result)
		}
	}
	switch len(lenient) {
	case 0:
		return ""
	case 1:
		return lenient[0].name + ": " + lenient[0].warning
	}
	return fmt.Sprintf("%d skills have a SKILL.md that is not valid YAML: they were read with their values quoted, as Claude Code reads them, but other agents may skip them", len(lenient))
}

// ---- installed skills ----

type installedScreen struct {
	env       *env
	list      *pickList
	installer *install.Installer
	target    install.Target // target the list shows
	confirm   any            // lock.Entry, install.Found or []install.Found awaiting confirmation
	msg       string
	msgErr    bool   // msg reports a failure
	busy      string // set while missing skills are restored
	missing   int    // managed skills without a copy on disk, as of reload
	err       error
}

// restoredMsg reports restored skills.
type restoredMsg struct {
	restored []string
	errs     []error
}

// notify shows msg, or err when it is set.
func (s *installedScreen) notify(msg string, err error) {
	s.msg, s.msgErr = msg, err != nil
	if err != nil {
		s.msg = err.Error()
	}
}

func newInstalledScreen(screenEnv *env) *installedScreen {
	list := newPickList(nil, true)
	list.emptyMsg = "no skills installed here yet"
	return &installedScreen{env: screenEnv, list: list}
}

func (s *installedScreen) Title() string   { return "Installed" }
func (s *installedScreen) Init() tea.Cmd   { s.reload(); return nil }
func (s *installedScreen) Resume() tea.Cmd { s.reload(); return nil }

// Help must not read the installer: a restore may be changing its lockfile
// in the background.
func (s *installedScreen) Help() string {
	if s.busy != "" {
		return ""
	}
	if s.confirm != nil {
		return "y confirm • n cancel"
	}
	var prefix string
	if s.installer != nil && !s.installer.Lock.Exists() {
		prefix = "i create lockfile • "
	}
	if s.missing > 0 {
		prefix += "r restore missing • "
	}
	item, ok := s.list.Current()
	if !ok {
		return prefix + "u check updates • t change target • F favourites only • / filter"
	}
	if _, foreign := item.Value.(lock.Foreign); foreign {
		return prefix + "u check updates • t change target • / filter"
	}
	if _, unmanaged := item.Value.(install.Found); unmanaged {
		return prefix + "space select • a select all • m manage • p preview • l license • d remove • B save as bundle • u check updates • t change target • F favourites only • / filter"
	}
	return prefix + "c change tracking • p preview • l license • f favourite • b add to bundle • B save as bundle • d remove • u check updates • t change target • F favourites only • / filter"
}

func (s *installedScreen) reload() {
	installer, err := s.env.app.Installer(s.env.target)
	s.installer, s.err, s.missing = installer, err, 0
	if err != nil {
		s.list.SetItems(nil)
		return
	}
	// Keep the selection when returning from another screen, but not into
	// another target, where the same names are different skills.
	checked := map[string]bool{}
	if s.target == s.env.target {
		for _, found := range s.checked() {
			checked[found.Name] = true
		}
	}
	s.target = s.env.target
	unmanaged := installer.Unmanaged()
	items := make([]pickItem, 0, len(installer.Lock.Skills)+len(unmanaged))
	for _, entry := range installer.Lock.Skills {
		items = append(items, s.entryItem(installer, entry))
	}
	for _, foreign := range installer.Lock.Foreign {
		items = append(items, pickItem{
			Title:   foreign.Name,
			Badge:   "skills CLI only",
			Desc:    strings.TrimPrefix(foreign.Source+" • "+foreign.Reason, " • "),
			NoCheck: true,
			Value:   foreign,
		})
	}
	for _, found := range unmanaged {
		_, managed := installer.Lock.Get(found.Name)
		items = append(items, s.unmanagedItem(found, checked[found.Name], managed))
	}
	s.list.SetItems(items)
}

// entryItem is the list row of a lockfile entry; it counts the entry as
// missing when it has no copy on disk.
func (s *installedScreen) entryItem(installer *install.Installer, entry lock.Entry) pickItem {
	description := source.DisplayName(entry.Source) + " • " + strings.Join(entry.Agents, ", ")
	if len(entry.Bundles) > 0 {
		description += " • bundle " + strings.Join(entry.Bundles, ", ")
	}
	badge := install.Describe(entry)
	if installer.Missing(entry) {
		badge = "missing"
		s.missing++
	}
	return pickItem{
		Title:   entry.Name,
		Badge:   badge,
		Desc:    withLicense(description, install.License(entry).Label()),
		NoCheck: true,
		Starred: s.env.app.Config.IsFavourite(entry.Source, entry.Path),
		Value:   entry,
	}
}

// unmanagedItem is the list row of a skill found on disk but not in the
// lockfile; managed says that it is another copy of a managed skill.
func (s *installedScreen) unmanagedItem(found install.Found, checked, managed bool) pickItem {
	description := strings.Join(found.Agents, ", ")
	if found.Description != "" {
		description += " • " + found.Description
	}
	description = withLicense(description, found.License().Label())
	item := pickItem{Title: found.Name, Badge: "not managed", Desc: description, Checked: checked, Value: found}
	if managed {
		// Another copy of a managed skill: removable, but not adoptable.
		item.Desc, item.NoCheck, item.Checked = "copy of the managed skill • "+description, true, false
	}
	return item
}

func (s *installedScreen) remove(pending any) error {
	switch pending := pending.(type) {
	case lock.Entry:
		if err := s.installer.Uninstall(pending.Name); err != nil {
			return err
		}
		return s.installer.Lock.Save()
	case install.Found:
		return install.RemoveFound(pending)
	case []install.Found:
		return s.removeAll(pending)
	}
	return nil
}

// removeAll deletes the unmanaged skills, stopping at the first error.
func (s *installedScreen) removeAll(skills []install.Found) error {
	for _, found := range skills {
		if err := install.RemoveFound(found); err != nil {
			return err
		}
	}
	return nil
}

// checked returns the unmanaged skills selected for adoption.
func (s *installedScreen) checked() []install.Found {
	var checked []install.Found
	for _, item := range s.list.Checked() {
		if found, ok := item.Value.(install.Found); ok {
			checked = append(checked, found)
		}
	}
	return checked
}

func confirmName(pending any) string {
	switch pending := pending.(type) {
	case lock.Entry:
		return pending.Name
	case install.Found:
		return pending.Name
	case []install.Found:
		return fmt.Sprintf("%d skills", len(pending))
	}
	return ""
}

// restore installs the missing skills in the background.
func (s *installedScreen) restore() tea.Cmd {
	missing := app.Missing(s.installer)
	if len(missing) == 0 {
		return nil
	}
	s.busy = fmt.Sprintf("restoring %d skill(s)", len(missing))
	application, installer, ctx := s.env.app, s.installer, s.env.ctx
	return async(s, func() tea.Msg {
		var result restoredMsg
		for _, entry := range missing {
			if _, err := application.Restore(ctx, installer, entry, false); err != nil {
				result.errs = append(result.errs, err)
				continue
			}
			result.restored = append(result.restored, entry.Name)
		}
		if err := installer.Lock.Save(); err != nil {
			result.errs = append(result.errs, err)
		}
		return result
	})
}

func (s *installedScreen) Update(msg tea.Msg) tea.Cmd {
	if restored, ok := msg.(restoredMsg); ok {
		s.busy = ""
		s.reload()
		s.notify("restored "+strings.Join(restored.restored, ", "), errors.Join(restored.errs...))
		return nil
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok || s.busy != "" {
		return nil
	}
	if s.confirm != nil {
		s.confirmKey(key)
		return nil
	}
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	return s.handleKey(key)
}

// confirmKey removes the skills awaiting confirmation when key is y.
func (s *installedScreen) confirmKey(key tea.KeyMsg) {
	pending := s.confirm
	s.confirm = nil
	if key.String() != "y" {
		return
	}
	if err := s.remove(pending); err != nil {
		s.notify("", err)
		return
	}
	s.notify("removed "+confirmName(pending), nil)
	s.reload()
}

func (s *installedScreen) handleKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		return pop
	case "d":
		s.askRemove()
	case "r":
		if s.installer != nil {
			return s.restore()
		}
	case "m":
		return s.manage()
	case "l":
		return s.openLicense()
	case "p":
		return s.openPreview()
	case "c":
		return s.changeTracking()
	case "i":
		s.initLockfile()
	case "f":
		s.toggleFavourite()
	case "F":
		s.list.SetFavouritesOnly(!s.list.FavouritesOnly())
	case "b":
		return s.addToBundle()
	case "B":
		return s.saveAsBundle()
	case "u":
		return push(newUpdatesScreen(s.env))
	case "t":
		return push(newTargetScreen(s.env))
	}
	return nil
}

// askRemove asks to confirm removing the selected skills, or the one under
// the cursor when none are selected.
func (s *installedScreen) askRemove() {
	if checked := s.checked(); len(checked) > 0 {
		s.confirm = checked
		return
	}
	item, ok := s.list.Current()
	if !ok {
		return
	}
	if foreign, ok := item.Value.(lock.Foreign); ok {
		s.notify("", fmt.Errorf("%s is managed by the skills CLI; remove it with \"npx skills remove %s\"", foreign.Name, foreign.Name))
		return
	}
	s.confirm = item.Value
}

// manage adopts the selected unmanaged skills, or the one under the cursor.
func (s *installedScreen) manage() tea.Cmd {
	if checked := s.checked(); len(checked) > 0 {
		return push(newAdoptManyScreen(s.env, s.installer, checked))
	}
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if found, ok := item.Value.(install.Found); ok {
		return push(newAdoptScreen(s.env, s.installer, found))
	}
	return nil
}

// openLicense shows the license of the skill under the cursor.
func (s *installedScreen) openLicense() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if license := licenseOfInstalled(s.env, s.installer, item.Value); license != nil {
		return push(license)
	}
	return nil
}

// openPreview previews the skill under the cursor.
func (s *installedScreen) openPreview() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if preview := previewOfInstalled(s.env, s.installer, item.Value); preview != nil {
		return push(preview)
	}
	return nil
}

// changeTracking opens the tracking modes of the managed skill under the cursor.
func (s *installedScreen) changeTracking() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	if entry, ok := item.Value.(lock.Entry); ok {
		return push(newTrackingScreen(s.env, s.installer, entry, func(notice string) { s.notify(notice, nil) }))
	}
	return nil
}

// initLockfile creates the lockfile of the target when it does not exist yet.
func (s *installedScreen) initLockfile() {
	if s.installer == nil || s.installer.Lock.Exists() {
		return
	}
	switch err := s.installer.Lock.Init(); {
	case errors.Is(err, fs.ErrExist):
		// Created elsewhere since the list was loaded: show its skills,
		// or why it cannot be loaded.
		s.reload()
		s.notify("the lockfile already exists", nil)
	case err != nil:
		s.notify("", err)
	default:
		s.notify("created the lockfile", nil)
	}
}

// toggleFavourite marks or unmarks the managed skill under the cursor as a
// favourite; only skills with a source can be favourites.
func (s *installedScreen) toggleFavourite() {
	item, ok := s.list.Current()
	if !ok {
		return
	}
	entry, ok := item.Value.(lock.Entry)
	if !ok || entry.Source == "" {
		s.notify("", errors.New("manage the skill with a source to mark it as a favourite"))
		return
	}
	s.notify(toggleStar(s.env, s.list, item, config.Favourite{Name: entry.Name, URL: entry.Source, Ref: entry.Ref, Path: entry.Path}))
}

// addToBundle opens the bundle picker for the managed skill under the cursor.
func (s *installedScreen) addToBundle() tea.Cmd {
	item, ok := s.list.Current()
	if !ok {
		return nil
	}
	entry, _ := item.Value.(lock.Entry)
	bundleSkill, ok := app.BundleSkillFromEntry(entry)
	if !ok {
		s.notify("", errors.New("manage the skill with a source to add it to a bundle"))
		return nil
	}
	return push(newBundlePicker(s.env, []config.BundleSkill{bundleSkill}, func(notice string) { s.notify(notice, nil) }))
}

// saveAsBundle opens the bundle picker for every installed skill with a source.
func (s *installedScreen) saveAsBundle() tea.Cmd {
	if s.installer == nil {
		return nil
	}
	skills, skipped := app.BundleSkillsFromInstalled(s.installer.Lock.Skills)
	if len(skills) == 0 {
		s.notify("", errors.New("no installed skills with a source to save as a bundle"))
		return nil
	}
	return push(newBundlePicker(s.env, skills, func(notice string) {
		if len(skipped) > 0 {
			notice += " • left out local-only " + strings.Join(skipped, ", ")
		}
		s.notify(notice, nil)
	}))
}

func (s *installedScreen) View() string {
	if s.err != nil {
		return errStyle.Render(s.err.Error())
	}
	if s.busy != "" {
		return s.busy + "…"
	}
	lockfile := "lockfile: " + s.installer.Lock.Path()
	if !s.installer.Lock.Exists() {
		lockfile += " (not created yet)"
	}
	if s.installer.Shared != nil {
		lockfile += " • shared with the skills CLI: " + s.installer.Shared.Path
	}
	view := subtleStyle.Render(lockfile) + "\n\n" + s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-4)
	switch pending := s.confirm.(type) {
	case lock.Entry:
		view += "\n" + warnStyle.Render("Remove "+pending.Name+" from all agents? (y/n)")
	case install.Found:
		view += "\n" + warnStyle.Render("Delete "+pending.Name+"? It was not installed by faehigkeiten. (y/n)") +
			"\n" + subtleStyle.Render(strings.Join(pending.Dirs, "\n"))
	case []install.Found:
		names := make([]string, 0, len(pending))
		for _, found := range pending {
			names = append(names, found.Name)
		}
		view += "\n" + warnStyle.Render(fmt.Sprintf("Delete the %d selected skills? They were not installed by faehigkeiten. (y/n)", len(pending))) +
			"\n" + subtleStyle.Render(strings.Join(names, ", "))
	default:
		view += s.selectionLine() + s.messageLine()
	}
	return view
}

// selectionLine says how many unmanaged skills are selected, if any.
func (s *installedScreen) selectionLine() string {
	count := len(s.checked())
	if count == 0 {
		return ""
	}
	selection := fmt.Sprintf("%d selected", count)
	if hidden := s.list.HiddenChecked(); hidden > 0 {
		selection += fmt.Sprintf(" (%d hidden by the filter)", hidden)
	}
	return "\n" + subtleStyle.Render(selection+" • m manage selected • d delete selected")
}

// messageLine shows the result of the last action, if any.
func (s *installedScreen) messageLine() string {
	switch {
	case s.msg == "":
		return ""
	case s.msgErr:
		return "\n" + errStyle.Render(s.msg)
	}
	return "\n" + okStyle.Render(s.msg)
}

// ---- tracking mode of an installed skill ----

type trackingScreen struct {
	env       *env
	installer *install.Installer
	entry     lock.Entry
	list      *pickList
	spin      spinner.Model
	busy      string
	err       error
	onDone    func(msg string)
}

type (
	// choicesMsg carries the tracking modes the entry can switch to.
	choicesMsg []install.Choice
	// retrackedMsg carries the entry switched after checking upstream.
	retrackedMsg struct {
		entry lock.Entry
		err   error
	}
)

func newTrackingScreen(screenEnv *env, installer *install.Installer, entry lock.Entry, onDone func(string)) *trackingScreen {
	return &trackingScreen{env: screenEnv, installer: installer, entry: entry, list: newPickList(nil, false), spin: newSpinner(), onDone: onDone}
}

// Init works out the choices in the background: it may hash the installed
// copy.
func (s *trackingScreen) Init() tea.Cmd {
	s.busy = "reading the installed copy"
	installer, entry := s.installer, s.entry
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg { return choicesMsg(installer.Choices(entry)) }))
}

// setChoices lists every tracking mode; the ones the entry cannot switch to
// are disabled and say why.
func (s *trackingScreen) setChoices(choices []install.Choice) {
	items := make([]pickItem, 0, len(choices))
	for _, choice := range choices {
		item := pickItem{Title: trackingLabel(choice.Tracking), Value: choice}
		switch {
		case choice.Err != nil:
			item.Disabled, item.Desc = true, choice.Err.Error()
		case choice.NeedsUpstream:
			item.Desc = "No version installed; checks whether upstream declares one and offers it as an update"
		default:
			item.Desc = trackingDescription(choice.Tracking, skill.Skill{Version: choice.Entry.Version})
		}
		if choice.Tracking == s.entry.Tracking {
			item.Badge = "current"
		}
		items = append(items, item)
	}
	s.list.SetItems(items)
	s.list.Focus(func(item pickItem) bool { return item.Value.(install.Choice).Tracking == s.entry.Tracking })
}

func (s *trackingScreen) Title() string { return s.entry.Name + " tracking" }
func (s *trackingScreen) Help() string {
	if s.busy != "" {
		return ""
	}
	return "↑/↓ move • enter select • esc back"
}

func (s *trackingScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.busy != "", msg)
	case choicesMsg:
		s.busy = ""
		s.setChoices(msg)
		return nil
	case retrackedMsg:
		s.busy = ""
		if msg.err != nil {
			s.err = msg.err
			return nil
		}
		return s.apply(msg.entry)
	}
	key, ok := msg.(tea.KeyMsg)
	if !ok || s.busy != "" {
		return nil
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

// choose switches to the tracking mode under the cursor, after checking
// upstream when the mode needs a version.
func (s *trackingScreen) choose() tea.Cmd {
	item, ok := s.list.Current()
	if !ok || item.Disabled {
		return nil
	}
	choice := item.Value.(install.Choice)
	switch {
	case choice.Tracking == s.entry.Tracking:
		return pop
	case choice.NeedsUpstream:
		s.busy, s.err = "checking upstream for a version", nil
		retracker, ctx := s.env.app.NewRetracker(s.installer), s.env.ctx
		return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
			entry, err := retracker.Confirm(ctx, choice)
			return retrackedMsg{entry: entry, err: err}
		}))
	}
	return s.apply(choice.Entry)
}

// apply records entry in the lockfile and returns to the installed skills.
func (s *trackingScreen) apply(entry lock.Entry) tea.Cmd {
	s.installer.Lock.Upsert(entry)
	done := entry.Name + " now uses " + install.Describe(entry)
	if err := s.installer.Lock.Save(); err != nil {
		if !errors.Is(err, lock.ErrNotShared) {
			// Keep the lockfile in memory as it is on disk.
			s.installer.Lock.Upsert(s.entry)
			s.err = err
			return nil
		}
		done += "; " + err.Error()
	}
	s.onDone(done)
	return pop
}

func (s *trackingScreen) View() string {
	view := "How should " + s.entry.Name + " be checked for updates? The installed files stay as they are.\n\n" +
		s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-4)
	switch {
	case s.busy != "":
		view += "\n" + spinLine(s.spin, s.busy)
	case s.err != nil:
		view += "\n" + errStyle.Render(s.err.Error())
	}
	return view
}

// ---- updates ----

type (
	checkedMsg struct {
		installer *install.Installer
		statuses  []update.Status
		err       error
	}
	appliedMsg struct {
		updated  []string
		unpinned []string
		errs     []error
	}
)

type updatesScreen struct {
	env  *env
	list *pickList
	spin spinner.Model
	busy string
	// confirm is the index of a locally modified pinned skill whose unpinning
	// waits for confirmation, or -1.
	confirm   int
	installer *install.Installer
	statuses  []update.Status
	msg       string
	errs      []error
	err       error
}

func newUpdatesScreen(screenEnv *env) *updatesScreen {
	list := newPickList(nil, true)
	list.emptyMsg = "no tracked skills in this target"
	return &updatesScreen{env: screenEnv, list: list, spin: newSpinner(), confirm: -1}
}

func (s *updatesScreen) Title() string { return "Updates" }
func (s *updatesScreen) Help() string {
	if s.busy != "" {
		return ""
	}
	if s.confirm >= 0 {
		return "y overwrite and update • n cancel"
	}
	if item, ok := s.list.Current(); ok && s.statuses[item.Value.(int)].Entry.Pinned {
		return "space toggle • enter update selected • u unpin and update • r re-check"
	}
	return "space toggle • enter update selected • r re-check"
}

func (s *updatesScreen) Init() tea.Cmd { return s.check() }

func (s *updatesScreen) check() tea.Cmd {
	s.busy = "checking sources"
	screenEnv := s.env
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		installer, err := screenEnv.app.Installer(screenEnv.target)
		if err != nil {
			return checkedMsg{err: err}
		}
		return checkedMsg{installer: installer, statuses: update.Check(screenEnv.ctx, screenEnv.app.Sources, installer)}
	}))
}

func (s *updatesScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.busy != "", msg)
	case checkedMsg:
		s.statusesLoaded(msg)
		return nil
	case appliedMsg:
		s.applied(msg)
		return s.check()
	case tea.KeyMsg:
		return s.handleKey(msg)
	}
	return nil
}

// statusesLoaded lists the statuses of the tracked skills.
func (s *updatesScreen) statusesLoaded(msg checkedMsg) {
	s.busy, s.err, s.statuses, s.installer = "", msg.err, msg.statuses, msg.installer
	items := make([]pickItem, 0, len(msg.statuses))
	for i, status := range msg.statuses {
		items = append(items, statusItem(i, status))
	}
	s.list.SetItems(items)
}

// applied reports which skills were updated or unpinned.
func (s *updatesScreen) applied(msg appliedMsg) {
	s.busy, s.errs = "", msg.errs
	switch {
	case len(msg.unpinned) > 0 && len(msg.updated) == 0:
		s.msg = "unpinned " + strings.Join(msg.unpinned, ", ")
	case len(msg.updated) > 0 || len(msg.errs) == 0:
		s.msg = fmt.Sprintf("updated %d skill(s)", len(msg.updated))
	default:
		s.msg = ""
	}
}

func (s *updatesScreen) handleKey(key tea.KeyMsg) tea.Cmd {
	if s.busy != "" {
		if key.String() == "esc" {
			return pop
		}
		return nil
	}
	if s.confirm >= 0 {
		index := s.confirm
		s.confirm = -1
		if key.String() == "y" {
			return s.unpinAt(index)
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
		s.msg, s.errs = "", nil
		return s.check()
	case "enter":
		return s.apply()
	case "u":
		return s.unpin()
	}
	return nil
}

// statusItem is the list row of status, the i-th status.
func statusItem(i int, status update.Status) pickItem {
	item := pickItem{Title: status.Entry.Name, Value: i}
	if status.Err != nil {
		item.Disabled, item.Badge, item.Desc = true, "error", status.Err.Error()
		return item
	}
	notes := status.Notes()
	if !status.Entry.Pinned && !status.Available {
		notes = notes[1:] // "up to date" is in the description
	}
	item.Badge = strings.Join(notes, " • ")
	item.Desc = fmt.Sprintf("%s: %s (up to date)", status.Entry.Tracking, short(status.Current))
	if status.Available {
		item.Desc = fmt.Sprintf("%s: %s → %s", status.Entry.Tracking, short(status.Current), short(status.Latest))
	}
	switch {
	case status.Entry.Pinned && status.Available:
		item.NoCheck = true
		item.Desc += " • press u to unpin and update"
	case status.Entry.Pinned:
		item.NoCheck = true
		item.Desc += " • press u to unpin"
	case !status.Available:
		item.Disabled = true
	default:
		// Modified skills are not preselected: updating overwrites the local edits.
		item.Checked = !status.Modified
	}
	if status.Available && status.Modified {
		item.Desc += " • updating overwrites your local changes"
	}
	return item
}

// unpin removes the pin of the skill under the cursor and updates it. Local
// changes are only overwritten after confirmation.
func (s *updatesScreen) unpin() tea.Cmd {
	item, ok := s.list.Current()
	if !ok || s.installer == nil {
		return nil
	}
	index := item.Value.(int)
	status := s.statuses[index]
	if !status.Entry.Pinned || status.Err != nil {
		return nil
	}
	if status.UnpinChanges() && status.Modified {
		s.confirm = index
		return nil
	}
	return s.unpinAt(index)
}

func (s *updatesScreen) unpinAt(index int) tea.Cmd {
	status := s.statuses[index]
	return s.runApply("unpinning", func(installer *install.Installer, result *appliedMsg) {
		switch unpinned, err := update.Unpin(installer, status); {
		case err != nil:
			result.errs = append(result.errs, fmt.Errorf("%s: %w", status.Entry.Name, err))
		case unpinned.Reinstalled:
			result.updated = append(result.updated, status.Entry.Name)
		default:
			result.unpinned = append(result.unpinned, status.Entry.Name)
		}
	})
}

// runApply shows busy while change changes the skills in the background, then
// saves the lockfile and reports the result.
func (s *updatesScreen) runApply(busy string, change func(*install.Installer, *appliedMsg)) tea.Cmd {
	s.busy = busy
	installer := s.installer
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		var result appliedMsg
		change(installer, &result)
		if err := installer.Lock.Save(); err != nil {
			result.errs = append(result.errs, err)
		}
		return result
	}))
}

// short abbreviates a version or hash for display.
func short(value string) string {
	if value == "" {
		return "-"
	}
	return skill.ShortHash(value)
}

func (s *updatesScreen) apply() tea.Cmd {
	var picked []update.Status
	for _, item := range s.list.Checked() {
		picked = append(picked, s.statuses[item.Value.(int)])
	}
	if len(picked) == 0 || s.installer == nil {
		return nil
	}
	return s.runApply("updating", func(installer *install.Installer, result *appliedMsg) {
		for _, status := range picked {
			if _, err := update.Apply(installer, status); err != nil {
				result.errs = append(result.errs, fmt.Errorf("%s: %w", status.Entry.Name, err))
				continue
			}
			result.updated = append(result.updated, status.Entry.Name)
		}
	})
}

func (s *updatesScreen) modifiedUpdates() int {
	count := 0
	for _, status := range s.statuses {
		if status.Updatable() && status.Modified {
			count++
		}
	}
	return count
}

func (s *updatesScreen) View() string {
	if s.busy != "" {
		return spinLine(s.spin, s.busy)
	}
	if s.err != nil {
		return errStyle.Render(s.err.Error())
	}
	var view strings.Builder
	view.WriteString(subtleStyle.Render("Untracked skills are not checked."))
	view.WriteString("\n")
	if count := s.modifiedUpdates(); count > 0 {
		view.WriteString(warnStyle.Render(fmt.Sprintf(
			"Warning: %d skill(s) with updates were modified locally. Updating them overwrites your changes, so they are not selected.", count)))
	}
	view.WriteString("\n")
	view.WriteString(s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-4))
	if s.confirm >= 0 {
		view.WriteString("\n")
		view.WriteString(warnStyle.Render(fmt.Sprintf(
			"%s was modified locally. Unpin and update it, overwriting your changes? (y/n)", s.statuses[s.confirm].Entry.Name)))
	}
	if s.msg != "" {
		view.WriteString("\n")
		view.WriteString(okStyle.Render(s.msg))
	}
	for _, err := range s.errs {
		view.WriteString("\n")
		view.WriteString(errStyle.Render(err.Error()))
	}
	return view.String()
}
