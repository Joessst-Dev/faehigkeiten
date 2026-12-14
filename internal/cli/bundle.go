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

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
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

// findBundle returns the bundle named name in cfg.
func findBundle(cfg *config.Config, name string) (config.Bundle, error) {
	b, ok := cfg.Bundle(name)
	if !ok {
		return b, fmt.Errorf("%w: %s (see `faehigkeiten bundle list`)", config.ErrBundleNotFound, name)
	}
	return b, nil
}

// bundleOrSource returns the bundle named arg, or else, if arg is a bundle
// repository (or one of its bundles, as repo#bundle), a bundle linked to it,
// named by its bundle file once it is resolved. ref is the branch or tag of a
// bundle repository.
func bundleOrSource(cfg *config.Config, arg, ref string) (config.Bundle, error) {
	if b, ok := cfg.Bundle(arg); ok {
		if ref != "" {
			return b, fmt.Errorf("--ref only applies to bundle repositories, and %s is a saved bundle", b.Name)
		}
		return b, nil
	}
	if !app.IsBundleSource(arg) {
		return findBundle(cfg, arg)
	}
	repo, pick := app.SplitBundleSource(arg)
	src, err := source.Normalize(repo)
	if err != nil {
		return config.Bundle{}, err
	}
	return config.Bundle{Source: src, Ref: ref, RepoBundle: pick}, nil
}

// changeConfig loads the config file, applies change and saves it.
func changeConfig(change func(*config.Config) error) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := change(cfg); err != nil {
		return err
	}
	return cfg.Save()
}

// bundleVersion describes which version of s a bundle installs.
func bundleVersion(s config.BundleSkill) string {
	if s.Version == "" {
		return "latest"
	}
	return install.PinLabel(s.Version)
}

func newBundleCreateCommand() *cobra.Command {
	var (
		desc, ref string
		extends   []string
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
			refs, err := parseParents(extends, ref)
			if err != nil {
				return err
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			b := config.Bundle{Name: args[0], Description: desc, Extends: refs}
			if err := a.Config.CreateBundle(b); err != nil {
				return err
			}
			if b.Inherits() {
				if err := checkExpands(cmd, a, b); err != nil {
					return err
				}
			}
			if err := a.Config.Save(); err != nil {
				return err
			}
			msg := "created bundle " + args[0]
			if b.Inherits() {
				msg += ", extending " + refsColumn(refs)
			}
			fmt.Fprintln(cmd.OutOrStdout(), msg)
			return nil
		},
	}
	cmd.Flags().StringVarP(&desc, "description", "d", "", "description of the bundle")
	cmd.Flags().StringSliceVar(&extends, "extends", nil, "bundles to inherit the skills of (comma separated or repeated)")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the bundle repositories in --extends")
	return cmd
}

func newBundleAddCommand() *cobra.Command {
	var (
		scope     scopeFlags
		ref       string
		installed bool
	)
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
			name := args[0]
			if err := config.ValidateBundleName(name); err != nil {
				return err
			}
			switch {
			case installed && ref != "":
				return errors.New("--ref cannot be combined with --installed")
			case !installed && (scope.global || scope.project != ""):
				return errors.New("--global and --project need --installed")
			case !installed && len(args) < 3:
				return errors.New("name a source and the skills to add, or use --installed")
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			if b, ok := a.Config.Bundle(name); ok && b.Linked() {
				return config.LinkedError(b)
			}
			var skills []config.BundleSkill
			if installed {
				skills, err = installedBundleSkills(a, &scope, args[1:], cmd.ErrOrStderr())
			} else {
				skills, err = sourceBundleSkills(cmd, a, args[1], ref, args[2:])
			}
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if _, ok := a.Config.Bundle(name); !ok {
				fmt.Fprintln(out, "created bundle", name)
			}
			for _, s := range skills {
				change, err := a.Config.AddToBundle(name, s)
				if err != nil {
					return err
				}
				switch change {
				case config.BundleAdded:
					fmt.Fprintf(out, "added %s (%s)\n", s.Name, bundleVersion(s))
				case config.BundleUpdated:
					fmt.Fprintf(out, "updated %s (%s)\n", s.Name, bundleVersion(s))
				default:
					fmt.Fprintf(out, "%s is already in %s\n", s.Name, name)
				}
			}
			return a.Config.Save()
		},
	}
	scope.register(cmd)
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	cmd.Flags().BoolVar(&installed, "installed", false, "add skills installed in the target instead of skills of a source")
	return cmd
}

// sourceBundleSkills loads src and returns the skills named by selectors
// (skill[@version]) as bundle skills. Versions are checked against the
// history of each skill.
func sourceBundleSkills(cmd *cobra.Command, a *app.App, src, ref string, selectors []string) ([]config.BundleSkill, error) {
	co, selected, versions, err := a.SelectVersions(cmd.Context(), src, ref, selectors)
	if err != nil {
		return nil, err
	}
	out := make([]config.BundleSkill, len(selected))
	for i, s := range selected {
		out[i] = app.NewBundleSkill(co, ref, s, versions[i])
	}
	return out, nil
}

// installedBundleSkills returns the skills installed in the target of scope
// as bundle skills: the named ones, or all. Local-only skills are skipped
// with a message on w.
func installedBundleSkills(a *app.App, scope *scopeFlags, names []string, w io.Writer) ([]config.BundleSkill, error) {
	in, err := scope.installer(a)
	if err != nil {
		return nil, err
	}
	entries := in.Lock.Skills
	if len(names) > 0 {
		entries = nil
		for _, n := range names {
			e, ok := in.Lock.Get(n)
			if !ok {
				return nil, fmt.Errorf("no skill named %q is managed in this target", n)
			}
			entries = append(entries, e)
		}
	}
	skills, skipped := app.BundleSkillsFromInstalled(entries)
	for _, n := range skipped {
		fmt.Fprintf(w, "skipping %s: it is local only and has no source\n", n)
	}
	if len(skills) == 0 {
		return nil, errors.New("no installed skills with a source in this target")
	}
	return skills, nil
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
			if from != "" {
				if src, err := source.Normalize(from); err == nil {
					from = src
				}
			}
			// Nothing is saved if any selector fails, so the removals are only
			// reported once the config is written.
			var removed []string
			err := changeConfig(func(cfg *config.Config) error {
				for _, sel := range args[1:] {
					b, err := findBundle(cfg, args[0])
					if err != nil {
						return err
					}
					if b.Linked() {
						return config.LinkedError(b)
					}
					s, err := selectBundleSkill(b, from, sel)
					if err != nil && b.Inherits() {
						return fmt.Errorf("%w; to leave out an inherited skill, use `faehigkeiten bundle exclude %s %s`", err, b.Name, sel)
					}
					if err != nil {
						return err
					}
					cfg.RemoveFromBundle(b.Name, s.URL, s.Path)
					removed = append(removed, s.Name)
				}
				return nil
			})
			if err != nil {
				return err
			}
			for _, n := range removed {
				fmt.Fprintln(cmd.OutOrStdout(), "removed", n)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several in the bundle share a name")
	return cmd
}

// selectBundleSkill returns the skill of b named by sel, a path or a name,
// from the source src if it is set.
func selectBundleSkill(b config.Bundle, src, sel string) (config.BundleSkill, error) {
	fromSrc := func(s config.BundleSkill) bool { return src == "" || strings.EqualFold(s.URL, src) }
	p := strings.Trim(sel, "/")
	var matches []config.BundleSkill
	for _, s := range b.Skills {
		if s.Path == p && fromSrc(s) {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		for _, s := range b.Skills {
			if strings.EqualFold(s.Name, sel) && fromSrc(s) {
				matches = append(matches, s)
			}
		}
	}
	switch len(matches) {
	case 0:
		return config.BundleSkill{}, fmt.Errorf("%s is not in bundle %s", sel, b.Name)
	case 1:
		return matches[0], nil
	}
	descs := make([]string, len(matches))
	for i, s := range matches {
		descs[i] = s.Path + " from " + s.URL
	}
	return config.BundleSkill{}, fmt.Errorf("several skills in %s match %s: %s; name one by its path or pass --from", b.Name, sel, strings.Join(descs, ", "))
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
			err := changeConfig(func(cfg *config.Config) error {
				extenders = cfg.Extenders(args[0])
				if !cfg.DeleteBundle(args[0]) {
					_, err := findBundle(cfg, args[0])
					return err
				}
				return nil
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "deleted bundle", args[0])
			for _, n := range extenders {
				fmt.Fprintf(cmd.ErrOrStderr(), "note: %s extends %s: remove it with `faehigkeiten bundle unextend %s %s`\n", n, args[0], n, args[0])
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
			err := changeConfig(func(cfg *config.Config) error { return cfg.RenameBundle(args[0], args[1]) })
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
			return changeConfig(func(cfg *config.Config) error { return cfg.SetBundleDescription(args[0], args[1]) })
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
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			bundles := cfg.BundleList()
			if len(bundles) == 0 {
				fmt.Fprintln(out, "no bundles")
				return nil
			}
			config.SortBundles(bundles)
			inherits := slices.ContainsFunc(bundles, config.Bundle.Inherits)
			head := "NAME\tSKILLS\tSOURCE\tDESCRIPTION"
			if inherits {
				head = "NAME\tSKILLS\tSOURCE\tEXTENDS\tDESCRIPTION"
			}
			tw := newTable(out, head)
			for _, b := range bundles {
				// The skills of linked bundles and parents are not fetched for
				// the list: it counts the bundle's own skills.
				skills, from := strconv.Itoa(len(b.Skills)), "-"
				if b.Linked() {
					skills, from = "-", app.LinkedFrom(b)
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t", b.Name, skills, from)
				if inherits {
					fmt.Fprintf(tw, "%s\t", refsColumn(b.Extends))
				}
				fmt.Fprintf(tw, "%s\n", truncate(b.Description, 60))
			}
			return tw.Flush()
		},
	}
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
			a, err := app.New()
			if err != nil {
				return err
			}
			b, err := bundleOrSource(a.Config, args[0], ref)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if b.Linked() {
				r, err := a.ReadBundleRepo(cmd.Context(), b.Source, b.Ref, true)
				if err != nil {
					return err
				}
				if b.Name == "" && b.RepoBundle == "" && r.File.Multi {
					return showBundleRepo(out, r)
				}
				resolved, err := r.Resolve(b)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "bundle %s from %s\n", resolved.Name, app.LinkedFrom(resolved))
			}
			ex, err := a.ExpandBundle(cmd.Context(), b, true)
			if err != nil {
				return err
			}
			return printExpanded(out, cmd.ErrOrStderr(), ex)
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of a bundle repository")
	return cmd
}

// showBundleRepo lists the bundles of the bundle repository r.
func showBundleRepo(out io.Writer, r *app.BundleRepo) error {
	fmt.Fprintf(out, "bundle repository %s defines %d bundles; show one with %s#<bundle>\n", r.Name(), len(r.File.Bundles), r.Src)
	tw := newTable(out, "NAME\tSKILLS\tDESCRIPTION")
	for _, b := range r.File.Bundles {
		fmt.Fprintf(tw, "%s\t%d\t%s\n", b.Name, len(b.Skills), truncate(b.Description, 60))
	}
	return tw.Flush()
}

func newBundleInstallCommand() *cobra.Command {
	var (
		scope  scopeFlags
		agents []string
		track  string
		ref    string
		force  bool
	)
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
			tracking, err := parseTrack(track)
			if err != nil {
				return err
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			b, err := bundleOrSource(a.Config, args[0], ref)
			if err != nil {
				return err
			}
			if !b.Linked() && !b.Inherits() && len(b.Skills) == 0 {
				return fmt.Errorf("bundle %s has no skills; add some with `faehigkeiten bundle add`", b.Name)
			}
			t, err := scope.target(a)
			if err != nil {
				return err
			}
			targets, err := agentTargets(a, t, agents)
			if err != nil {
				return err
			}
			in, err := a.Installer(t)
			if err != nil {
				return err
			}
			out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
			b, items, err := a.LoadBundle(cmd.Context(), b, true)
			if err != nil {
				return err
			}
			items = slices.DeleteFunc(items, func(it app.BundleItem) bool { return it.Excluded })
			switch {
			case len(items) > 0:
			case b.Linked():
				return fmt.Errorf("bundle %s has no skills; add some to its bundle file in %s", b.Name, app.LinkedFrom(b))
			default:
				return fmt.Errorf("bundle %s has no skills: the bundles it extends have none it does not exclude", b.Name)
			}
			refresher := app.HistoryRefresher{}
			var errs []error
			for _, it := range items {
				if it.Err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", it.Entry.Name, it.Err))
					continue
				}
				sel := it.Selector()
				req, err := a.Prepare(cmd.Context(), in, it.Checkout, it.Skill, sel, refresher.Refresh(it.Checkout, sel))
				if err != nil {
					errs = append(errs, err)
					continue
				}
				req.Agents, req.Tracking, req.Force, req.Bundle = targets, tracking, force, b.Name
				applyTracking(errOut, &req, it.Skill, sel.Version)
				e, err := in.Install(req)
				if err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", it.Entry.Name, err))
					continue
				}
				fmt.Fprintf(out, "installed %s (%s) for %s\n", e.Name, install.Describe(e), strings.Join(e.Agents, ", "))
			}
			for _, err := range errs {
				fmt.Fprintf(errOut, "skipping %v\n", err)
			}
			if err := in.Lock.Save(); err != nil {
				return err
			}
			if len(errs) > 0 {
				return fmt.Errorf("%d of %d skill(s) could not be installed", len(errs), len(items))
			}
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().StringSliceVarP(&agents, "agent", "a", nil, "target agents (comma separated, see `faehigkeiten agents`)")
	cmd.Flags().StringVarP(&track, "track", "t", "", "tracking mode: version, hash or none")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of a bundle repository")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "overwrite existing skill directories")
	return cmd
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
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			b, err := findBundle(cfg, args[0])
			if err != nil {
				return err
			}
			data, err := config.MarshalBundle(b)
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
			fmt.Fprintf(cmd.OutOrStdout(), "exported %s to %s\n", b.Name, output)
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
			err = changeConfig(func(cfg *config.Config) error {
				for _, im := range imports {
					if _, exists := cfg.Bundle(im.bundle.Name); exists && !force {
						return fmt.Errorf("%w: %s; pass --force to replace it or --name to import it under another name", config.ErrBundleExists, im.bundle.Name)
					}
					if err := cfg.PutBundle(im.bundle); err != nil {
						return err
					}
				}
				return nil
			})
			if err != nil {
				return err
			}
			for _, im := range imports {
				fmt.Fprintln(cmd.OutOrStdout(), im.msg)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "import the bundle under this name")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of a bundle repository")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "replace a bundle with the same name")
	return cmd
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
	fi, statErr := os.Stat(arg)
	if arg != "-" && (statErr != nil || fi.IsDir()) {
		if err := app.CheckImportPath(arg); err != nil {
			return nil, err
		}
		repo, pick := app.SplitBundleSource(arg)
		if _, err := source.Normalize(repo); err != nil {
			return nil, fmt.Errorf("%s is neither a file nor a bundle repository", arg)
		}
		a, err := app.New()
		if err != nil {
			return nil, err
		}
		return readRepoImport(cmd, a, repo, ref, pick, name)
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
	b, err := config.ParseBundle(data)
	if err != nil {
		return nil, err
	}
	if name != "" {
		b.Name = name
	}
	msg := fmt.Sprintf("imported bundle %s (%d skills)", b.Name, len(b.Skills))
	if b.Linked() {
		msg = fmt.Sprintf("imported bundle %s from %s", b.Name, app.LinkedFrom(b))
	}
	return []bundleImport{{bundle: b, msg: msg}}, nil
}

// readRepoImport links the bundle pick of the bundle repository repo, or
// every bundle of it when pick is empty.
func readRepoImport(cmd *cobra.Command, a *app.App, repo, ref, pick, name string) ([]bundleImport, error) {
	r, err := a.ReadBundleRepo(cmd.Context(), repo, ref, true)
	if err != nil {
		return nil, err
	}
	chosen := r.File.Bundles
	if pick != "" {
		b, err := r.Bundle(pick)
		if err != nil {
			return nil, err
		}
		chosen = []config.Bundle{b}
	}
	if len(chosen) > 1 && name != "" {
		return nil, fmt.Errorf("--name needs a single bundle, and %s defines %d: name one as %s#<bundle>", r.Name(), len(chosen), r.Src)
	}
	out := make([]bundleImport, len(chosen))
	for i, fb := range chosen {
		b, err := r.Link(fb, name)
		if err != nil {
			return nil, err
		}
		out[i] = bundleImport{bundle: b, msg: fmt.Sprintf("imported bundle %s from %s (%d skills)", b.Name, app.LinkedFrom(b), len(fb.Skills))}
	}
	return out, nil
}

// bundlesColumn lists bundle names for a table.
func bundlesColumn(names []string) string { return dash(strings.Join(names, ",")) }

// inBundle reports whether names contains bundle, ignoring case.
func inBundle(names []string, bundle string) bool {
	return slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, bundle) })
}
