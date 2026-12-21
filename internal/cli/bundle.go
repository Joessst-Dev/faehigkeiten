package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

func newBundleCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "bundle",
		Aliases: []string{"bundles"},
		Short:   "Manage bundles: named collections of skills installed together",
		Long: `A bundle is a named collection of skills from any number of sources, for
example the skills you want in every new Go project. Bundles are stored in
the config file; "bundle install" installs all their skills into a project
or globally.

A bundle repository shares a bundle: a git repository or directory with a
.bundle.yaml (or .bundle.yml, .bundle.json) file in its root that lists the
skills, which may include skills of the repository itself. "bundle import"
links it: its skills are read from the bundle file whenever the bundle is
shown or installed. "bundle install" and "bundle show" also take a bundle
repository directly, and "bundle repo" sets one up and changes it.

A bundle can extend other bundles ("bundle extend"): saved bundles, or
bundles of bundle repositories. It inherits their skills, can leave some
out ("bundle exclude"), and its own skills replace inherited ones.

Skills of a bundle are installed at the newest version of their branch or
tag, unless they were added with @version: then they are installed pinned.
Skills installed from a bundle record its name in the lockfile.`,
		Example: `  faehigkeiten bundle add go-starter samber/cc-skills-golang golang-cli golang-testing@1.2.0
  faehigkeiten bundle add go-starter --installed
  faehigkeiten bundle create go-svc --extends go-starter
  faehigkeiten bundle exclude go-svc golang-testing
  faehigkeiten bundle show go-starter
  faehigkeiten bundle install go-starter
  faehigkeiten bundle export go-starter -o go-starter.yaml
  faehigkeiten bundle import go-starter.yaml --name go-team
  faehigkeiten bundle import my-org/go-bundle
  faehigkeiten bundle install my-org/go-bundle -p ~/code/new-service
  faehigkeiten bundle repo init team-bundle`,
	}
	cmd.AddCommand(
		newBundleCreateCommand(),
		newBundleAddCommand(),
		newBundleRemoveCommand(),
		newBundleDeleteCommand(),
		newBundleRenameCommand(),
		newBundleDescribeCommand(),
		newBundleExtendCommand(),
		newBundleUnextendCommand(),
		newBundleExcludeCommand(),
		newBundleIncludeCommand(),
		newBundleListCommand(),
		newBundleShowCommand(),
		newBundleInstallCommand(),
		newBundleExportCommand(),
		newBundleImportCommand(),
		newBundleRepoCommand(),
	)
	return cmd
}

// findBundle returns the bundle named name in appConfig.
func findBundle(appConfig *config.Config, name string) (config.Bundle, error) {
	found, ok := appConfig.Bundle(name)
	if !ok {
		return found, fmt.Errorf("%w: %s (see `faehigkeiten bundle list`)", config.ErrBundleNotFound, name)
	}
	return found, nil
}

// bundleOrSource returns the bundle named arg, or else, if arg is a bundle
// repository (or one of its bundles, as repo#bundle), a bundle linked to it,
// named by its bundle file once it is resolved. ref is the branch or tag of a
// bundle repository.
func bundleOrSource(appConfig *config.Config, arg, ref string) (config.Bundle, error) {
	if saved, ok := appConfig.Bundle(arg); ok {
		if ref != "" {
			return saved, fmt.Errorf("--ref only applies to bundle repositories, and %s is a saved bundle", saved.Name)
		}
		return saved, nil
	}
	if !app.IsBundleSource(arg) {
		return findBundle(appConfig, arg)
	}
	repo, pick := app.SplitBundleSource(arg)
	normalized, err := source.Normalize(repo)
	if err != nil {
		return config.Bundle{}, err
	}
	return config.Bundle{Source: normalized, Ref: ref, RepoBundle: pick}, nil
}

// changeConfig loads the config file, applies change and saves it.
func changeConfig(change func(*config.Config) error) error {
	appConfig, err := config.Load()
	if err != nil {
		return err
	}
	if err := change(appConfig); err != nil {
		return err
	}
	return appConfig.Save()
}

// bundleVersion describes which version of bundleSkill a bundle installs.
func bundleVersion(bundleSkill config.BundleSkill) string {
	if bundleSkill.Version == "" {
		return "latest"
	}
	return install.PinLabel(bundleSkill.Version)
}

// bundleReportChange reports on out how adding bundleSkill to the bundle
// named bundleName changed it.
func bundleReportChange(out io.Writer, change config.BundleChange, bundleSkill config.BundleSkill, bundleName string) {
	switch change {
	case config.BundleAdded:
		fmt.Fprintf(out, "added %s (%s)\n", bundleSkill.Name, bundleVersion(bundleSkill))
	case config.BundleUpdated:
		fmt.Fprintf(out, "updated %s (%s)\n", bundleSkill.Name, bundleVersion(bundleSkill))
	default:
		fmt.Fprintf(out, "%s is already in %s\n", bundleSkill.Name, bundleName)
	}
}

// bundleNormalizeSource normalizes the source given with --from, and leaves
// it as it is when it cannot be normalized.
func bundleNormalizeSource(from string) string {
	if from == "" {
		return from
	}
	normalized, err := source.Normalize(from)
	if err != nil {
		return from
	}
	return normalized
}

func newBundleCreateCommand() *cobra.Command {
	var (
		description, ref string
		extends          []string
	)
	cmd := &cobra.Command{
		Use:   "create <bundle>",
		Short: "Create an empty bundle, or one that extends others",
		Long: `Create a bundle without skills. With --extends, it inherits the skills of
other bundles: saved bundles by name, or bundle repositories as
<repository>[#bundle] (see "faehigkeiten bundle extend").`,
		Example: `  faehigkeiten bundle create go-starter -d "Skills for new Go projects"
  faehigkeiten bundle create go-svc --extends go-starter,my-org/bundles#go`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			parents, err := parseParents(extends, ref)
			if err != nil {
				return err
			}
			application, err := app.New()
			if err != nil {
				return err
			}
			created := config.Bundle{Name: args[0], Description: description, Extends: parents}
			if err := application.Config.CreateBundle(created); err != nil {
				return err
			}
			if created.Inherits() {
				if err := checkExpands(cmd, application, created); err != nil {
					return err
				}
			}
			if err := application.Config.Save(); err != nil {
				return err
			}
			message := "created bundle " + args[0]
			if created.Inherits() {
				message += ", extending " + refsColumn(parents)
			}
			fmt.Fprintln(cmd.OutOrStdout(), message)
			return nil
		},
	}
	cmd.Flags().StringVarP(&description, "description", "d", "", "description of the bundle")
	cmd.Flags().StringSliceVar(&extends, "extends", nil, "bundles to inherit the skills of (comma separated or repeated)")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the bundle repositories in --extends")
	return cmd
}

// bundleAddOptions are the flags of `bundle add`.
type bundleAddOptions struct {
	scope     scopeFlags
	ref       string
	installed bool
}

func newBundleAddCommand() *cobra.Command {
	var options bundleAddOptions
	cmd := &cobra.Command{
		Use:   "add <bundle> (<source> <skill[@version]>... | --installed [skill...])",
		Short: "Add skills to a bundle, creating it if needed",
		Long: `Add skills of a source to a bundle, or with --installed the skills installed
in a project (or globally with -g); without names, all of them. Pinned
installed skills are added at their version.

Append @version to a skill to install that version pinned; @latest installs
the newest version again. Adding a skill that is in the bundle already
changes its version or branch.`,
		Example: `  faehigkeiten bundle add go-starter samber/cc-skills-golang golang-cli golang-testing@1.2.0
  faehigkeiten bundle add go-starter --installed
  faehigkeiten bundle add go-starter --installed -p ~/code/api golang-cli`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleAdd(cmd, args, &options)
		},
	}
	options.scope.register(cmd)
	cmd.Flags().StringVar(&options.ref, "ref", "", "branch or tag of the source")
	cmd.Flags().BoolVar(&options.installed, "installed", false, "add skills installed in the target instead of skills of a source")
	return cmd
}

// validate checks the flags of `bundle add` against the argCount arguments.
func (o *bundleAddOptions) validate(argCount int) error {
	switch {
	case o.installed && o.ref != "":
		return errors.New("--ref cannot be combined with --installed")
	case !o.installed && (o.scope.global || o.scope.project != ""):
		return errors.New("--global and --project need --installed")
	case !o.installed && argCount < 3:
		return errors.New("name a source and the skills to add, or use --installed")
	}
	return nil
}

// skills returns the skills to add named by args: installed ones or skills of
// a source.
func (o *bundleAddOptions) skills(cmd *cobra.Command, application *app.App, args []string) ([]config.BundleSkill, error) {
	if o.installed {
		return installedBundleSkills(application, &o.scope, args[1:], cmd.ErrOrStderr())
	}
	return sourceBundleSkills(cmd, application, args[1], o.ref, args[2:])
}

// runBundleAdd adds the skills named by args to the bundle named args[0].
func runBundleAdd(cmd *cobra.Command, args []string, options *bundleAddOptions) error {
	name := args[0]
	if err := config.ValidateBundleName(name); err != nil {
		return err
	}
	if err := options.validate(len(args)); err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	if existing, ok := application.Config.Bundle(name); ok && existing.Linked() {
		return config.LinkedError(existing)
	}
	skills, err := options.skills(cmd, application, args)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if _, ok := application.Config.Bundle(name); !ok {
		fmt.Fprintln(out, "created bundle", name)
	}
	for _, bundleSkill := range skills {
		change, err := application.Config.AddToBundle(name, bundleSkill)
		if err != nil {
			return err
		}
		bundleReportChange(out, change, bundleSkill, name)
	}
	return application.Config.Save()
}

// sourceBundleSkills loads sourceArg and returns the skills named by
// selectors (skill[@version]) as bundle skills. Versions are checked against
// the history of each skill.
func sourceBundleSkills(cmd *cobra.Command, application *app.App, sourceArg, ref string, selectors []string) ([]config.BundleSkill, error) {
	selected, err := application.SelectVersions(cmd.Context(), sourceArg, ref, selectors)
	if err != nil {
		return nil, err
	}
	bundleSkills := make([]config.BundleSkill, len(selected.Skills))
	for i, selectedSkill := range selected.Skills {
		bundleSkills[i] = app.NewBundleSkill(selected.Checkout, ref, selectedSkill, selected.Versions[i])
	}
	return bundleSkills, nil
}

// installedBundleSkills returns the skills installed in the target of scope
// as bundle skills: the named ones, or all. Local-only skills are skipped
// with a message on errOut.
func installedBundleSkills(application *app.App, scope *scopeFlags, names []string, errOut io.Writer) ([]config.BundleSkill, error) {
	installer, err := scope.installer(application)
	if err != nil {
		return nil, err
	}
	entries := installer.Lock.Skills
	if len(names) > 0 {
		entries, err = bundleLockEntries(installer.Lock, names)
		if err != nil {
			return nil, err
		}
	}
	skills, skipped := app.BundleSkillsFromInstalled(entries)
	for _, skippedName := range skipped {
		fmt.Fprintf(errOut, "skipping %s: it is local only and has no source\n", skippedName)
	}
	if len(skills) == 0 {
		return nil, errors.New("no installed skills with a source in this target")
	}
	return skills, nil
}

// bundleLockEntries returns the entries of lockfile named names.
func bundleLockEntries(lockfile *lock.File, names []string) ([]lock.Entry, error) {
	var entries []lock.Entry
	for _, name := range names {
		entry, ok := lockfile.Get(name)
		if !ok {
			return nil, fmt.Errorf("no skill named %q is managed in this target", name)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func newBundleRemoveCommand() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:     "remove <bundle> <skill>...",
		Aliases: []string{"rm"},
		Short:   "Remove skills from a bundle by name or path",
		Long: `Remove skills from a bundle. Installed copies are left alone; remove them
with "faehigkeiten remove".`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			from = bundleNormalizeSource(from)
			// Nothing is saved if any selector fails, so the removals are only
			// reported once the config is written.
			var removed []string
			err := changeConfig(func(appConfig *config.Config) error {
				for _, selector := range args[1:] {
					removedName, err := bundleRemoveSkill(appConfig, args[0], from, selector)
					if err != nil {
						return err
					}
					removed = append(removed, removedName)
				}
				return nil
			})
			if err != nil {
				return err
			}
			for _, removedName := range removed {
				fmt.Fprintln(cmd.OutOrStdout(), "removed", removedName)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several in the bundle share a name")
	return cmd
}

// bundleRemoveSkill removes the skill named by selector, from the source from
// if it is set, from the bundle named bundleName and returns its name.
func bundleRemoveSkill(appConfig *config.Config, bundleName, from, selector string) (string, error) {
	saved, err := findBundle(appConfig, bundleName)
	if err != nil {
		return "", err
	}
	if saved.Linked() {
		return "", config.LinkedError(saved)
	}
	found, err := selectBundleSkill(saved, from, selector)
	if err != nil && saved.Inherits() {
		return "", fmt.Errorf("%w; to leave out an inherited skill, use `faehigkeiten bundle exclude %s %s`", err, saved.Name, selector)
	}
	if err != nil {
		return "", err
	}
	appConfig.RemoveFromBundle(saved.Name, found.URL, found.Path)
	return found.Name, nil
}

// selectBundleSkill returns the skill of bundle named by selector, a path or
// a name, from the source from if it is set.
func selectBundleSkill(bundle config.Bundle, from, selector string) (config.BundleSkill, error) {
	inSource := func(bundleSkill config.BundleSkill) bool {
		return from == "" || strings.EqualFold(bundleSkill.URL, from)
	}
	path := strings.Trim(selector, "/")
	matches := bundleFilterSkills(bundle.Skills, func(bundleSkill config.BundleSkill) bool {
		return bundleSkill.Path == path && inSource(bundleSkill)
	})
	if len(matches) == 0 {
		matches = bundleFilterSkills(bundle.Skills, func(bundleSkill config.BundleSkill) bool {
			return strings.EqualFold(bundleSkill.Name, selector) && inSource(bundleSkill)
		})
	}
	switch len(matches) {
	case 0:
		return config.BundleSkill{}, fmt.Errorf("%s is not in bundle %s", selector, bundle.Name)
	case 1:
		return matches[0], nil
	}
	descriptions := make([]string, len(matches))
	for i, match := range matches {
		descriptions[i] = match.Path + " from " + match.URL
	}
	return config.BundleSkill{}, fmt.Errorf("several skills in %s match %s: %s; name one by its path or pass --from", bundle.Name, selector, strings.Join(descriptions, ", "))
}

// bundleFilterSkills returns the skills for which keep is true, in order.
func bundleFilterSkills(skills []config.BundleSkill, keep func(config.BundleSkill) bool) []config.BundleSkill {
	var kept []config.BundleSkill
	for _, bundleSkill := range skills {
		if keep(bundleSkill) {
			kept = append(kept, bundleSkill)
		}
	}
	return kept
}

func newBundleDeleteCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "delete <bundle>",
		Short: "Delete a bundle",
		Long: `Delete a bundle. Skills installed from it stay installed. Bundles that
extend it cannot be shown or installed until it is removed from them with
"faehigkeiten bundle unextend".`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var extenders []string
			err := changeConfig(func(appConfig *config.Config) error {
				extenders = appConfig.Extenders(args[0])
				if !appConfig.DeleteBundle(args[0]) {
					_, err := findBundle(appConfig, args[0])
					return err
				}
				return nil
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "deleted bundle", args[0])
			for _, extender := range extenders {
				fmt.Fprintf(cmd.ErrOrStderr(), "note: %s extends %s: remove it with `faehigkeiten bundle unextend %s %s`\n", extender, args[0], extender, args[0])
			}
			return nil
		},
	}
}

func newBundleRenameCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "rename <bundle> <new-name>",
		Short: "Rename a bundle",
		Long:  `Rename a bundle, also where other bundles extend it. Lockfiles keep the name the skills were installed under.`,
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			err := changeConfig(func(appConfig *config.Config) error { return appConfig.RenameBundle(args[0], args[1]) })
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "renamed bundle %s to %s\n", args[0], args[1])
			return nil
		},
	}
}

func newBundleDescribeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "describe <bundle> <description>",
		Short: `Set the description of a bundle ("" clears it)`,
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return changeConfig(func(appConfig *config.Config) error {
				return appConfig.SetBundleDescription(args[0], args[1])
			})
		},
	}
}

func newBundleListCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List bundles",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			bundles := appConfig.BundleList()
			if len(bundles) == 0 {
				fmt.Fprintln(out, "no bundles")
				return nil
			}
			config.SortBundles(bundles)
			return bundlePrintList(out, bundles)
		},
	}
}

// bundlePrintList lists bundles as a table on out.
func bundlePrintList(out io.Writer, bundles []config.Bundle) error {
	inherits := slices.ContainsFunc(bundles, config.Bundle.Inherits)
	head := "NAME\tSKILLS\tSOURCE\tDESCRIPTION"
	if inherits {
		head = "NAME\tSKILLS\tSOURCE\tEXTENDS\tDESCRIPTION"
	}
	table := newTable(out, head)
	for _, listed := range bundles {
		// The skills of linked bundles and parents are not fetched for
		// the list: it counts the bundle's own skills.
		skillCount, from := strconv.Itoa(len(listed.Skills)), "-"
		if listed.Linked() {
			skillCount, from = "-", app.LinkedFrom(listed)
		}
		fmt.Fprintf(table, "%s\t%s\t%s\t", listed.Name, skillCount, from)
		if inherits {
			fmt.Fprintf(table, "%s\t", refsColumn(listed.Extends))
		}
		fmt.Fprintf(table, "%s\n", truncate(listed.Description, 60))
	}
	return table.Flush()
}

func newBundleShowCommand() *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:   "show <bundle|bundle-repository[#bundle]>",
		Short: "List the skills of a bundle",
		Long: `List the skills of a bundle. The skills of a linked bundle, and of a bundle
repository given directly, are read from its bundle file. For a bundle
repository that defines several bundles, name one as repo#bundle, or leave
it out to list them.

A bundle that extends others lists their skills too, with the bundle each
comes from, and the inherited skills it excludes.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleShow(cmd, args[0], ref)
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of a bundle repository")
	return cmd
}

// runBundleShow lists the skills of the bundle or bundle repository arg.
func runBundleShow(cmd *cobra.Command, arg, ref string) error {
	application, err := app.New()
	if err != nil {
		return err
	}
	shown, err := bundleOrSource(application.Config, arg, ref)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if shown.Linked() {
		bundleRepo, err := application.ReadBundleRepo(cmd.Context(), shown.Source, shown.Ref, true)
		if err != nil {
			return err
		}
		if shown.Name == "" && shown.RepoBundle == "" && bundleRepo.File.Multi {
			return showBundleRepo(out, bundleRepo)
		}
		resolved, err := bundleRepo.Resolve(shown)
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "bundle %s from %s\n", resolved.Name, app.LinkedFrom(resolved))
	}
	expanded, err := application.ExpandBundle(cmd.Context(), shown, true)
	if err != nil {
		return err
	}
	return printExpanded(out, cmd.ErrOrStderr(), expanded)
}

// showBundleRepo lists the bundles of the bundle repository bundleRepo.
func showBundleRepo(out io.Writer, bundleRepo *app.BundleRepo) error {
	fmt.Fprintf(out, "bundle repository %s defines %d bundles; show one with %s#<bundle>\n", bundleRepo.Name(), len(bundleRepo.File.Bundles), bundleRepo.Src)
	table := newTable(out, "NAME\tSKILLS\tDESCRIPTION")
	for _, repoBundle := range bundleRepo.File.Bundles {
		fmt.Fprintf(table, "%s\t%d\t%s\n", repoBundle.Name, len(repoBundle.Skills), truncate(repoBundle.Description, 60))
	}
	return table.Flush()
}

// bundleInstallOptions are the flags of `bundle install`.
type bundleInstallOptions struct {
	scope  scopeFlags
	agents []string
	track  string
	ref    string
	force  bool
}

func newBundleInstallCommand() *cobra.Command {
	var options bundleInstallOptions
	cmd := &cobra.Command{
		Use:   "install <bundle|bundle-repository[#bundle]>",
		Short: "Install every skill of a bundle",
		Long: `Install every skill of a bundle into the project (or globally with -g).
Skills added with a version are installed pinned. Skills that cannot be
installed are reported; the others are installed anyway.

A bundle repository can be installed without importing it first: its bundle
file names the bundle, which is recorded in the lockfile. Name one of the
bundles of a repository that defines several as repo#bundle.`,
		Example: `  faehigkeiten bundle install go-starter
  faehigkeiten bundle install go-starter -p ~/code/new-service -a claude-code,codex
  faehigkeiten bundle install my-org/go-bundle --ref v2
  faehigkeiten bundle install my-org/bundles#go`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleInstall(cmd, args[0], &options)
		},
	}
	options.scope.register(cmd)
	cmd.Flags().StringSliceVarP(&options.agents, "agent", "a", nil, "target agents (comma separated, see `faehigkeiten agents`)")
	cmd.Flags().StringVarP(&options.track, "track", "t", "", "tracking mode: version, hash or none")
	cmd.Flags().StringVar(&options.ref, "ref", "", "branch or tag of a bundle repository")
	cmd.Flags().BoolVarP(&options.force, "force", "f", false, "overwrite existing skill directories")
	return cmd
}

// bundleInstaller installs the items of one bundle into one target.
type bundleInstaller struct {
	application *app.App
	installer   *install.Installer
	agents      []agent.Agent
	tracking    lock.Tracking
	force       bool
	bundleName  string
	refresher   app.HistoryRefresher
}

// runBundleInstall installs every skill of the bundle or bundle repository
// arg.
func runBundleInstall(cmd *cobra.Command, arg string, options *bundleInstallOptions) error {
	tracking, err := parseTrack(options.track)
	if err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	chosen, err := bundleOrSource(application.Config, arg, options.ref)
	if err != nil {
		return err
	}
	if !chosen.Linked() && !chosen.Inherits() && len(chosen.Skills) == 0 {
		return fmt.Errorf("bundle %s has no skills; add some with `faehigkeiten bundle add`", chosen.Name)
	}
	target, err := options.scope.target(application)
	if err != nil {
		return err
	}
	agents, err := agentTargets(application, target, options.agents)
	if err != nil {
		return err
	}
	installer, err := application.Installer(target)
	if err != nil {
		return err
	}
	loaded, err := bundleInstallItems(cmd, application, chosen)
	if err != nil {
		return err
	}
	runner := &bundleInstaller{
		application: application,
		installer:   installer,
		agents:      agents,
		tracking:    tracking,
		force:       options.force,
		bundleName:  loaded.Bundle.Name,
		refresher:   app.HistoryRefresher{},
	}
	return runner.installAll(cmd, loaded.Items)
}

// bundleInstallItems loads chosen with the skills it does not exclude, and
// fails when there are none.
func bundleInstallItems(cmd *cobra.Command, application *app.App, chosen config.Bundle) (app.LoadedBundle, error) {
	loaded, err := application.LoadBundle(cmd.Context(), chosen, true)
	if err != nil {
		return app.LoadedBundle{Bundle: loaded.Bundle}, err
	}
	loaded.Items = slices.DeleteFunc(loaded.Items, func(item app.BundleItem) bool { return item.Excluded })
	bundle := loaded.Bundle
	switch {
	case len(loaded.Items) > 0:
		return loaded, nil
	case bundle.Linked():
		return app.LoadedBundle{Bundle: bundle}, fmt.Errorf("bundle %s has no skills; add some to its bundle file in %s", bundle.Name, app.LinkedFrom(bundle))
	default:
		return app.LoadedBundle{Bundle: bundle}, fmt.Errorf("bundle %s has no skills: the bundles it extends have none it does not exclude", bundle.Name)
	}
}

// installAll installs items, reports those it could not install and saves
// the lockfile.
func (b *bundleInstaller) installAll(cmd *cobra.Command, items []app.BundleItem) error {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	var errs []error
	for _, item := range items {
		entry, err := b.installItem(cmd, item)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		fmt.Fprintf(out, "installed %s (%s) for %s\n", entry.Name, install.Describe(entry), strings.Join(entry.Agents, ", "))
	}
	for _, err := range errs {
		fmt.Fprintf(errOut, "skipping %v\n", err)
	}
	if err := b.installer.Lock.Save(); err != nil {
		return err
	}
	if len(errs) > 0 {
		return fmt.Errorf("%d of %d skill(s) could not be installed", len(errs), len(items))
	}
	return nil
}

// installItem installs the skill of item.
func (b *bundleInstaller) installItem(cmd *cobra.Command, item app.BundleItem) (lock.Entry, error) {
	if item.Err != nil {
		return lock.Entry{}, fmt.Errorf("%s: %w", item.Entry.Name, item.Err)
	}
	selector := item.Selector()
	request, err := b.application.Prepare(cmd.Context(), b.installer, item.Checkout, item.Skill, selector, b.refresher.Refresh(item.Checkout, selector))
	if err != nil {
		return lock.Entry{}, err
	}
	request.Agents, request.Tracking, request.Force, request.Bundle = b.agents, b.tracking, b.force, b.bundleName
	applyTracking(cmd.ErrOrStderr(), &request, item.Skill, selector.Version)
	warnLenient(cmd.ErrOrStderr(), request.Skill)
	entry, err := b.installer.Install(request)
	if err != nil {
		return lock.Entry{}, fmt.Errorf("%s: %w", item.Entry.Name, err)
	}
	return entry, nil
}

func newBundleExportCommand() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "export <bundle>",
		Short: "Write a bundle as YAML, to share it",
		Long: `Write a bundle as a YAML document to standard output or a file, to import it
on another machine with "faehigkeiten bundle import". Skills from local
directories only work where that directory exists. A linked bundle is
written with its bundle repository instead of its skills.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			appConfig, err := config.Load()
			if err != nil {
				return err
			}
			exported, err := findBundle(appConfig, args[0])
			if err != nil {
				return err
			}
			data, err := config.MarshalBundle(exported)
			if err != nil {
				return err
			}
			if output == "" || output == "-" {
				_, err = cmd.OutOrStdout().Write(data)
				return err
			}
			if err := os.WriteFile(output, data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "exported %s to %s\n", exported.Name, output)
			return nil
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write (default: standard output)")
	return cmd
}

func newBundleImportCommand() *cobra.Command {
	var (
		name  string
		ref   string
		force bool
	)
	cmd := &cobra.Command{
		Use:   "import <file|bundle-repository[#bundle]|->",
		Short: "Add a bundle exported with `bundle export`, or link a bundle repository",
		Long: `Add a bundle from a file written by "faehigkeiten bundle export", or link a
bundle repository: a git repository or directory with a .bundle.yaml (or
.bundle.yml, .bundle.json) file in its root. The skills of a linked bundle
are read from that file whenever it is shown or installed, so they follow
the repository; change them there.

A bundle file that defines several bundles links all of them, each under
its own name; name one as repo#bundle to link only that one.`,
		Example: `  faehigkeiten bundle import go-starter.yaml
  faehigkeiten bundle import my-org/go-bundle --name go
  faehigkeiten bundle import ~/code/team-bundle --ref main
  faehigkeiten bundle import my-org/bundles#web --name frontend`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			imports, err := readImport(cmd, args[0], ref, name)
			if err != nil {
				return err
			}
			err = changeConfig(func(appConfig *config.Config) error { return bundlePutImports(appConfig, imports, force) })
			if err != nil {
				return err
			}
			for _, imported := range imports {
				fmt.Fprintln(cmd.OutOrStdout(), imported.msg)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "import the bundle under this name")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of a bundle repository")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "replace a bundle with the same name")
	return cmd
}

// bundlePutImports saves the bundles of imports in appConfig. Bundles with
// the same name are only replaced with force.
func bundlePutImports(appConfig *config.Config, imports []bundleImport, force bool) error {
	for _, imported := range imports {
		if _, exists := appConfig.Bundle(imported.bundle.Name); exists && !force {
			return fmt.Errorf("%w: %s; pass --force to replace it or --name to import it under another name", config.ErrBundleExists, imported.bundle.Name)
		}
		if err := appConfig.PutBundle(imported.bundle); err != nil {
			return err
		}
	}
	return nil
}

// bundleImport is a bundle to import and the message reporting it.
type bundleImport struct {
	bundle config.Bundle
	msg    string
}

// readImport reads the bundles to import from arg, a file, "-" for standard
// input or a bundle repository (all its bundles, or one as repo#bundle). A
// single bundle is named name if it is set.
func readImport(cmd *cobra.Command, arg, ref, name string) ([]bundleImport, error) {
	fileInfo, statErr := os.Stat(arg)
	if arg != "-" && (statErr != nil || fileInfo.IsDir()) {
		return bundleReadRepoArg(cmd, arg, ref, name)
	}
	if ref != "" {
		return nil, errors.New("--ref only applies to bundle repositories")
	}
	var data []byte
	var err error
	if arg == "-" {
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(arg)
	}
	if err != nil {
		return nil, err
	}
	parsed, err := config.ParseBundle(data)
	if err != nil {
		return nil, err
	}
	if name != "" {
		parsed.Name = name
	}
	message := fmt.Sprintf("imported bundle %s (%d skills)", parsed.Name, len(parsed.Skills))
	if parsed.Linked() {
		message = fmt.Sprintf("imported bundle %s from %s", parsed.Name, app.LinkedFrom(parsed))
	}
	return []bundleImport{{bundle: parsed, msg: message}}, nil
}

// bundleReadRepoArg reads the bundles to import from arg, which is not a
// file and so has to be a bundle repository.
func bundleReadRepoArg(cmd *cobra.Command, arg, ref, name string) ([]bundleImport, error) {
	if err := app.CheckImportPath(arg); err != nil {
		return nil, err
	}
	repo, pick := app.SplitBundleSource(arg)
	if _, err := source.Normalize(repo); err != nil {
		return nil, fmt.Errorf("%s is neither a file nor a bundle repository", arg)
	}
	application, err := app.New()
	if err != nil {
		return nil, err
	}
	return readRepoImport(cmd, application, repo, ref, pick, name)
}

// readRepoImport links the bundle pick of the bundle repository repo, or
// every bundle of it when pick is empty.
func readRepoImport(cmd *cobra.Command, application *app.App, repo, ref, pick, name string) ([]bundleImport, error) {
	bundleRepo, err := application.ReadBundleRepo(cmd.Context(), repo, ref, true)
	if err != nil {
		return nil, err
	}
	chosen := bundleRepo.File.Bundles
	if pick != "" {
		picked, err := bundleRepo.Bundle(pick)
		if err != nil {
			return nil, err
		}
		chosen = []config.Bundle{picked}
	}
	if len(chosen) > 1 && name != "" {
		return nil, fmt.Errorf("--name needs a single bundle, and %s defines %d: name one as %s#<bundle>", bundleRepo.Name(), len(chosen), bundleRepo.Src)
	}
	imports := make([]bundleImport, len(chosen))
	for i, fileBundle := range chosen {
		linked, err := bundleRepo.Link(fileBundle, name)
		if err != nil {
			return nil, err
		}
		imports[i] = bundleImport{bundle: linked, msg: fmt.Sprintf("imported bundle %s from %s (%d skills)", linked.Name, app.LinkedFrom(linked), len(fileBundle.Skills))}
	}
	return imports, nil
}

// bundlesColumn lists bundle names for a table.
func bundlesColumn(names []string) string { return dash(strings.Join(names, ",")) }

// inBundle reports whether names contains bundle, ignoring case.
func inBundle(names []string, bundle string) bool {
	return slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, bundle) })
}
