package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
	"github.com/Joessst-Dev/faehigkeiten/internal/update"
)

const installLong = `Install skills from a source: "owner/repo" (GitHub), a git URL or a local directory.
Select skills by name or path, or use --all.

Without a source, install restores the skills of the lockfiles that have no
copy on disk, e.g. after cloning a project whose skill directories are not
committed: each one is fetched at its recorded commit for its agents. With
--frozen, a skill whose content differs from the recorded hash is not
restored.

Append @version to a skill to install an older version from the history of
its SKILL.md (see --versions). Such installs are pinned: check still reports
newer versions, but update leaves them alone. @latest installs the newest
version and removes the pin.

Tracking modes:
  version  compare the version in SKILL.md (default for versioned skills)
  hash     compare a content hash of the skill directory
  none     never check for updates (default for unversioned skills)`

const installExample = `  faehigkeiten install anthropics/skills pdf docx
  faehigkeiten install anthropics/skills --list
  faehigkeiten install anthropics/skills --list --favourites
  faehigkeiten install anthropics/skills pdf --versions
  faehigkeiten install anthropics/skills pdf@1.2.0
  faehigkeiten install ./my-skills my-skill --global --agent claude-code,codex --track hash
  faehigkeiten install --frozen`

// installFlags are the flags of the install command.
type installFlags struct {
	scope          scopeFlags
	agents         []string
	track          string
	ref            string
	all            bool
	force          bool
	listOnly       bool
	favouritesOnly bool
	versions       bool
	frozen         bool
}

func (f *installFlags) register(cmd *cobra.Command) {
	f.scope.register(cmd)
	cmd.Flags().StringSliceVarP(&f.agents, "agent", "a", nil, "target agents (comma separated, see `faehigkeiten agents`)")
	cmd.Flags().StringVarP(&f.track, "track", "t", "", "tracking mode: version, hash or none")
	cmd.Flags().StringVar(&f.ref, "ref", "", "branch or tag to install from")
	cmd.Flags().BoolVar(&f.all, "all", false, "install every skill in the source")
	cmd.Flags().BoolVarP(&f.force, "force", "f", false, "overwrite existing skill directories")
	cmd.Flags().BoolVarP(&f.listOnly, "list", "l", false, "list skills in the source without installing")
	cmd.Flags().BoolVar(&f.favouritesOnly, "favourites", false, "with --list, only show favourite skills")
	cmd.Flags().BoolVar(&f.versions, "versions", false, "list the versions of a skill without installing")
	cmd.Flags().BoolVar(&f.frozen, "frozen", false, "without a source, fail instead of restoring skills that differ from the lockfile")
	cmd.MarkFlagsMutuallyExclusive("all", "versions")
	cmd.MarkFlagsMutuallyExclusive("list", "versions")
}

// needsSource reports whether a flag is set that only works with a source.
func (f *installFlags) needsSource() bool {
	return f.listOnly || f.versions || f.all || f.favouritesOnly || f.force ||
		f.ref != "" || f.track != "" || len(f.agents) > 0
}

func newInstallCommand() *cobra.Command {
	var flags installFlags
	cmd := &cobra.Command{
		Use:     "install [<source> [skill[@version]...]]",
		Short:   "Install skills from a repository, or restore missing ones",
		Long:    installLong,
		Example: installExample,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInstall(cmd, args, &flags)
		},
	}
	flags.register(cmd)
	return cmd
}

func runInstall(cmd *cobra.Command, args []string, flags *installFlags) error {
	if len(args) == 0 {
		if flags.needsSource() {
			return errors.New("without a source, install restores missing skills and only takes --frozen, --global and --project")
		}
		return restoreMissing(cmd, flags.scope, flags.frozen)
	}
	if flags.frozen {
		return errors.New("--frozen is only used without a source, to restore missing skills")
	}
	if flags.favouritesOnly && !flags.listOnly {
		return errors.New("--favourites needs --list")
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	loaded, err := application.Load(cmd.Context(), args[0], flags.ref, true)
	if err != nil {
		return err
	}
	checkout, skills := loaded.Checkout, loaded.Skills
	if flags.listOnly {
		if flags.favouritesOnly {
			skills = slices.DeleteFunc(skills, func(listed skill.Skill) bool {
				return !application.Config.IsFavourite(checkout.URL, listed.Path)
			})
		}
		warnSkipped(cmd.ErrOrStderr(), loaded.Invalid)
		printSkills(cmd.OutOrStdout(), skills)
		return nil
	}
	selectors := parseSelectors(args[1:])
	if flags.versions {
		return printInstallVersions(cmd, application, loaded, selectors.names, selectors.pins)
	}
	selection, err := selectInstallSkills(loaded, selectors, flags.all)
	if err != nil {
		return err
	}
	if flags.all {
		warnSkipped(cmd.ErrOrStderr(), loaded.Invalid)
	}
	return installSelected(cmd, application, checkout, selection.skills, selection.pins, flags)
}

// printInstallVersions lists the versions of the one skill named with
// --versions.
func printInstallVersions(cmd *cobra.Command, application *app.App, loaded app.LoadedSource, names, pins []string) error {
	if len(names) != 1 || pins[0] != "" {
		return errors.New("--versions needs exactly one skill name")
	}
	checkout := loaded.Checkout
	selected, err := loaded.Select(names)
	if err != nil {
		return err
	}
	// The resolved ref shares the history installs use.
	versions, err := application.Versions(cmd.Context(), checkout.URL, checkout.Ref, selected[0].Path, true)
	if err != nil {
		return err
	}
	printVersions(cmd.OutOrStdout(), versions)
	return nil
}

// installSelection is the skills to install with the version selector of
// each.
type installSelection struct {
	skills []skill.Skill
	pins   []string
}

// selectInstallSkills returns the skills of loaded to install and their
// version selectors: every skill with all, else the ones selectors name.
func selectInstallSkills(loaded app.LoadedSource, selectors skillSelectors, all bool) (installSelection, error) {
	if all {
		if selectors.pinned() {
			return installSelection{}, errors.New("--all cannot be combined with @version")
		}
		allSkillPins, err := allPins(loaded, selectors.names, selectors.pins)
		if err != nil {
			return installSelection{}, err
		}
		return installSelection{skills: loaded.Skills, pins: allSkillPins}, nil
	}
	if len(selectors.names) == 0 {
		return installSelection{}, fmt.Errorf("name the skills to install or pass --all (use --list to see %d available skills)", len(loaded.Skills))
	}
	selected, err := loaded.Select(selectors.names)
	if err != nil {
		return installSelection{}, err
	}
	return installSelection{skills: selected, pins: selectors.pins}, nil
}

// installSelected installs the selected skills of checkout at the versions in
// pins into the target of flags and saves the lockfile.
func installSelected(cmd *cobra.Command, application *app.App, checkout *source.Checkout, selected []skill.Skill, pins []string, flags *installFlags) error {
	tracking, err := parseTrack(flags.track)
	if err != nil {
		return err
	}
	target, err := flags.scope.target(application)
	if err != nil {
		return err
	}
	targetAgents, err := agentTargets(application, target, flags.agents)
	if err != nil {
		return err
	}
	installer, err := application.Installer(target)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	refreshed := false
	for i, selectedSkill := range selected {
		version := pins[i]
		request, err := application.Prepare(cmd.Context(), installer, checkout, selectedSkill, app.Selector{Version: version}, !refreshed)
		if err != nil {
			return err
		}
		// The history only needs updating once per source, which
		// resolving a version does; keeping a pin does not.
		refreshed = refreshed || (version != "" && version != app.Latest)
		request.Agents, request.Tracking, request.Force = targetAgents, tracking, flags.force
		applyTracking(cmd.ErrOrStderr(), &request, selectedSkill, version)
		warnLenient(cmd.ErrOrStderr(), request.Skill)
		entry, err := installer.Install(request)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "installed %s (%s) for %s\n", entry.Name, install.Describe(entry), strings.Join(entry.Agents, ", "))
	}
	return installer.Lock.Save()
}

// restoreMissing installs the skills of the target's lockfiles that have no
// copy on disk.
func restoreMissing(cmd *cobra.Command, scope scopeFlags, frozen bool) error {
	opened, err := scope.open()
	if err != nil {
		return err
	}
	application, installer := opened.app, opened.installer
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	printNotes(errOut, installer)
	missing := app.Missing(installer)
	if len(missing) == 0 {
		fmt.Fprintln(out, "every skill in the lockfile is installed")
		if len(installer.Lock.Changed()) == 0 {
			return nil
		}
		// Share what an earlier run could not.
		return installer.Lock.Save()
	}
	failed := 0
	for _, entry := range missing {
		restored, err := application.Restore(cmd.Context(), installer, entry, frozen)
		if err != nil {
			failed++
			fmt.Fprintf(errOut, "skipping %v\n", err)
			continue
		}
		fmt.Fprintf(out, "restored %s (%s) for %s\n", restored.Name, install.Describe(restored), strings.Join(restored.Agents, ", "))
	}
	if err := installer.Lock.Save(); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d skill(s) could not be restored", failed, len(missing))
	}
	return nil
}

// printNotes prints what syncing with the skills CLI's lockfile changed.
func printNotes(out io.Writer, installer *install.Installer) {
	if installer.Shared == nil {
		return
	}
	for _, note := range installer.Shared.Notes {
		fmt.Fprintln(out, "note:", note)
	}
}

// missingHint tells the user how to restore skills that are not on disk and
// to record changes an earlier run could not write to the skills CLI's
// lockfile.
func missingHint(out io.Writer, installer *install.Installer, scope scopeFlags) {
	if missingCount := len(app.Missing(installer)); missingCount > 0 {
		fmt.Fprintf(out, "%d skill(s) not on disk; run \"faehigkeiten install%s\" to restore them\n", missingCount, scope.args())
	}
	if unsharedCount := len(installer.Lock.Unshared); unsharedCount > 0 && installer.Shared != nil {
		fmt.Fprintf(out, "%d change(s) not yet in %s; run \"faehigkeiten install%s\" to record them\n", unsharedCount, filepath.Base(installer.Shared.Path), scope.args())
	}
}

// skillSelectors are parsed skill[@version] arguments: the names and the
// version selector of each.
type skillSelectors struct {
	names []string
	pins  []string
}

// parseSelectors splits skill[@version] arguments into names and version
// selectors.
func parseSelectors(args []string) skillSelectors {
	selectors := skillSelectors{names: make([]string, len(args)), pins: make([]string, len(args))}
	for i, arg := range args {
		selectors.names[i], selectors.pins[i] = app.SplitVersion(arg)
	}
	return selectors
}

// pinned reports whether any of the selectors selects a specific version.
func (s skillSelectors) pinned() bool {
	return slices.ContainsFunc(s.pins, func(pin string) bool { return pin != "" && pin != app.Latest })
}

// parseTrack parses an optional --track value; empty means not given.
func parseTrack(value string) (lock.Tracking, error) {
	if value == "" {
		return "", nil
	}
	return lock.ParseTracking(value)
}

// applyTracking falls back to hash tracking in request when selectedSkill has
// no version and tells the user when a pin or that fallback overrides the
// requested tracking; version is the version selector of selectedSkill.
func applyTracking(out io.Writer, request *install.Request, selectedSkill skill.Skill, version string) {
	if request.Pinned {
		if version == "" {
			fmt.Fprintf(out, "%s is %s and stays there (install %s@latest to unpin it)\n", selectedSkill.Name, install.PinLabel(request.Skill.Version), selectedSkill.Name)
		}
		if request.Tracking != "" && request.Tracking != lock.TrackVersion {
			fmt.Fprintf(out, "%s is pinned, using version tracking\n", selectedSkill.Name)
		}
		return
	}
	if request.Tracking == lock.TrackVersion && !selectedSkill.HasVersion() {
		request.Tracking = lock.TrackHash
		fmt.Fprintf(out, "%s has no version, using hash tracking\n", selectedSkill.Name)
	}
}

// warnSkipped tells that the skills in invalid are skipped because their
// SKILL.md could not be parsed.
func warnSkipped(out io.Writer, invalid []skill.Invalid) {
	for _, skipped := range invalid {
		fmt.Fprintf(out, "warning: skipping %s\n", skipped)
	}
}

// warnLenient tells that the SKILL.md of installed, a skill being installed,
// is not valid YAML and was read leniently.
func warnLenient(out io.Writer, installed skill.Skill) {
	if installed.Lenient != "" {
		fmt.Fprintf(out, "warning: %s: %s\n", installed.Name, installed.LenientWarning("its SKILL.md"))
	}
}

// newTable returns a tabwriter for a table on out with its header written.
func newTable(out io.Writer, header string) *tabwriter.Writer {
	table := tabwriter.NewWriter(out, 0, 2, 2, ' ', 0)
	fmt.Fprintln(table, header)
	return table
}

func printSkills(out io.Writer, skills []skill.Skill) {
	table := newTable(out, "NAME\tVERSION\tLICENSE\tPATH\tDESCRIPTION")
	for _, listed := range skills {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", listed.Name, dash(listed.Version), licenseColumn(listed.License.Label()), listed.Path, truncate(listed.Description, 70))
	}
	table.Flush()
}

// allPins maps the version selectors given with --all (only @latest is
// allowed there) to every skill, so naming pdf@latest unpins pdf.
func allPins(loaded app.LoadedSource, names, versions []string) ([]string, error) {
	latest := map[string]bool{}
	for i, name := range names {
		if versions[i] != app.Latest {
			continue
		}
		named, err := loaded.Select([]string{name})
		if err != nil {
			return nil, err
		}
		latest[named[0].Path] = true
	}
	out := make([]string, len(loaded.Skills))
	for i, listed := range loaded.Skills {
		if latest[listed.Path] {
			out[i] = app.Latest
		}
	}
	return out, nil
}

// printVersions lists versions and marks the one at the tip of the ref.
func printVersions(out io.Writer, versions []source.Version) {
	table := newTable(out, "VERSION\tCOMMIT\tDATE")
	for _, version := range versions {
		latest := ""
		if version.Latest {
			latest = "\t(latest)"
		}
		fmt.Fprintf(table, "%s\t%s\t%s%s\n", version.Version, source.ShortCommit(version.Commit), version.Date.Format(time.DateOnly), latest)
	}
	table.Flush()
}

func licenseColumn(label string) string { return dash(truncate(label, 20)) }

func dash(value string) string {
	if value == "" {
		return "-"
	}
	return value
}

func truncate(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxRunes {
		return string(runes[:maxRunes-1]) + "…"
	}
	return text
}

func newListCommand() *cobra.Command {
	var (
		scope          scopeFlags
		favouritesOnly bool
		bundle         string
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List installed skills",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runList(cmd, scope, favouritesOnly, bundle)
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&favouritesOnly, "favourites", false, "only show favourite skills")
	cmd.Flags().StringVar(&bundle, "bundle", "", "only show skills installed from this bundle")
	return cmd
}

func runList(cmd *cobra.Command, scope scopeFlags, favouritesOnly bool, bundle string) error {
	opened, err := scope.open()
	if err != nil {
		return err
	}
	application, installer := opened.app, opened.installer
	out := cmd.OutOrStdout()
	entries, found := installer.Lock.Skills, installer.Unmanaged()
	if favouritesOnly {
		// Unmanaged skills have no source and cannot be favourites.
		entries = slices.DeleteFunc(slices.Clone(entries), func(entry lock.Entry) bool {
			return !application.Config.IsFavourite(entry.Source, entry.Path)
		})
		found = nil
		if len(entries) == 0 {
			fmt.Fprintln(out, "no favourite skills installed")
			return nil
		}
	}
	if bundle != "" {
		// Unmanaged skills were not installed from a bundle.
		entries = slices.DeleteFunc(slices.Clone(entries), func(entry lock.Entry) bool { return !inBundle(entry.Bundles, bundle) })
		found = nil
		if len(entries) == 0 {
			fmt.Fprintf(out, "no skills of bundle %s installed\n", bundle)
			return nil
		}
	}
	foreign := installer.Lock.Foreign
	if favouritesOnly || bundle != "" {
		foreign = nil
	}
	printNotes(cmd.ErrOrStderr(), installer)
	if len(entries) == 0 && len(found) == 0 && len(foreign) == 0 {
		fmt.Fprintln(out, "no skills installed")
		missingHint(out, installer, scope)
		return nil
	}
	if err := printInstalled(out, installer, entries, foreign, found); err != nil {
		return err
	}
	missingHint(out, installer, scope)
	return nil
}

// printInstalled prints the table of the list command: managed skills, then
// skills only the skills CLI records, then unmanaged ones.
func printInstalled(out io.Writer, installer *install.Installer, entries []lock.Entry, foreign []lock.Foreign, found []install.Found) error {
	table := newTable(out, "NAME\tTRACKING\tLICENSE\tAGENTS\tBUNDLES\tSOURCE")
	for _, entry := range entries {
		tracking := install.Describe(entry)
		if installer.Missing(entry) {
			tracking = "missing"
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", entry.Name, tracking, licenseColumn(install.License(entry).Label()), strings.Join(entry.Agents, ","), bundlesColumn(entry.Bundles), source.DisplayName(entry.Source))
	}
	for _, foreignSkill := range foreign {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", foreignSkill.Name, "skills CLI only", "-", "-", "-", dash(foreignSkill.Source))
	}
	for _, unmanaged := range found {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\n", unmanaged.Name, "not managed", licenseColumn(unmanaged.License().Label()), strings.Join(unmanaged.Agents, ","), "-", "-")
	}
	return table.Flush()
}

func newLicenseCommand() *cobra.Command {
	var (
		scope scopeFlags
		ref   string
	)
	cmd := &cobra.Command{
		Use:   "license [source] <skill>",
		Short: "Show the license of a skill",
		Long: `Print the license of an installed skill, or with a source, of a skill in
that source. The license is the license file of the skill, or of its
repository when the skill has none, or else the license field of its
SKILL.md.`,
		Example: `  faehigkeiten license pdf
  faehigkeiten license anthropics/skills pdf`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			application, err := app.New()
			if err != nil {
				return err
			}
			text, err := licenseText(cmd, application, args, scope, ref)
			if err != nil {
				return err
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
	scope.register(cmd)
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	return cmd
}

// licenseText returns the license text the license command prints: of a skill
// in a source with two arguments, else of an installed skill.
func licenseText(cmd *cobra.Command, application *app.App, args []string, scope scopeFlags, ref string) (string, error) {
	if len(args) == 2 {
		if scope.global || scope.project != "" {
			return "", errors.New("--global and --project select installed skills; they cannot be used with a source")
		}
		return application.SkillLicenseText(cmd.Context(), args[0], ref, args[1])
	}
	if ref != "" {
		return "", errors.New("--ref needs a source")
	}
	installer, err := scope.installer(application)
	if err != nil {
		return "", err
	}
	name := args[0]
	if entry, ok := installer.Lock.Get(name); ok {
		license, err := application.EntryLicenseText(cmd.Context(), installer, entry)
		if license.Note != "" {
			fmt.Fprintln(cmd.ErrOrStderr(), "note: "+license.Note)
		}
		return license.Text, wrapSkillError(name, err)
	}
	unmanaged, ok := unmanagedNamed(installer, name)
	if !ok {
		return "", errNotInstalled(name)
	}
	text, err := app.FoundLicenseText(unmanaged)
	return text, wrapSkillError(name, err)
}

// wrapSkillError prefixes a non-nil err with the name of the skill it is about.
func wrapSkillError(name string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", name, err)
}

// unmanagedNamed returns the unmanaged skill of installer's target with the
// given name.
func unmanagedNamed(installer *install.Installer, name string) (install.Found, bool) {
	found := installer.Unmanaged()
	index := slices.IndexFunc(found, func(candidate install.Found) bool { return candidate.Name == name })
	if index < 0 {
		return install.Found{}, false
	}
	return found[index], true
}

const previewLong = `Print a skill's details, the files installing it copies and its SKILL.md.
With --all every file is printed, with --file only the one given. Control
characters and terminal escape sequences are replaced, file names with them
are shown quoted, and binary files are not printed.

With a source, the skill is shown as installing it into the target gives it:
when the target has it pinned, at the pinned version. Without a source the
installed copy of a skill is shown.`

const previewExample = `  faehigkeiten preview anthropics/skills pdf
  faehigkeiten preview anthropics/skills pdf --all
  faehigkeiten preview anthropics/skills pdf --file scripts/fill_form.py
  faehigkeiten preview pdf`

// previewFlags are the flags of the preview command.
type previewFlags struct {
	scope scopeFlags
	ref   string
	file  string
	all   bool
}

func newPreviewCommand() *cobra.Command {
	var flags previewFlags
	cmd := &cobra.Command{
		Use:     "preview [source] <skill[@version]>",
		Short:   "Show a skill and its files before installing it",
		Long:    previewLong,
		Example: previewExample,
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPreview(cmd, args, &flags)
		},
	}
	flags.scope.register(cmd)
	cmd.Flags().StringVar(&flags.ref, "ref", "", "branch or tag of the source")
	cmd.Flags().StringVar(&flags.file, "file", "", "print only this file of the skill (a path from the file list)")
	cmd.Flags().BoolVar(&flags.all, "all", false, "print every file of the skill")
	cmd.MarkFlagsMutuallyExclusive("file", "all")
	return cmd
}

func runPreview(cmd *cobra.Command, args []string, flags *previewFlags) error {
	application, err := app.New()
	if err != nil {
		return err
	}
	preview, err := loadPreview(cmd.Context(), application, args, flags)
	if err != nil {
		return err
	}
	if note := preview.Note(); note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "note: "+note)
	}
	if flags.file != "" {
		return printPreviewFile(cmd, preview, flags.file)
	}
	return printPreview(cmd.OutOrStdout(), preview, flags.all)
}

// loadPreview returns the preview of a skill in a source with two arguments,
// else of an installed skill.
func loadPreview(ctx context.Context, application *app.App, args []string, flags *previewFlags) (app.Preview, error) {
	if len(args) == 2 {
		// The target decides whether a pin is kept, and the source and
		// its history are fetched first, as when installing.
		installer, err := flags.scope.installer(application)
		if err != nil {
			return app.Preview{}, err
		}
		name, version := app.SplitVersion(args[1])
		return application.PreviewSkill(ctx, installer, args[0], flags.ref, name, app.Selector{Version: version}, true)
	}
	if flags.ref != "" {
		return app.Preview{}, errors.New("--ref needs a source")
	}
	installer, err := flags.scope.installer(application)
	if err != nil {
		return app.Preview{}, err
	}
	name := args[0]
	installed, err := installedSkill(installer, name)
	if err != nil {
		return app.Preview{}, err
	}
	preview, err := app.PreviewInstalled(installer, installed)
	if err != nil {
		return app.Preview{}, fmt.Errorf("%s: %w", name, err)
	}
	return preview, nil
}

// installedSkill returns the lockfile entry of the skill with the given name,
// or else the unmanaged skill with that name.
func installedSkill(installer *install.Installer, name string) (any, error) {
	if entry, ok := installer.Lock.Get(name); ok {
		return entry, nil
	}
	if unmanaged, ok := unmanagedNamed(installer, name); ok {
		return unmanaged, nil
	}
	return nil, errNotInstalled(name)
}

// printPreview prints the details and files of preview, then its SKILL.md, or
// with all every file.
func printPreview(out io.Writer, preview app.Preview, all bool) error {
	printPreviewDetails(out, preview)
	printPreviewFileList(out, preview)
	for _, file := range preview.Files {
		if !all && file.Path != skill.FileName {
			continue
		}
		fmt.Fprintf(out, "\n==> %s <==\n", file.Display())
		printPreviewContent(out, preview, file)
	}
	return nil
}

// printPreviewDetails prints the name, description, version, license and
// origin of the skill of preview.
func printPreviewDetails(out io.Writer, preview app.Preview) {
	previewed := preview.Skill
	version, license := previewed.Version, previewed.License.Label()
	if version == "" {
		version = "-"
	}
	if license == "" {
		license = "-"
	}
	fmt.Fprintf(out, "name:        %s\n", previewed.Name)
	if previewed.Description != "" {
		fmt.Fprintf(out, "description: %s\n", previewed.Description)
	}
	fmt.Fprintf(out, "version:     %s\nlicense:     %s\nfrom:        %s\n\n", version, license, preview.Origin)
}

// printPreviewFileList prints the files of preview with their sizes and warns
// about file names with control characters.
func printPreviewFileList(out io.Writer, preview app.Preview) {
	fmt.Fprintf(out, "%s:\n", preview.Summary())
	width, unprintable := 0, 0
	for _, file := range preview.Files {
		width = max(width, len(app.FormatSize(file.Size)))
	}
	for _, file := range preview.Files {
		mark := ""
		if file.Unprintable() {
			mark, unprintable = "  (unprintable name)", unprintable+1
		}
		fmt.Fprintf(out, "  %*s  %s%s\n", width, app.FormatSize(file.Size), file.Display(), mark)
	}
	if unprintable > 0 {
		fmt.Fprintf(out, "warning: %d file(s) with control characters in the name, shown quoted; they are installed too\n", unprintable)
	}
}

// printPreviewContent prints the text of one file of preview, or why it is
// not shown.
func printPreviewContent(out io.Writer, preview app.Preview, file skill.File) {
	content, err := preview.Read(file.Path)
	switch {
	case err != nil:
		fmt.Fprintf(out, "(cannot be read: %v)\n", err)
		return
	case content.Binary:
		fmt.Fprintf(out, "(binary, %s, not shown)\n", app.FormatSize(content.Size))
		return
	}
	fmt.Fprint(out, content.Text)
	if content.Truncated {
		fmt.Fprintf(out, "(truncated: only the first %s of %s are shown)\n", app.FormatSize(skill.MaxPreviewSize), app.FormatSize(content.Size))
	}
}

// printPreviewFile prints the text of one file of preview.
func printPreviewFile(cmd *cobra.Command, preview app.Preview, file string) error {
	// Unprintable names can be given as the file list shows them, quoted.
	file = strings.TrimPrefix(filepath.ToSlash(file), "./")
	index := slices.IndexFunc(preview.Files, func(candidate skill.File) bool {
		return candidate.Path == file || candidate.Display() == file
	})
	if index < 0 {
		return fmt.Errorf("%s has no file %s; it has: %s", preview.Skill.Name, skill.File{Path: file}.Display(), strings.Join(previewPaths(preview), ", "))
	}
	file = preview.Files[index].Path
	content, err := preview.Read(file)
	switch {
	case err != nil:
		return err
	case content.Binary:
		return fmt.Errorf("%s is a binary file (%s)", preview.Files[index].Display(), app.FormatSize(content.Size))
	case content.Truncated:
		fmt.Fprintf(cmd.ErrOrStderr(), "note: only the first %s of %s are shown\n", app.FormatSize(skill.MaxPreviewSize), app.FormatSize(content.Size))
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), content.Text)
	return err
}

func previewPaths(preview app.Preview) []string {
	out := make([]string, len(preview.Files))
	for i, file := range preview.Files {
		out[i] = file.Display()
	}
	return out
}

func newCheckCommand() *cobra.Command {
	var (
		scope    scopeFlags
		exitCode bool
	)
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check tracked skills for updates",
		Long: `Check tracked skills for updates. Skills whose installed files were edited
locally are flagged, because updating them overwrites those edits.

Exits with status 1 if any skill could not be checked.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opened, err := scope.open()
			if err != nil {
				return err
			}
			application, installer := opened.app, opened.installer
			printNotes(cmd.ErrOrStderr(), installer)
			missingHint(cmd.ErrOrStderr(), installer, scope)
			statuses := update.Check(cmd.Context(), application.Sources, installer)
			available, failed := printStatuses(cmd.OutOrStdout(), statuses)
			switch {
			case failed > 0:
				return ExitError{Code: 1}
			case available > 0 && exitCode:
				return ExitError{Code: 10}
			}
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "exit with status 10 when updates are available")
	return cmd
}

// printStatuses renders update statuses and returns how many updates are
// available and how many checks failed.
func printStatuses(out io.Writer, statuses []update.Status) (available, failed int) {
	if len(statuses) == 0 {
		fmt.Fprintln(out, "no tracked skills")
		return 0, 0
	}
	table := newTable(out, "NAME\tTRACKING\tINSTALLED\tLATEST\tSTATUS")
	for _, status := range statuses {
		switch {
		case status.Err != nil:
			failed++
		case status.Updatable():
			// Pinned skills are not updated, so they don't count as available.
			available++
		}
		current, latest := status.Current, status.Latest
		if status.Entry.Tracking == lock.TrackHash {
			current, latest = skill.ShortHash(current), skill.ShortHash(latest)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", status.Entry.Name, status.Entry.Tracking, dash(current), dash(latest), statusColumn(status))
	}
	table.Flush()
	return available, failed
}

// statusColumn renders the STATUS column of the check table.
func statusColumn(status update.Status) string {
	if status.Err != nil {
		return "error: " + status.Err.Error()
	}
	return describeStatus(status)
}

// describeStatus renders the notes of a status as "first (rest, …)".
func describeStatus(status update.Status) string {
	notes := status.Notes()
	if status.Updatable() && status.Modified {
		notes = append(notes, "updating overwrites your changes")
	}
	if len(notes) == 1 {
		return notes[0]
	}
	return notes[0] + " (" + strings.Join(notes[1:], ", ") + ")"
}

// errNotInstalled reports a skill missing from the lockfile of the target.
func errNotInstalled(name string) error {
	return fmt.Errorf("skill %s is not installed in this target", name)
}

func newUpdateCommand() *cobra.Command {
	var (
		scope scopeFlags
		force bool
		unpin bool
	)
	cmd := &cobra.Command{
		Use:   "update [skill...]",
		Short: "Update tracked skills (all with available updates by default)",
		Long: `Update tracked skills. Skills whose installed files were edited locally are
skipped with a warning unless --force is given, which overwrites the edits.

Skills installed at a specific version are pinned and skipped. --unpin removes
the pin of the named skills and updates them to the latest version.

Exits with status 1 if any skill could not be checked or updated.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runUpdate(cmd, args, scope, unpin, force)
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVarP(&force, "force", "f", false, "also update skills with local changes, overwriting them")
	cmd.Flags().BoolVar(&unpin, "unpin", false, "unpin the named skills and update them to the latest version")
	return cmd
}

func runUpdate(cmd *cobra.Command, args []string, scope scopeFlags, unpin, force bool) error {
	opened, err := scope.open()
	if err != nil {
		return err
	}
	application, installer := opened.app, opened.installer
	printNotes(cmd.ErrOrStderr(), installer)
	missingHint(cmd.ErrOrStderr(), installer, scope)
	if unpin && len(args) == 0 {
		return errors.New("--unpin needs the names of the skills to unpin")
	}
	for _, name := range args {
		if _, ok := installer.Lock.Get(name); !ok {
			return errNotInstalled(name)
		}
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	updated, failed, unpinned := 0, 0, 0
	for _, status := range update.Check(cmd.Context(), application.Sources, installer) {
		if len(args) > 0 && !slices.Contains(args, status.Entry.Name) {
			continue
		}
		switch updateOne(out, errOut, installer, status, unpin, force) {
		case resultUpdated:
			updated++
		case resultUnpinned:
			unpinned++
		case resultFailed:
			failed++
		}
	}
	if updated+unpinned > 0 {
		if err := installer.Lock.Save(); err != nil {
			return err
		}
	}
	if updated == 0 && unpinned == 0 && failed == 0 {
		fmt.Fprintln(out, "nothing to update")
	}
	if failed > 0 {
		return ExitError{Code: 1}
	}
	return nil
}

// updateResult is what updateOne did with a skill.
type updateResult int

const (
	resultSkipped updateResult = iota
	resultUpdated
	resultUnpinned
	resultFailed
)

// updateOne updates or unpins the skill of status as the flags of the update
// command ask, reporting on out and errOut.
func updateOne(out, errOut io.Writer, installer *install.Installer, status update.Status, unpin, force bool) updateResult {
	if status.Err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", status.Entry.Name, status.Err)
		return resultFailed
	}
	if status.Entry.Pinned && !unpin {
		if status.Available {
			fmt.Fprintf(errOut, "skipping %s: %s (use --unpin to update it)\n", status.Entry.Name, install.PinLabel(status.Entry.Version))
		}
		return resultSkipped
	}
	changes := status.Updatable() || (status.Entry.Pinned && status.UnpinChanges())
	if !changes && !status.Entry.Pinned {
		return resultSkipped
	}
	if changes && status.Modified && !force {
		fmt.Fprintf(errOut, "warning: skipping %s: it was modified locally and updating would overwrite your changes (use --force)\n", status.Entry.Name)
		return resultSkipped
	}
	var (
		entry lock.Entry
		err   error
	)
	if status.Entry.Pinned {
		var unpinned update.Unpinned
		unpinned, err = update.Unpin(installer, status)
		entry = unpinned.Entry
		if err == nil && !unpinned.Reinstalled {
			fmt.Fprintf(out, "unpinned %s (already at the latest version %s)\n", entry.Name, entry.Version)
			return resultUnpinned
		}
	} else {
		entry, err = update.Apply(installer, status)
	}
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", status.Entry.Name, err)
		return resultFailed
	}
	if status.Modified {
		fmt.Fprintf(errOut, "warning: overwrote local changes to %s\n", entry.Name)
	}
	fmt.Fprintf(out, "updated %s (%s)\n", entry.Name, install.Describe(entry))
	return resultUpdated
}

func newRemoveCommand() *cobra.Command {
	var scope scopeFlags
	cmd := &cobra.Command{
		Use:     "remove <skill...>",
		Aliases: []string{"rm", "uninstall"},
		Short:   "Remove installed skills",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opened, err := scope.open()
			if err != nil {
				return err
			}
			installer := opened.installer
			for _, name := range args {
				if err := installer.Uninstall(name); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "removed", name)
			}
			return installer.Lock.Save()
		},
	}
	scope.register(cmd)
	return cmd
}

func newInitCommand() *cobra.Command {
	var (
		scope      scopeFlags
		skillsLock bool
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Create an empty lockfile",
		Long: `Create an empty lockfile in the project (or the global scope with --global),
so it can be committed before any skill is installed. Once created, the
lockfile is kept even when its last skill is removed.

With --skills-lock, also create the lockfile of the skills CLI ("npx skills"):
skills-lock.json in the project, or its global .skill-lock.json. faehigkeiten
keeps that lockfile in step with its own from then on, so a team can use
either tool. The skills faehigkeiten already manages are recorded in it, also
when the file exists already.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runInit(cmd, scope, skillsLock)
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&skillsLock, "skills-lock", false, "also create the lockfile of the skills CLI (npx skills) and keep it in step")
	return cmd
}

func runInit(cmd *cobra.Command, scope scopeFlags, skillsLock bool) error {
	opened, err := scope.open()
	if err != nil {
		return err
	}
	application, installer := opened.app, opened.installer
	out := cmd.OutOrStdout()
	if skillsLock {
		if err := initSkillsLock(out, application, installer); err != nil {
			return err
		}
	}
	err = installer.Lock.Init()
	if errors.Is(err, fs.ErrExist) {
		if !skillsLock {
			fmt.Fprintf(out, "%s already exists\n", installer.Lock.Path())
		}
		return nil
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "created", installer.Lock.Path())
	if adoptable := len(installer.Adoptable()); adoptable > 0 {
		fmt.Fprintf(out, "%d unmanaged skill(s) found; run \"faehigkeiten adopt --all%s\" to manage them\n", adoptable, scope.args())
	}
	return nil
}

// initSkillsLock creates the skills CLI's lockfile of installer's target,
// attaches it and writes the installed skills to it.
func initSkillsLock(out io.Writer, application *app.App, installer *install.Installer) error {
	sharedPath := install.SharedPath(installer.Target)
	kind := skillslock.Project
	if installer.Target.Scope == agent.ScopeGlobal {
		kind = skillslock.Global
	}
	switch err := skillslock.Create(sharedPath, kind); {
	case errors.Is(err, fs.ErrExist):
		fmt.Fprintf(out, "%s already exists\n", sharedPath)
	case err != nil:
		return err
	default:
		fmt.Fprintln(out, "created", sharedPath)
	}
	if installer.Shared == nil {
		shared, err := installer.AttachShared(sharedPath, application.DefaultAgents(installer.Target))
		if err != nil {
			return err
		}
		shared.TreeHash = application.Sources.TreeHash
	}
	// Attaching marked the skills it does not record yet for sharing.
	changedCount := len(installer.Lock.Changed())
	if changedCount == 0 {
		return nil
	}
	if err := installer.Lock.Save(); err != nil {
		return err
	}
	fmt.Fprintf(out, "recorded %d skill(s) in %s\n", changedCount, filepath.Base(sharedPath))
	return nil
}

const trackLong = `Change the tracking mode of installed skills. No files are reinstalled: the
recorded content hash is kept, so local edits are still detected, and the
version is the recorded one or else read from the installed copy. When the
installed copy has no version, the source is fetched: if upstream declares
one, the skill is tracked from 0.0.0, so any upstream version is offered as
an update. Skills that were untracked use their installed content as the
baseline. The next check compares against the new mode.

Pinned skills always use version tracking; unpin them first with
"faehigkeiten update <skill> --unpin". If a named skill cannot switch,
nothing is changed. With --all, skills that cannot switch are skipped and
reported, the others are saved, and the exit status is 1.`

func newTrackCommand() *cobra.Command {
	var (
		scope scopeFlags
		all   bool
	)
	cmd := &cobra.Command{
		Use:   "track <version|hash|none> [skill...]",
		Short: "Change how installed skills are checked for updates",
		Long:  trackLong,
		Example: `  faehigkeiten track hash pdf
  faehigkeiten track version --all
  faehigkeiten track none my-notes`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runTrack(cmd, args, scope, all)
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&all, "all", false, "change every installed skill")
	return cmd
}

func runTrack(cmd *cobra.Command, args []string, scope scopeFlags, all bool) error {
	if all == (len(args) > 1) {
		return errors.New("name the skills to change or use --all")
	}
	mode, err := lock.ParseTracking(args[0])
	if err != nil {
		return err
	}
	opened, err := scope.open()
	if err != nil {
		return err
	}
	application, installer := opened.app, opened.installer
	names, err := trackNames(installer, args[1:], all)
	if err != nil {
		return err
	}
	// Every skill is switched before anything is reported, so an
	// error for a named skill leaves the lockfile unsaved and nothing
	// claimed as done.
	outcome, err := retrackSkills(cmd, application, installer, names, mode, all)
	if err != nil {
		return err
	}
	var saveErr error
	if outcome.changed {
		saveErr = installer.Lock.Save()
	}
	if saveErr != nil && !errors.Is(saveErr, lock.ErrNotShared) {
		return saveErr
	}
	for _, line := range outcome.lines {
		fmt.Fprintln(cmd.OutOrStdout(), line)
	}
	if saveErr != nil {
		return saveErr // changed, but not yet in the skills CLI's lockfile
	}
	if outcome.skipped > 0 {
		return fmt.Errorf("%d of %d skill(s) could not switch to %s tracking", outcome.skipped, len(names), mode)
	}
	return nil
}

// trackNames returns the skills the track command switches: every managed
// skill with all, else the named ones without duplicates.
func trackNames(installer *install.Installer, named []string, all bool) ([]string, error) {
	var names []string
	for _, name := range named {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	if !all {
		return names, nil
	}
	if len(installer.Lock.Skills) == 0 {
		return nil, fmt.Errorf("no managed skills in this target (see \"faehigkeiten adopt\")")
	}
	for _, entry := range installer.Lock.Skills {
		names = append(names, entry.Name)
	}
	return names, nil
}

// trackOutcome is what retrackSkills did: the lines to report, whether any
// entry changed and how many skills were skipped.
type trackOutcome struct {
	lines   []string
	changed bool
	skipped int
}

// retrackSkills switches the named skills to mode in the lockfile, without
// saving it. With all, a skill that cannot switch is skipped and reported on
// stderr; otherwise its error is returned.
func retrackSkills(cmd *cobra.Command, application *app.App, installer *install.Installer, names []string, mode lock.Tracking, all bool) (trackOutcome, error) {
	retracker := application.NewRetracker(installer)
	var outcome trackOutcome
	for _, name := range names {
		previous, ok := installer.Lock.Get(name)
		if !ok {
			return trackOutcome{}, errNotInstalled(name)
		}
		if previous.Tracking == mode {
			outcome.lines = append(outcome.lines, fmt.Sprintf("%s already uses %s tracking", name, mode))
			continue
		}
		retracked, err := retracker.Retracked(cmd.Context(), previous, mode)
		switch {
		case err != nil && !all:
			return trackOutcome{}, err
		case err != nil:
			outcome.skipped++
			fmt.Fprintf(cmd.ErrOrStderr(), "skipping %s: %v\n", name, err)
		default:
			installer.Lock.Upsert(retracked)
			outcome.changed = true
			outcome.lines = append(outcome.lines, fmt.Sprintf("%s: %s → %s", name, install.Describe(previous), install.Describe(retracked)))
		}
	}
	return outcome, nil
}

func newSearchCommand() *cobra.Command {
	var (
		refresh        bool
		remote         bool
		favouritesOnly bool
		limit          int
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search skills in known repositories (or on skills.sh with --remote)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			application, err := app.New()
			if err != nil {
				return err
			}
			query := strings.Join(args, " ")
			if remote && favouritesOnly {
				return errors.New("--favourites cannot be combined with --remote")
			}
			if remote {
				return searchRemote(cmd, application, query, limit)
			}
			return searchIndex(cmd, application, query, refresh, favouritesOnly, limit)
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "re-fetch all repositories before searching")
	cmd.Flags().BoolVar(&remote, "remote", false, "search the skills.sh directory instead of known repositories")
	cmd.Flags().BoolVar(&favouritesOnly, "favourites", false, "only show favourite skills")
	cmd.Flags().IntVarP(&limit, "limit", "n", 30, "maximum number of results")
	return cmd
}

// searchRemote prints the skills on skills.sh that match query.
func searchRemote(cmd *cobra.Command, application *app.App, query string, limit int) error {
	hits, err := application.Remote.Search(cmd.Context(), query, limit)
	if err != nil {
		return err
	}
	table := newTable(cmd.OutOrStdout(), "NAME\tINSTALLS\tSOURCE")
	for _, hit := range hits {
		fmt.Fprintf(table, "%s\t%d\t%s\n", hit.Name, hit.Installs, hit.Source)
	}
	return table.Flush()
}

// searchIndex prints the skills of the known repositories that match query.
func searchIndex(cmd *cobra.Command, application *app.App, query string, refresh, favouritesOnly bool, limit int) error {
	index, err := application.Index(cmd.Context(), refresh, func(done, total int, repo registry.Repo, _ []registry.Entry, err error) {
		if err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "[%d/%d] %s: %v\n", done, total, repo.Name, err)
		}
	})
	if err != nil {
		return err
	}
	hits := index.Search(query)
	if favouritesOnly {
		hits = slices.DeleteFunc(hits, func(hit registry.Entry) bool { return !application.Config.IsFavourite(hit.Repo.URL, hit.Path) })
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	table := newTable(cmd.OutOrStdout(), "NAME\tREPO\tVERSION\tLICENSE\tDESCRIPTION")
	for _, hit := range hits {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", hit.Name, hit.Repo.Name, dash(hit.Version), licenseColumn(hit.License), truncate(hit.Description, 60))
	}
	return table.Flush()
}

func newRepoCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "repo", Short: "Manage skill repositories"}
	var name, ref string
	addCommand := &cobra.Command{
		Use:   "add <source>",
		Short: "Add a skill repository (owner/repo, git URL or local directory)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sourceURL, err := source.Normalize(args[0])
			if err != nil {
				return err
			}
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			if !appConfig.AddRepo(config.Repo{Name: name, URL: sourceURL, Ref: ref}) {
				return fmt.Errorf("%s is already configured", sourceURL)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "added", sourceURL)
			return appConfig.Save()
		},
	}
	addCommand.Flags().StringVar(&name, "name", "", "display name")
	addCommand.Flags().StringVar(&ref, "ref", "", "branch or tag")
	removeCommand := &cobra.Command{
		Use:   "remove <source>",
		Short: "Remove a user-added repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			sourceURL, err := source.Normalize(args[0])
			if err != nil {
				sourceURL = args[0]
			}
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			if !appConfig.RemoveRepo(sourceURL) {
				return fmt.Errorf("%s is not a user-added repository", sourceURL)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "removed", sourceURL)
			return appConfig.Save()
		},
	}
	listCommand := &cobra.Command{
		Use:   "list",
		Short: "List known and user-added repositories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			table := newTable(cmd.OutOrStdout(), "NAME\tKIND\tURL\tDESCRIPTION")
			for _, repo := range registry.Repos(appConfig) {
				kind := "builtin"
				if repo.Custom {
					kind = "custom"
				}
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", repo.Name, kind, repo.URL, truncate(repo.Description, 50))
			}
			return table.Flush()
		},
	}
	cmd.AddCommand(addCommand, removeCommand, listCommand)
	return cmd
}

func newFavouriteCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "favourite",
		Aliases: []string{"fav", "favorite"},
		Short:   "Mark skills as favourites",
		Long: `Mark skills as favourites to find them again quickly. Favourites are
stored in the config file. Show only favourites with --favourites on list,
search and install --list, or with F in the interactive UI.`,
		Example: `  faehigkeiten favourite add anthropics/skills pdf docx
  faehigkeiten favourite list
  faehigkeiten favourite remove anthropics/skills pdf`,
	}
	cmd.AddCommand(newFavouriteAddCommand(), newFavouriteRemoveCommand(), newFavouriteListCommand())
	return cmd
}

func newFavouriteAddCommand() *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:   "add <source> <skill>...",
		Short: "Mark skills of a source as favourites",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			application, err := app.New()
			if err != nil {
				return err
			}
			loaded, err := application.Load(cmd.Context(), args[0], ref, false)
			if err != nil {
				return err
			}
			checkout := loaded.Checkout
			selected, err := loaded.Select(args[1:])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, selectedSkill := range selected {
				favourite := config.Favourite{Name: selectedSkill.Name, URL: checkout.URL, Ref: ref, Path: selectedSkill.Path}
				if !application.Config.AddFavourite(favourite) {
					fmt.Fprintf(out, "%s is already a favourite\n", selectedSkill.Name)
					continue
				}
				fmt.Fprintln(out, "added", selectedSkill.Name)
			}
			return application.Config.Save()
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	return cmd
}

func newFavouriteRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <source> <skill>...",
		Aliases: []string{"rm"},
		Short:   "Unmark favourite skills by name or path",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			sourceURL, err := source.Normalize(args[0])
			if err != nil {
				sourceURL = args[0]
			}
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			for _, selector := range args[1:] {
				favourite, err := findFavourite(appConfig.FavouriteList(), sourceURL, selector)
				if err != nil {
					return err
				}
				appConfig.RemoveFavourite(favourite.URL, favourite.Path)
				fmt.Fprintln(cmd.OutOrStdout(), "removed", favourite.Name)
			}
			return appConfig.Save()
		},
	}
}

func newFavouriteListCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List favourite skills",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			favourites := appConfig.FavouriteList()
			if len(favourites) == 0 {
				fmt.Fprintln(out, "no favourites")
				return nil
			}
			config.SortFavourites(favourites)
			table := newTable(out, "NAME\tREPO\tPATH")
			for _, favourite := range favourites {
				fmt.Fprintf(table, "%s\t%s\t%s\n", favourite.Name, source.DisplayName(favourite.URL), favourite.Path)
			}
			return table.Flush()
		},
	}
}

// findFavourite returns the favourite in the source sourceURL named by
// selector, a skill path or a name. A name shared by several skills is an
// error.
func findFavourite(favourites []config.Favourite, sourceURL, selector string) (config.Favourite, error) {
	path := strings.Trim(selector, "/")
	if i := slices.IndexFunc(favourites, func(favourite config.Favourite) bool { return favourite.Is(sourceURL, path) }); i >= 0 {
		return favourites[i], nil
	}
	var named []config.Favourite
	for _, favourite := range favourites {
		if strings.EqualFold(favourite.Name, selector) && favourite.FromSource(sourceURL) {
			named = append(named, favourite)
		}
	}
	switch len(named) {
	case 0:
		return config.Favourite{}, fmt.Errorf("%s is not a favourite in %s", selector, sourceURL)
	case 1:
		return named[0], nil
	}
	paths := make([]string, len(named))
	for i, favourite := range named {
		paths[i] = favourite.Path
	}
	return config.Favourite{}, fmt.Errorf("several favourites in %s are named %s; name one by its path: %s", sourceURL, selector, strings.Join(paths, ", "))
}

func newAgentsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "agents",
		Short: "List supported agents and their skill directories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			application, err := app.New()
			if err != nil {
				return err
			}
			table := newTable(cmd.OutOrStdout(), "ID\tNAME\tPROJECT DIR\tGLOBAL DIR")
			for _, supported := range application.Agents.All() {
				global := supported.GlobalDir
				if !filepath.IsAbs(global) {
					global = "~/" + global
				}
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", supported.ID, supported.Name, supported.ProjectDir, global)
			}
			return table.Flush()
		},
	}
}

const adoptLong = `Record skills found in agent directories (shown as "not managed" by
"faehigkeiten list") in the lockfile, so they can be tracked for updates.
The files are left untouched.

Without --from, the known repositories are searched for a skill with the same
name; a source with identical content is preferred. Use --local to manage a
skill without a source (no update tracking). Use --all to adopt every
unmanaged skill in the target; skills that cannot be adopted are skipped and
reported.`

const adoptExample = `  faehigkeiten adopt pdf
  faehigkeiten adopt golang-cli --from samber/cc-skills-golang --track version
  faehigkeiten adopt my-notes --local
  faehigkeiten adopt --all`

// adoptFlags are the flags of the adopt command.
type adoptFlags struct {
	scope     scopeFlags
	from, ref string
	skillPath string
	track     string
	local     bool
	all       bool
}

func (f *adoptFlags) register(cmd *cobra.Command) {
	f.scope.register(cmd)
	cmd.Flags().StringVar(&f.from, "from", "", "source repository (owner/repo, git URL or local directory)")
	cmd.Flags().StringVar(&f.ref, "ref", "", "branch or tag of the source")
	cmd.Flags().StringVar(&f.skillPath, "path", "", "path of the skill inside the source (default: found by name)")
	cmd.Flags().StringVarP(&f.track, "track", "t", "", "tracking mode: version, hash or none (default: version if upstream is versioned, hash otherwise)")
	cmd.Flags().BoolVar(&f.local, "local", false, "manage without a source; no update tracking")
	cmd.Flags().BoolVar(&f.all, "all", false, "adopt every unmanaged skill in the target")
}

// validate rejects combinations of args and flags the adopt command cannot
// use together.
func (f *adoptFlags) validate(args []string) error {
	if f.all == (len(args) > 0) {
		return fmt.Errorf("name the skills to adopt or use --all")
	}
	if f.local && (f.from != "" || f.track != "") {
		return fmt.Errorf("--local cannot be combined with --from or --track")
	}
	if f.all && f.ref != "" && f.from == "" {
		// The skills come from different repositories with their own refs.
		return fmt.Errorf("--ref can only be used with --all together with --from")
	}
	if f.skillPath != "" && (f.all || len(args) > 1) {
		return fmt.Errorf("--path can only be used with a single skill")
	}
	return nil
}

func newAdoptCommand() *cobra.Command {
	var flags adoptFlags
	cmd := &cobra.Command{
		Use:     "adopt <skill...>",
		Short:   "Manage skills that were not installed by faehigkeiten",
		Long:    adoptLong,
		Example: adoptExample,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAdopt(cmd, args, &flags)
		},
	}
	flags.register(cmd)
	return cmd
}

func runAdopt(cmd *cobra.Command, args []string, flags *adoptFlags) error {
	if err := flags.validate(args); err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	tracking, err := parseTrack(flags.track)
	if err != nil {
		return err
	}
	installer, err := flags.scope.installer(application)
	if err != nil {
		return err
	}
	found, err := collectFound(installer, args, flags.all)
	if err != nil {
		return err
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	resolutions := resolveAdoptions(cmd.Context(), application, found, flags, tracking)
	requests, errs := adoptRequests(errOut, found, resolutions, tracking, flags.scope.args())
	adoption, err := installer.AdoptAll(requests)
	errs = append(errs, adoption.Errors...)
	if len(found) == 1 && len(errs) == 1 {
		// A single skill: its own error says it all.
		return errors.Unwrap(errs[0])
	}
	for _, skipErr := range errs {
		fmt.Fprintf(errOut, "skipping %v\n", skipErr)
	}
	if err != nil && !errors.Is(err, lock.ErrNotShared) {
		return err
	}
	printAdopted(out, adoption.Entries)
	if err != nil {
		return err // adopted, but not yet in the skills CLI's lockfile
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d of %d skill(s) could not be adopted", len(errs), len(found))
	}
	return nil
}

// resolveAdoptions finds the source of each found skill, or with --local
// adopts them without one.
func resolveAdoptions(ctx context.Context, application *app.App, found []install.Found, flags *adoptFlags, tracking lock.Tracking) []app.Resolution {
	if !flags.local {
		// A skill reached through --all was not named by the user, so
		// only an identical copy is accepted as its source.
		options := app.AdoptOptions{From: flags.from, Ref: flags.ref, Path: flags.skillPath, Tracking: tracking, IdenticalOnly: flags.all}
		return application.NewResolver().ResolveAll(ctx, found, options)
	}
	var resolutions []app.Resolution
	for _, unmanaged := range found {
		resolutions = append(resolutions, app.Resolution{Req: install.AdoptRequest{Found: unmanaged}})
	}
	return resolutions
}

// adoptRequests returns the adopt requests of the resolved skills and the
// errors of those that could not be resolved; scopeArgs holds the flags
// selecting the target the user ran with.
func adoptRequests(errOut io.Writer, found []install.Found, resolutions []app.Resolution, tracking lock.Tracking, scopeArgs string) ([]install.AdoptRequest, []error) {
	var requests []install.AdoptRequest
	var errs []error
	for i, resolution := range resolutions {
		unmanaged := found[i]
		if resolution.Err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", unmanaged.Name, adoptHint(resolution.Err, scopeArgs)))
			continue
		}
		if tracking == lock.TrackVersion && resolution.Req.Tracking == lock.TrackHash {
			fmt.Fprintf(errOut, "%s has no upstream version, using hash tracking\n", unmanaged.Name)
		}
		requests = append(requests, resolution.Req)
	}
	return requests, errs
}

// collectFound returns the unmanaged skills to adopt: every one with all,
// else the named ones without duplicates.
func collectFound(installer *install.Installer, names []string, all bool) ([]install.Found, error) {
	if all {
		found := installer.Adoptable()
		if len(found) == 0 {
			return nil, fmt.Errorf("no unmanaged skills in this target")
		}
		return found, nil
	}
	var found []install.Found
	for _, name := range names {
		if slices.ContainsFunc(found, func(candidate install.Found) bool { return candidate.Name == name }) {
			continue
		}
		unmanaged, err := app.FindUnmanaged(installer, name)
		if err != nil {
			return nil, err
		}
		found = append(found, unmanaged)
	}
	return found, nil
}

func printAdopted(out io.Writer, entries []lock.Entry) {
	for _, entry := range entries {
		if entry.Source == "" {
			fmt.Fprintf(out, "adopted %s (local only, untracked)\n", entry.Name)
			continue
		}
		fmt.Fprintf(out, "adopted %s from %s (%s)\n", entry.Name, source.DisplayName(entry.Source), install.Describe(entry))
	}
}

// adoptHint adds the commands that resolve a NoSourceError; scope holds the
// flags selecting the target the user ran with.
func adoptHint(err error, scope string) error {
	var noSource *app.NoSourceError
	if !errors.As(err, &noSource) {
		return err
	}
	if len(noSource.Candidates) == 0 {
		return fmt.Errorf("%w; use --from <source> or --local", err)
	}
	var message strings.Builder
	fmt.Fprintf(&message, "%v\n  keep your copy without a source:\n    faehigkeiten adopt %s%s --local", err, noSource.Name, scope)
	message.WriteString("\n  or track a source that differs (the next update replaces your copy):")
	for _, candidate := range noSource.Candidates {
		fmt.Fprintf(&message, "\n    faehigkeiten adopt %s%s --from %s --path %s", noSource.Name, scope, shellQuote(candidate.Entry.Repo.URL), shellQuote(candidate.Entry.Path))
		if candidate.Entry.Repo.Ref != "" {
			fmt.Fprintf(&message, " --ref %s", shellQuote(candidate.Entry.Repo.Ref))
		}
	}
	return errors.New(message.String())
}

var (
	shellSafe   = regexp.MustCompile(`^[A-Za-z0-9_./:@~+=,-]+$`)
	windowsSafe = regexp.MustCompile(`^[A-Za-z0-9_./\\:@~+=,-]+$`)
)

// shellQuote quotes value for the user's shell when it contains other
// characters: single quotes for POSIX shells, double quotes (understood by
// cmd.exe and PowerShell) on Windows, where backslashes are path separators.
func shellQuote(value string) string {
	if runtime.GOOS == "windows" {
		if windowsSafe.MatchString(value) {
			return value
		}
		return `"` + value + `"`
	}
	if shellSafe.MatchString(value) {
		return value
	}
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
