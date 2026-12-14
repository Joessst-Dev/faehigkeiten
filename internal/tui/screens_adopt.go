package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// adoptScreen turns an unmanaged skill into a managed one by choosing the
// source it came from and how to track it. The skill's files are not changed.

type adoptStep int

const (
	adoptFinding adoptStep = iota
	adoptSource
	adoptOther
	adoptLoading
	adoptPickSkill
	adoptTracking
	adoptDone
)

type (
	candidatesMsg struct {
		candidates []app.Candidate
		err        error
	}
	upstreamMsg struct {
		checkout  *source.Checkout
		upstream  *skill.Skill
		identical bool // upstream is identical to the local copy
		skills    []skill.Skill
		err       error
	}
	adoptedMsg struct {
		entry lock.Entry
		err   error
	}
)

// choices on the source list besides real candidates
type (
	otherRepo struct{}
	localOnly struct{}
)

type adoptScreen struct {
	env       *env
	installer *install.Installer
	found     install.Found
	resolver  *app.Resolver // shared by the lookups between Init and adopting
	step      adoptStep
	spin      spinner.Model
	list      *pickList
	form      form
	checkout  *source.Checkout
	upstream  *skill.Skill
	identical bool
	result    lock.Entry
	err       error
}

func newAdoptScreen(screenEnv *env, installer *install.Installer, found install.Found) *adoptScreen {
	return &adoptScreen{env: screenEnv, installer: installer, found: found, spin: newSpinner(), form: newSourceRefForm()}
}

func (s *adoptScreen) Title() string { return "Manage " + s.found.Name }

func (s *adoptScreen) Help() string {
	switch s.step {
	case adoptSource, adoptPickSkill, adoptTracking:
		return "↑/↓ move • enter select • / filter"
	case adoptOther:
		return "tab next field • enter load"
	case adoptDone:
		return "enter done"
	}
	return ""
}

func (s *adoptScreen) Init() tea.Cmd {
	s.step = adoptFinding
	// A new Resolver each time, so going back looks at the files again.
	s.resolver = s.env.app.NewResolver()
	screenEnv, found, resolver := s.env, s.found, s.resolver
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		candidates, err := resolver.Candidates(screenEnv.ctx, found)
		return candidatesMsg{candidates, err}
	}))
}

func (s *adoptScreen) sourceList(candidates []app.Candidate) {
	var items []pickItem
	for _, candidate := range candidates {
		badge := "differs from local copy"
		if candidate.Identical {
			badge = "identical"
		}
		description := candidate.Entry.Path
		if candidate.Entry.Version != "" {
			description += " • " + versionBadge(candidate.Entry.Version)
		}
		items = append(items, pickItem{Title: candidate.Entry.Repo.Name, Badge: badge, Desc: description, Value: candidate})
	}
	items = append(items,
		pickItem{Title: "Other repository…", Desc: "Enter the repository this skill came from", Value: otherRepo{}},
		pickItem{Title: "Keep local only", Desc: "Manage the skill without a source; it is never checked for updates", Value: localOnly{}},
	)
	s.list = newPickList(items, false)
}

func (s *adoptScreen) loadUpstream(sourceURL, ref, path string) tea.Cmd {
	s.step, s.err = adoptLoading, nil
	screenEnv, name, resolver, local := s.env, s.found.Name, s.resolver, s.found.Dirs[0]
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		if path == "" {
			// Unknown location: list the repository so the user can pick.
			loaded, err := resolver.Load(screenEnv.ctx, sourceURL, ref)
			return upstreamMsg{checkout: loaded.Checkout, skills: loaded.Skills, err: err}
		}
		// Reuses the repository and hashes from Init when they are known.
		located, err := resolver.Upstream(screenEnv.ctx, sourceURL, ref, path, name)
		if err != nil {
			return upstreamMsg{err: err}
		}
		upstream := &located.Skill
		return upstreamMsg{checkout: located.Checkout, upstream: upstream, identical: resolver.Identical(upstream.Dir, local)}
	}))
}

// pickUpstream compares a skill picked from a repository listing with the
// local copy in the background, then continues like loadUpstream.
func (s *adoptScreen) pickUpstream(checkout *source.Checkout, upstream *skill.Skill) tea.Cmd {
	s.step, s.err = adoptLoading, nil
	resolver, local := s.resolver, s.found.Dirs[0]
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		return upstreamMsg{checkout: checkout, upstream: upstream, identical: resolver.Identical(upstream.Dir, local)}
	}))
}

func (s *adoptScreen) chooseUpstream(checkout *source.Checkout, upstream *skill.Skill, identical bool) {
	s.checkout, s.upstream, s.identical = checkout, upstream, identical
	s.list = newPickList(trackingOptions(*upstream, func(tracking lock.Tracking) string { return adoptTrackingDescription(tracking, s.found, upstream) }), false)
	s.step = adoptTracking
}

func adoptTrackingDescription(tracking lock.Tracking, found install.Found, upstream *skill.Skill) string {
	switch tracking {
	case lock.TrackVersion:
		local := found.Version
		if local == "" {
			local = "unknown"
		}
		return fmt.Sprintf("Compare versions (local %s, upstream %s)", local, upstream.Version)
	case lock.TrackHash:
		return "Store a hash of the local copy; updates are offered when upstream content differs"
	}
	return "Record the source but never check for updates"
}

func (s *adoptScreen) adopt(request install.AdoptRequest) tea.Cmd {
	s.step = adoptLoading
	installer := s.installer
	return async(s, func() tea.Msg {
		entry, err := installer.Adopt(request)
		if err == nil {
			if err = installer.Lock.Save(); err != nil && !errors.Is(err, lock.ErrNotShared) {
				// Undo, so that a later save does not record it anyway.
				installer.Lock.Remove(entry.Name)
			}
		}
		return adoptedMsg{entry, err}
	})
}

func (s *adoptScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.step == adoptFinding || s.step == adoptLoading, msg)
	case candidatesMsg:
		// Index errors are not fatal: the user can still enter a source.
		s.err = msg.err
		s.sourceList(msg.candidates)
		s.step = adoptSource
		return nil
	case upstreamMsg:
		if msg.err != nil {
			s.err = msg.err
			// The Resolver remembers the failure; let a retry fetch again.
			s.resolver = s.env.app.NewResolver()
			s.step = adoptOther
			return s.form.Focus()
		}
		if msg.upstream != nil {
			s.chooseUpstream(msg.checkout, msg.upstream, msg.identical)
			return nil
		}
		s.checkout = msg.checkout
		items := make([]pickItem, 0, len(msg.skills))
		for _, candidate := range msg.skills {
			items = append(items, pickItem{Title: candidate.Name, Desc: withLicense(candidate.Path+" • "+candidate.Description, candidate.License.Label()), Badge: versionBadge(candidate.Version), Value: candidate})
		}
		s.list = newPickList(items, false)
		s.list.emptyMsg = "no SKILL.md found in this repository"
		s.list.Focus(func(item pickItem) bool {
			candidate := item.Value.(skill.Skill)
			return install.DirName(candidate.Name) == s.found.Name
		})
		s.step = adoptPickSkill
		return nil
	case adoptedMsg:
		s.result, s.err = msg.entry, msg.err
		s.step = adoptDone
		return nil
	case tea.KeyMsg:
		return s.key(msg)
	}
	return nil
}

func (s *adoptScreen) key(key tea.KeyMsg) tea.Cmd {
	switch s.step {
	case adoptFinding, adoptLoading:
		if key.String() == "esc" {
			return pop
		}
	case adoptSource:
		return s.sourceKey(key)
	case adoptOther:
		return s.otherKey(key)
	case adoptPickSkill:
		return s.pickSkillKey(key)
	case adoptTracking:
		return s.trackingKey(key)
	case adoptDone:
		switch key.String() {
		case "enter", "esc":
			return pop
		}
	}
	return nil
}

// sourceKey handles a key on the list of sources the skill may come from.
func (s *adoptScreen) sourceKey(key tea.KeyMsg) tea.Cmd {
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
		return s.chooseSource(item.Value)
	}
	return nil
}

// chooseSource continues with the row picked from the list of sources: a
// candidate, another repository or no source at all.
func (s *adoptScreen) chooseSource(value any) tea.Cmd {
	switch choice := value.(type) {
	case app.Candidate:
		return s.loadUpstream(choice.Entry.Repo.URL, choice.Entry.Repo.Ref, choice.Entry.Path)
	case otherRepo:
		s.step, s.err = adoptOther, nil
		return s.form.Focus()
	case localOnly:
		return s.adopt(install.AdoptRequest{Found: s.found})
	}
	return nil
}

// otherKey handles a key in the form that asks for another repository.
func (s *adoptScreen) otherKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "esc":
		s.form.Blur()
		s.step, s.err = adoptSource, nil
		return nil
	case "enter":
		// Normalize trims the source, but quotes it untrimmed in errors.
		sourceURL, err := source.Normalize(s.form.inputs[0].Value())
		if err != nil {
			s.err = err
			return nil
		}
		s.form.Blur()
		return s.loadUpstream(sourceURL, s.form.value(1), "")
	}
	return s.form.Update(key)
}

// pickSkillKey handles a key on the list of skills of the repository entered.
func (s *adoptScreen) pickSkillKey(key tea.KeyMsg) tea.Cmd {
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		s.step = adoptOther
		return s.form.Focus()
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		picked := item.Value.(skill.Skill)
		return s.pickUpstream(s.checkout, &picked)
	}
	return nil
}

// trackingKey handles a key on the list of tracking modes.
func (s *adoptScreen) trackingKey(key tea.KeyMsg) tea.Cmd {
	if handled, cmd := s.list.Update(key); handled {
		return cmd
	}
	switch key.String() {
	case "esc":
		return s.Init()
	case "enter":
		item, ok := s.list.Current()
		if !ok {
			return nil
		}
		return s.adopt(install.AdoptRequest{Found: s.found, Checkout: s.checkout, Upstream: s.upstream, Tracking: item.Value.(lock.Tracking)})
	}
	return nil
}

func (s *adoptScreen) View() string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "Manage %s with faehigkeiten (files stay as they are)\n", accentStyle.Render(s.found.Name))
	builder.WriteString(subtleStyle.Render(strings.Join(s.found.Dirs, "\n")))
	builder.WriteString("\n\n")
	listHeight := s.env.bodyHeight() - 4 - len(s.found.Dirs)
	switch s.step {
	case adoptFinding:
		builder.WriteString(spinLine(s.spin, "looking for the skill in known repositories (the first search indexes them and can take a minute)"))
	case adoptLoading:
		builder.WriteString(spinLine(s.spin, "working"))
	case adoptSource:
		builder.WriteString("Where does this skill come from?\n\n")
		builder.WriteString(s.list.View(s.env.bodyWidth(), listHeight-2))
	case adoptOther:
		builder.WriteString(s.form.fields())
	case adoptPickSkill:
		fmt.Fprintf(&builder, "Which skill in %s is it?\n\n", source.DisplayName(s.checkout.URL))
		builder.WriteString(s.list.View(s.env.bodyWidth(), listHeight-2))
	case adoptTracking:
		note := warnStyle.Render("Your copy differs from upstream; check for updates to get the upstream version.")
		if s.identical {
			note = okStyle.Render("Your copy is identical to upstream.")
		}
		fmt.Fprintf(&builder, "Source: %s (%s)\n%s\n\nHow should updates be tracked?\n\n", source.DisplayName(s.checkout.URL), s.upstream.Path, note)
		builder.WriteString(s.list.View(s.env.bodyWidth(), listHeight-5))
	case adoptDone:
		if s.err == nil {
			builder.WriteString(adoptedLine(s.result))
		}
	}
	if s.err != nil {
		builder.WriteString("\n\n")
		builder.WriteString(errStyle.Render(s.err.Error()))
	}
	return builder.String()
}

// adoptedLine reports that entry is now managed.
func adoptedLine(entry lock.Entry) string {
	if entry.Source == "" {
		return fmt.Sprintf("%s %s is now managed (local only)", okStyle.Render("✓"), entry.Name)
	}
	return fmt.Sprintf("%s %s is now managed from %s (%s)", okStyle.Render("✓"), entry.Name, source.DisplayName(entry.Source), trackingLabel(entry.Tracking))
}

// ---- adopting several skills ----

// adoptManyScreen adopts several unmanaged skills at once. Only sources whose
// content is identical to the local copy are chosen automatically: the user
// has not looked at each skill, and a wrong source would let the next update
// overwrite it. The remaining skills are kept local only or walked through
// adoptScreen one by one.

type (
	// adoptPlan is how one skill will be adopted. Unresolved plans have no
	// source yet; reason says why.
	adoptPlan struct {
		request  install.AdoptRequest
		resolved bool
		reason   string
	}
	plansMsg       struct{ plans []adoptPlan }
	adoptedManyMsg struct {
		entries []lock.Entry
		errs    []error
	}
)

// adoptManyStep is the stage adoptManyScreen is in.
type adoptManyStep int

const (
	manyFinding adoptManyStep = iota
	manyReview
	manyRunning
	manyDone
)

type adoptManyScreen struct {
	env       *env
	installer *install.Installer
	found     []install.Found
	step      adoptManyStep
	spin      spinner.Model
	list      *pickList
	plans     []adoptPlan
	entries   []lock.Entry
	errs      []error
	queue     []install.Found // skills still needing a source
	current   *install.Found  // skill open in adoptScreen during the walk
	cancel    context.CancelFunc
}

func newAdoptManyScreen(screenEnv *env, installer *install.Installer, found []install.Found) *adoptManyScreen {
	return &adoptManyScreen{env: screenEnv, installer: installer, found: found, spin: newSpinner()}
}

func (s *adoptManyScreen) Title() string { return fmt.Sprintf("Manage %d skills", len(s.found)) }

func (s *adoptManyScreen) Help() string {
	switch s.step {
	case manyReview:
		return "↑/↓ move • enter adopt, then choose missing sources • l adopt, keep the rest local only • esc cancel"
	case manyDone:
		if len(s.queue) > 0 {
			return "enter choose missing sources • esc done"
		}
		return "enter done"
	}
	return ""
}

func (s *adoptManyScreen) Init() tea.Cmd {
	s.step = manyFinding
	ctx, cancel := context.WithCancel(s.env.ctx)
	s.cancel = cancel
	application, found := s.env.app, s.found
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		defer cancel()
		results := application.NewResolver().ResolveAll(ctx, found, app.AdoptOptions{IdenticalOnly: true})
		if ctx.Err() != nil {
			// Left the screen: the results are incomplete.
			return plansMsg{}
		}
		plans := make([]adoptPlan, len(found))
		for i, result := range results {
			plans[i] = adoptPlan{request: install.AdoptRequest{Found: found[i]}}
			if result.Err != nil {
				plans[i].reason = result.Err.Error()
			} else {
				plans[i].request, plans[i].resolved = result.Req, true
			}
		}
		return plansMsg{plans}
	}))
}

// Resume runs when adoptScreen returns during the walk. A skill that was not
// adopted means the user backed out or it failed: the walk stops, and the
// skill moves to the end of the queue so it does not block the others.
func (s *adoptManyScreen) Resume() tea.Cmd {
	if s.current == nil {
		return nil
	}
	found := *s.current
	s.current = nil
	entry, ok := s.installer.Lock.Get(found.Name)
	if !ok {
		s.queue = append(s.queue, found)
		return nil
	}
	s.entries = append(s.entries, entry)
	if len(s.queue) == 0 {
		return nil
	}
	return s.next()
}

func (s *adoptManyScreen) next() tea.Cmd {
	found := s.queue[0]
	s.queue = s.queue[1:]
	s.current = &found
	return push(newAdoptScreen(s.env, s.installer, found))
}

func (s *adoptManyScreen) reviewList() {
	items := make([]pickItem, 0, len(s.plans))
	for _, plan := range s.plans {
		item := pickItem{Title: plan.request.Found.Name, Badge: "needs a source", Desc: plan.reason}
		if plan.resolved {
			item.Badge = "identical"
			item.Desc = "from " + source.DisplayName(plan.request.Checkout.URL) + " • " + trackingLabel(plan.request.Tracking)
		}
		items = append(items, item)
	}
	s.list = newPickList(items, false)
}

// adopt adopts all resolved skills; unresolved ones are kept local only when
// local is set and queued for adoptScreen otherwise.
func (s *adoptManyScreen) adopt(local bool) tea.Cmd {
	s.step = manyRunning
	s.queue = nil
	var requests []install.AdoptRequest
	for _, plan := range s.plans {
		switch {
		case plan.resolved:
			requests = append(requests, plan.request)
		case local:
			requests = append(requests, install.AdoptRequest{Found: plan.request.Found})
		default:
			s.queue = append(s.queue, plan.request.Found)
		}
	}
	installer := s.installer
	return tea.Batch(s.spin.Tick, async(s, func() tea.Msg {
		adoption, err := installer.AdoptAll(requests)
		errs := adoption.Errors
		if err != nil {
			errs = append(errs, err)
		}
		return adoptedManyMsg{adoption.Entries, errs}
	}))
}

func (s *adoptManyScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		return tick(&s.spin, s.step == manyFinding || s.step == manyRunning, msg)
	case plansMsg:
		s.plans = msg.plans
		s.reviewList()
		s.step = manyReview
		return nil
	case adoptedManyMsg:
		s.entries, s.errs = msg.entries, msg.errs
		s.step = manyDone
		return nil
	case tea.KeyMsg:
		return s.key(msg)
	}
	return nil
}

func (s *adoptManyScreen) key(key tea.KeyMsg) tea.Cmd {
	switch s.step {
	case manyFinding:
		if key.String() == "esc" {
			s.cancel()
			return pop
		}
	case manyReview:
		if handled, cmd := s.list.Update(key); handled {
			return cmd
		}
		switch key.String() {
		case "esc":
			return pop
		case "enter":
			return s.adopt(false)
		case "l":
			return s.adopt(true)
		}
	case manyDone:
		return s.doneKey(key)
	}
	return nil
}

// doneKey walks through the skills that still need a source, or closes the
// screen.
func (s *adoptManyScreen) doneKey(key tea.KeyMsg) tea.Cmd {
	switch key.String() {
	case "enter":
		if len(s.queue) > 0 {
			return s.next()
		}
		return pop
	case "esc":
		return pop
	}
	return nil
}

func (s *adoptManyScreen) View() string {
	var builder strings.Builder
	fmt.Fprintf(&builder, "Manage %d skills with faehigkeiten (files stay as they are)\n\n", len(s.found))
	switch s.step {
	case manyFinding:
		builder.WriteString(spinLine(s.spin, "looking for the skills in known repositories (the first search indexes them and can take a minute)"))
	case manyRunning:
		builder.WriteString(spinLine(s.spin, "working"))
	case manyReview:
		builder.WriteString("Only sources identical to your copies are chosen automatically.\n\n")
		builder.WriteString(s.list.View(s.env.bodyWidth(), s.env.bodyHeight()-4))
	case manyDone:
		for _, entry := range s.entries {
			builder.WriteString(adoptedLine(entry))
			builder.WriteString("\n")
		}
		for _, err := range s.errs {
			builder.WriteString(errStyle.Render(err.Error()))
			builder.WriteString("\n")
		}
		if count := len(s.queue); count > 0 {
			fmt.Fprintf(&builder, "\n%s", warnStyle.Render(fmt.Sprintf("%d skill(s) still need a source; press enter to choose them one by one.", count)))
		}
	}
	return strings.TrimRight(builder.String(), "\n")
}
