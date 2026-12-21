package cli

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
)

func newBundleRepoCommand() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:   "repo",
		Short: "Write a bundle repository: its bundle file and skills",
		Long: `Set up and change a bundle repository: a git repository or directory with
a bundle file (.bundle.yaml, .bundle.yml or .bundle.json) that others link
with "faehigkeiten bundle import <repository>". The commands work on the
bundle file of the current directory, or of the one given with --dir. They
keep its comments and layout, and never write a file that others could not
read.

In a git repository, which others clone, skills can only come from
owner/repo and git URLs, besides the skills of the repository itself; in a
plain directory, also from directories, written relative to it.

When the bundle file lists several bundles, name the one to change with
--bundle. A bundle can extend other bundles of the file, or of other bundle
repositories ("bundle repo extend"), and leave out skills it inherits
("bundle repo exclude").`,
		Example: `  faehigkeiten bundle repo init team-bundle
  faehigkeiten bundle repo skill our-conventions -d "How we write Go"
  faehigkeiten bundle repo add samber/cc-skills-golang golang-cli golang-testing@1.2.0
  faehigkeiten bundle repo create web -d "Frontend"
  faehigkeiten bundle repo add -b web --local our-conventions
  faehigkeiten bundle repo extend -b web go
  faehigkeiten bundle repo publish go-starter
  faehigkeiten bundle repo check`,
	}
	cmd.PersistentFlags().StringVarP(&dir, "dir", "C", ".", "directory of the bundle repository")
	cmd.AddCommand(
		newBundleRepoInitCommand(&dir),
		newBundleRepoCreateCommand(&dir),
		newBundleRepoDeleteCommand(&dir),
		newBundleRepoRenameCommand(&dir),
		newBundleRepoDescribeCommand(&dir),
		newBundleRepoAddCommand(&dir),
		newBundleRepoRemoveCommand(&dir),
		newBundleRepoExtendCommand(&dir),
		newBundleRepoUnextendCommand(&dir),
		newBundleRepoExcludeCommand(&dir),
		newBundleRepoIncludeCommand(&dir),
		newBundleRepoSkillCommand(&dir),
		newBundleRepoPublishCommand(&dir),
		newBundleRepoShowCommand(&dir),
		newBundleRepoCheckCommand(&dir),
	)
	return cmd
}

// fileName names the bundle file of bundleDir.
func fileName(bundleDir *app.BundleDir) string { return filepath.Base(bundleDir.File.Path) }

// pickBundle returns the name of the bundle of bundleDir's bundle file named
// name, or with an empty name of its only bundle.
func pickBundle(bundleDir *app.BundleDir, name string) (string, error) {
	picked, err := bundleDir.File.Bundle(name)
	if errors.Is(err, config.ErrBundleAmbiguous) {
		return "", fmt.Errorf("%w: name one with --bundle", err)
	}
	return picked.Name, err
}

// changeBundleDir opens the bundle repository in dir, applies change and
// saves its bundle file.
func changeBundleDir(dir string, change func(*app.BundleDir) error) (*app.BundleDir, error) {
	bundleDir, err := app.OpenBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if err := change(bundleDir); err != nil {
		return nil, err
	}
	return bundleDir, bundleDir.File.Save()
}

// bundleReportConverted reports on out that the bundle file of bundleDir now
// lists several bundles, so links that name no bundle must now name first.
func bundleReportConverted(out io.Writer, bundleDir *app.BundleDir, first string) {
	fmt.Fprintf(out, "%s now lists several bundles: those linked to it without naming one must name %s, as <repository>#%s\n", fileName(bundleDir), first, first)
}

// bundleRepoNextSteps is what `bundle repo init` suggests to do next.
const bundleRepoNextSteps = `next:
  faehigkeiten bundle repo skill <name>             write a skill of your own
  faehigkeiten bundle repo add <source> <skill>...  add skills of other repositories
  faehigkeiten bundle repo check                    check it as others will read it
then commit and push it; others link it with "faehigkeiten bundle import <repository>"
`

func newBundleRepoInitCommand(dir *string) *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:   "init [directory]",
		Short: "Create a bundle repository: a bundle file and a skills directory",
		Long: `Create .bundle.yaml with an empty bundle, and a skills directory for the
skills of the repository itself, in the directory (created if needed; the
current one, or the one of --dir, without an argument). The bundle is named
after the directory unless --name is given.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			target := *dir
			if len(args) == 1 {
				target = args[0]
			}
			if name == "" {
				absoluteTarget, err := filepath.Abs(target)
				if err != nil {
					return err
				}
				name = config.BundleNameFrom(filepath.Base(absoluteTarget))
			}
			bundleDir, err := app.CreateBundleDir(target, config.Bundle{Name: name, Description: description})
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(bundleDir.Dir, "skills"), 0o755); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "created %s with bundle %s in %s\n", fileName(bundleDir), name, bundleDir.Dir)
			fmt.Fprint(out, bundleRepoNextSteps)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name of the bundle (default: the name of the directory)")
	cmd.Flags().StringVarP(&description, "description", "d", "", "description of the bundle")
	return cmd
}

func newBundleRepoCreateCommand(dir *string) *cobra.Command {
	var description string
	cmd := &cobra.Command{
		Use:   "create <bundle>",
		Short: "Add a bundle to the bundle file",
		Long: `Add an empty bundle to the bundle file. A file with the skills of a single
bundle is turned into a list of bundles first; bundles linked to the
repository without naming one (repo#bundle) then have to name one.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var converted bool
			var first string
			bundleDir, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				var err error
				if !bundleDir.File.Multi() {
					if first, err = pickBundle(bundleDir, ""); err != nil {
						return err
					}
				}
				converted, err = bundleDir.File.CreateBundle(config.Bundle{Name: args[0], Description: description})
				return err
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if converted {
				bundleReportConverted(out, bundleDir, first)
			}
			fmt.Fprintln(out, "created bundle", args[0])
			return nil
		},
	}
	cmd.Flags().StringVarP(&description, "description", "d", "", "description of the bundle")
	return cmd
}

func newBundleRepoDeleteCommand(dir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <bundle>",
		Short: "Remove a bundle from the bundle file",
		Long:  `Remove a bundle from the bundle file. Its skills stay in the repository.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				return bundleDir.File.DeleteBundle(args[0])
			})
			if err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "deleted bundle", args[0])
			return nil
		},
	}
}

func newBundleRepoRenameCommand(dir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "rename <bundle> <new-name>",
		Short: "Rename a bundle of the bundle file",
		Long: `Rename a bundle of the bundle file. Bundles linked to it by its old name
(repo#bundle) no longer find it.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var multi bool
			_, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				multi = bundleDir.File.Multi()
				return bundleDir.File.RenameBundle(args[0], args[1])
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "renamed bundle %s to %s\n", args[0], args[1])
			if multi {
				fmt.Fprintf(out, "bundles linked to <repository>#%s must be imported again as <repository>#%s\n", args[0], args[1])
			}
			return nil
		},
	}
}

func newBundleRepoDescribeCommand(dir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "describe <bundle> <description>",
		Short: `Set the description of a bundle of the bundle file ("" clears it)`,
		Args:  cobra.ExactArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			_, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				return bundleDir.File.SetDescription(args[0], args[1])
			})
			return err
		},
	}
}

// putSkills adds skills to the bundle named name of bundleDir and reports
// each.
func putSkills(out io.Writer, bundleDir *app.BundleDir, name string, skills []config.BundleSkill) error {
	for _, bundleSkill := range skills {
		change, err := bundleDir.File.PutSkill(name, bundleSkill)
		if err != nil {
			return err
		}
		bundleReportChange(out, change, bundleSkill, name)
	}
	return nil
}

// bundleRepoAddOptions are the flags of `bundle repo add`.
type bundleRepoAddOptions struct {
	bundle string
	ref    string
	local  bool
}

func newBundleRepoAddCommand(dir *string) *cobra.Command {
	var options bundleRepoAddOptions
	cmd := &cobra.Command{
		Use:   "add (<source> <skill[@version]>... | --local [skill[@version]...])",
		Short: "Add skills to a bundle of the bundle file",
		Long: `Add skills of a source to a bundle of the bundle file, or with --local
skills of the bundle repository itself; without names, all that the bundle
does not list yet.

Append @version to a skill to install that version pinned; @latest installs
the newest version again. Adding a skill that is in the bundle already
changes its version or branch. Versions of the repository's own skills are
looked up in its git history.`,
		Example: `  faehigkeiten bundle repo add samber/cc-skills-golang golang-cli golang-testing@1.2.0
  faehigkeiten bundle repo add --local
  faehigkeiten bundle repo add -b web --local our-conventions`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleRepoAdd(cmd, args, *dir, &options)
		},
	}
	cmd.Flags().StringVarP(&options.bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&options.ref, "ref", "", "branch or tag of the source")
	cmd.Flags().BoolVar(&options.local, "local", false, "add skills of the bundle repository itself")
	return cmd
}

// validate checks the flags of `bundle repo add` against the argCount
// arguments.
func (o *bundleRepoAddOptions) validate(argCount int) error {
	switch {
	case o.local && o.ref != "":
		return errors.New("--ref cannot be combined with --local: skills of the repository come from the branch or tag the bundle is linked with")
	case !o.local && argCount < 2:
		return errors.New("name a source and the skills to add, or use --local")
	}
	return nil
}

// selection returns the source and the selectors of the skills to add to the
// bundle named name of bundleDir: those of args, or with --local and no
// args, the skills of the repository that the bundle does not list, warning
// on warnings about those it skips.
func (o *bundleRepoAddOptions) selection(warnings io.Writer, bundleDir *app.BundleDir, name string, args []string) (addSelection, error) {
	if !o.local {
		return addSelection{sourceArg: args[0], selectors: args[1:]}, nil
	}
	if len(args) > 0 {
		return addSelection{sourceArg: bundleDir.Dir, selectors: args}, nil
	}
	selectors, err := unlistedSelectors(warnings, bundleDir, name)
	if err != nil {
		return addSelection{}, err
	}
	return addSelection{sourceArg: bundleDir.Dir, selectors: selectors}, nil
}

// addSelection is a source and the selectors (skill[@version]) of the skills
// to add from it.
type addSelection struct {
	sourceArg string
	selectors []string
}

// runBundleRepoAdd adds the skills named by args to a bundle of the bundle
// repository in dir.
func runBundleRepoAdd(cmd *cobra.Command, args []string, dir string, options *bundleRepoAddOptions) error {
	if err := options.validate(len(args)); err != nil {
		return err
	}
	bundleDir, err := app.OpenBundleDir(dir)
	if err != nil {
		return err
	}
	name, err := pickBundle(bundleDir, options.bundle)
	if err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	selection, err := options.selection(cmd.ErrOrStderr(), bundleDir, name, args)
	if err != nil {
		return err
	}
	found, err := sourceBundleSkills(cmd, application, selection.sourceArg, options.ref, selection.selectors)
	if err != nil {
		return err
	}
	skills, err := bundleDir.BundleSkills(found)
	if err != nil {
		return err
	}
	if err := putSkills(cmd.OutOrStdout(), bundleDir, name, skills); err != nil {
		return err
	}
	return bundleDir.File.Save()
}

// unlistedSelectors returns the paths of the skills of bundleDir that the
// bundle named name does not list, and warns on warnings about the skills it
// skips because their SKILL.md could not be parsed.
func unlistedSelectors(warnings io.Writer, bundleDir *app.BundleDir, name string) ([]string, error) {
	file, err := bundleDir.Read()
	if err != nil {
		return nil, err
	}
	listed, _ := file.Find(name)
	discovered, err := bundleDir.Skills()
	if err != nil {
		return nil, err
	}
	warnSkipped(warnings, discovered.Invalid)
	skills := discovered.Skills
	var paths []string
	for _, ownSkill := range skills {
		isListed := func(listedSkill config.BundleSkill) bool { return listedSkill.Is(bundleDir.Dir, ownSkill.Path) }
		if !slices.ContainsFunc(listed.Skills, isListed) {
			paths = append(paths, ownSkill.Path)
		}
	}
	if len(paths) == 0 {
		if len(skills) == 0 {
			return nil, fmt.Errorf("%s has no skills of its own: write one with `faehigkeiten bundle repo skill <name>`", filepath.Base(bundleDir.Dir))
		}
		return nil, fmt.Errorf("%s lists every skill of the repository already", name)
	}
	return paths, nil
}

func newBundleRepoRemoveCommand(dir *string) *cobra.Command {
	var bundle, from string
	cmd := &cobra.Command{
		Use:     "remove <skill>...",
		Aliases: []string{"rm"},
		Short:   "Remove skills from a bundle of the bundle file by name or path",
		Long: `Remove skills from a bundle of the bundle file. Skills of the repository
itself stay in it; delete their directories to remove them.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var removed []string
			_, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				name, err := pickBundle(bundleDir, bundle)
				if err != nil {
					return err
				}
				from = bundleNormalizeSource(from)
				removed, err = bundleRepoRemoveSkills(bundleDir, name, from, args)
				return err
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
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several in the bundle share a name")
	return cmd
}

// bundleRepoRemoveSkills removes the skills named by selectors, from the
// source from if it is set, from the bundle named name of bundleDir and
// returns their names. Every selector is resolved before any skill is
// removed, so all of them are matched against the same state of the file.
func bundleRepoRemoveSkills(bundleDir *app.BundleDir, name, from string, selectors []string) ([]string, error) {
	listed, err := bundleRepoListedSkills(bundleDir, name)
	if err != nil {
		return nil, err
	}
	var chosen []listedBundleSkill
	for _, selector := range selectors {
		found, err := selectBundleSkill(listed.normalized, from, selector)
		if err != nil {
			return nil, err
		}
		skill := listed.written(found)
		if !slices.Contains(chosen, skill) {
			chosen = append(chosen, skill)
		}
	}
	removed := make([]string, 0, len(chosen))
	for _, skill := range chosen {
		if _, err := bundleDir.File.RemoveSkill(name, skill.written.URL, skill.written.Path); err != nil {
			return nil, err
		}
		removed = append(removed, skill.name)
	}
	return removed, nil
}

// listedBundleSkill is a skill of a bundle file: its name and its entry as
// the file writes it.
type listedBundleSkill struct {
	name    string
	written config.BundleSkill
}

// bundleListedSkills holds the skills of a bundle twice, in the same order:
// with their sources normalized, to choose them by, and as the file writes
// them, to remove them by.
type bundleListedSkills struct {
	normalized config.Bundle
	raw        config.Bundle
}

// written returns the entry as the file writes it of found, a skill of the
// normalized bundle.
func (l bundleListedSkills) written(found config.BundleSkill) listedBundleSkill {
	return listedBundleSkill{name: found.Name, written: l.raw.Skills[slices.Index(l.normalized.Skills, found)]}
}

// bundleRepoListedSkills reads the skills of the bundle named name of
// bundleDir, which must not have been changed since it was opened: the
// normalized skills are read from the saved file.
func bundleRepoListedSkills(bundleDir *app.BundleDir, name string) (bundleListedSkills, error) {
	raw, err := bundleDir.File.Bundle(name)
	if err != nil {
		return bundleListedSkills{}, err
	}
	file, err := bundleDir.Read()
	if err != nil {
		return bundleListedSkills{}, err
	}
	normalized, _ := file.Find(name)
	if len(normalized.Skills) != len(raw.Skills) {
		return bundleListedSkills{}, fmt.Errorf("bundle %s of %s changed while it was read: try again", name, fileName(bundleDir))
	}
	return bundleListedSkills{normalized: normalized, raw: raw}, nil
}

func newBundleRepoSkillCommand(dir *string) *cobra.Command {
	var (
		bundle, description, path string
		noAdd                     bool
	)
	cmd := &cobra.Command{
		Use:   "skill <name>",
		Short: "Write a new skill in the bundle repository and add it to a bundle",
		Long: `Create a SKILL.md for a new skill of the bundle repository, in skills/<name>
unless --path is given, with its name, description and version 0.1.0, and
add it to a bundle of the bundle file (not with --no-add). Write its
instructions into the SKILL.md.`,
		Example: `  faehigkeiten bundle repo skill our-conventions -d "How we write Go services; use when writing Go"
  faehigkeiten bundle repo skill review --path agents/review -b web`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			bundleDir, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			var name string
			if !noAdd {
				if name, err = pickBundle(bundleDir, bundle); err != nil {
					return err
				}
			}
			scaffolded, err := bundleDir.ScaffoldSkill(path, args[0], description)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "created", scaffolded.Path+"/"+skill.FileName)
			if noAdd {
				return nil
			}
			if err := putSkills(out, bundleDir, name, []config.BundleSkill{scaffolded}); err != nil {
				return err
			}
			return bundleDir.File.Save()
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to add the skill to, when the bundle file lists several")
	cmd.Flags().StringVarP(&description, "description", "d", "", "description of the skill: what it does and when to use it")
	cmd.Flags().StringVar(&path, "path", "", "directory of the skill in the repository (default: skills/<name>)")
	cmd.Flags().BoolVar(&noAdd, "no-add", false, "only write the skill, without adding it to a bundle")
	return cmd
}

// bundleRepoPublishOptions are the flags of `bundle repo publish`.
type bundleRepoPublishOptions struct {
	nameInFile  string
	force, link bool
}

func newBundleRepoPublishCommand(dir *string) *cobra.Command {
	var options bundleRepoPublishOptions
	cmd := &cobra.Command{
		Use:   "publish <bundle>",
		Short: "Write a saved bundle into the bundle file",
		Long: `Write a bundle of your configuration into the bundle file, as a new bundle
(--force replaces the skills of one with the same name). A directory
without a bundle file gets one. Skills of the repository itself are written
as such.

With --link, the saved bundle is then linked to the repository through its
origin remote, so it follows the bundle file from then on: push the bundle
file before installing it.`,
		Example: `  faehigkeiten bundle repo publish go-starter -C ~/code/team-bundle
  faehigkeiten bundle repo publish go-starter --as go --link`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleRepoPublish(cmd, args[0], *dir, &options)
		},
	}
	cmd.Flags().StringVar(&options.nameInFile, "as", "", "name of the bundle in the bundle file (default: its name)")
	cmd.Flags().BoolVarP(&options.force, "force", "f", false, "replace the skills of a bundle with the same name")
	cmd.Flags().BoolVar(&options.link, "link", false, "link the saved bundle to the repository afterwards")
	return cmd
}

// runBundleRepoPublish writes the saved bundle named bundleName into the
// bundle file of the bundle repository in dir, and links it with --link.
func runBundleRepoPublish(cmd *cobra.Command, bundleName, dir string, options *bundleRepoPublishOptions) error {
	appConfig, err := config.Load()
	if err != nil {
		return err
	}
	saved, err := findBundle(appConfig, bundleName)
	if err != nil {
		return err
	}
	if saved.Linked() {
		return fmt.Errorf("bundle %s comes from %s already", saved.Name, app.LinkedFrom(saved))
	}
	name := cmp.Or(options.nameInFile, saved.Name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	bundleDir, err := app.InspectBundleDir(dir)
	if err != nil {
		return err
	}
	if options.link && bundleDir.Origin == "" {
		_, err := bundleDir.Link(name)
		return err
	}
	out := cmd.OutOrStdout()
	bundleDir, err = bundleRepoPublish(out, bundleDir, appConfig, saved, name, options.force)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "published bundle %s to %s (%d skills)\n", name, fileName(bundleDir), len(saved.Skills))
	if !options.link {
		return nil
	}
	return bundleRepoPublishLink(out, bundleDir, appConfig, saved, name)
}

// bundleRepoPublish writes saved as the bundle named name into the bundle
// file of bundleDir, creating the file if there is none, and returns the
// bundle repository it wrote.
func bundleRepoPublish(out io.Writer, bundleDir *app.BundleDir, appConfig *config.Config, saved config.Bundle, name string, force bool) (*app.BundleDir, error) {
	if len(config.BundleFilesIn(bundleDir.Dir)) > 0 {
		return publishInto(out, bundleDir.Dir, appConfig, saved, name, force)
	}
	inherited, err := publishedInheritance(bundleDir, appConfig, saved, []string{name})
	if err != nil {
		return nil, err
	}
	created, err := app.CreateBundleDir(bundleDir.Dir, config.Bundle{Name: name, Description: saved.Description, Skills: saved.Skills})
	if err != nil {
		return nil, err
	}
	if len(inherited.extends) == 0 && len(inherited.exclude) == 0 {
		return created, nil
	}
	if err := cmp.Or(created.File.SetExtends(name, inherited.extends), created.File.SetExclude(name, inherited.exclude)); err != nil {
		return nil, err
	}
	if err := created.File.Save(); err != nil {
		return nil, err
	}
	return created, nil
}

// bundleRepoPublishLink links the saved bundle to the bundle named name of
// bundleDir, through its origin remote.
func bundleRepoPublishLink(out io.Writer, bundleDir *app.BundleDir, appConfig *config.Config, saved config.Bundle, name string) error {
	linked, err := bundleDir.Link(name)
	if err != nil {
		return err
	}
	linked.Name = saved.Name
	if err := appConfig.PutBundle(linked); err != nil {
		return err
	}
	if err := appConfig.Save(); err != nil {
		return err
	}
	fmt.Fprintf(out, "bundle %s now comes from %s: commit and push %s before installing it\n", saved.Name, app.LinkedFrom(linked), fileName(bundleDir))
	return nil
}

// publishInto writes saved as the bundle named name into the bundle file of
// the bundle repository in dir, and returns it.
func publishInto(out io.Writer, dir string, appConfig *config.Config, saved config.Bundle, name string, force bool) (*app.BundleDir, error) {
	bundleDir, err := app.OpenBundleDir(dir)
	if err != nil {
		return nil, err
	}
	skills, err := bundleDir.BundleSkills(saved.Skills)
	if err != nil {
		return nil, err
	}
	file, err := bundleDir.File.Parse()
	if err != nil {
		return nil, err
	}
	inherited, err := publishedInheritance(bundleDir, appConfig, saved, append(file.Names(), name))
	if err != nil {
		return nil, err
	}
	existing, err := bundleDir.File.Bundle(name)
	switch {
	case errors.Is(err, config.ErrBundleNotFound):
		err = bundleRepoPublishNew(out, bundleDir, config.Bundle{Name: name, Description: saved.Description, Skills: skills})
	case err != nil:
		return nil, err
	case !force:
		return nil, fmt.Errorf("%w: %s in %s; pass --force to replace its skills or --as to publish it under another name", config.ErrBundleExists, existing.Name, fileName(bundleDir))
	default:
		err = bundleRepoReplaceSkills(bundleDir, existing.Name, skills, saved.Description)
	}
	if err != nil {
		return nil, err
	}
	if existing.Name == "" {
		existing.Name = name
	}
	if err := cmp.Or(bundleDir.File.SetExtends(existing.Name, inherited.extends), bundleDir.File.SetExclude(existing.Name, inherited.exclude)); err != nil {
		return nil, err
	}
	return bundleDir, bundleDir.File.Save()
}

// bundleRepoPublishNew adds published to the bundle file of bundleDir.
func bundleRepoPublishNew(out io.Writer, bundleDir *app.BundleDir, published config.Bundle) error {
	first, _ := pickBundle(bundleDir, "")
	converted, err := bundleDir.File.CreateBundle(published)
	if err != nil {
		return err
	}
	if converted {
		bundleReportConverted(out, bundleDir, first)
	}
	return nil
}

// bundleRepoReplaceSkills replaces the skills of the bundle named name of
// bundleDir, and its description unless description is empty.
func bundleRepoReplaceSkills(bundleDir *app.BundleDir, name string, skills []config.BundleSkill, description string) error {
	if err := bundleDir.File.SetSkills(name, skills); err != nil {
		return err
	}
	if description == "" {
		return nil
	}
	return bundleDir.File.SetDescription(name, description)
}

func newBundleRepoShowCommand(dir *string) *cobra.Command {
	return &cobra.Command{
		Use:     "show",
		Aliases: []string{"ls"},
		Short:   "List the bundles and skills of the bundle file",
		Long: `List the bundles of the bundle file and their skills, as the file writes
them, without fetching anything: the skills of bundles they extend are not
listed. "faehigkeiten bundle repo check" checks that they can be installed.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			bundleDir, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			file, err := bundleDir.File.Parse()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for i, fileBundle := range file.Bundles {
				if i > 0 {
					fmt.Fprintln(out)
				}
				if err := bundleRepoShowBundle(out, fileBundle); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

// bundleRepoShowBundle lists fileBundle, a bundle of a bundle file, and its
// skills as the file writes them.
func bundleRepoShowBundle(out io.Writer, fileBundle config.Bundle) error {
	fmt.Fprintf(out, "bundle %s", fileBundle.Name)
	if fileBundle.Description != "" {
		fmt.Fprintf(out, ": %s", truncate(fileBundle.Description, 70))
	}
	fmt.Fprintln(out)
	if fileBundle.Inherits() {
		fmt.Fprintf(out, "extends: %s\n", refsColumn(fileBundle.Extends))
	}
	if len(fileBundle.Exclude) > 0 {
		excludes := make([]string, len(fileBundle.Exclude))
		for i, exclude := range fileBundle.Exclude {
			excludes[i] = exclude.String()
		}
		fmt.Fprintf(out, "exclude: %s\n", strings.Join(excludes, ", "))
	}
	if len(fileBundle.Skills) == 0 {
		fmt.Fprintln(out, "no skills")
		return nil
	}
	table := newTable(out, "NAME\tVERSION\tSOURCE\tREF\tPATH")
	for _, bundleSkill := range fileBundle.Skills {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n", bundleSkill.Name, bundleVersion(bundleSkill), cmp.Or(bundleSkill.URL, "(this repository)"), dash(bundleSkill.Ref), bundleSkill.Path)
	}
	return table.Flush()
}

// bundleRepoCheckLong is the help text of `bundle repo check`.
const bundleRepoCheckLong = `Read the bundle file as others will and check that every skill is found in
its source and every pinned version in its history, and that the bundles
that bundles extend can be read. It warns about skills of the repository
that no bundle lists, about exclusions that leave out no inherited skill
and, in a git repository, about changes that are not committed, which
others do not get.

With --offline, sources are not fetched: only the bundle file, the skills
of the repository itself and the bundles it extends of its own are checked. Exits with status 1 if there
are errors, so it can run in CI.`

func newBundleRepoCheckCommand(dir *string) *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check that the bundles of the bundle file can be installed",
		Long:  bundleRepoCheckLong,
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runBundleRepoCheck(cmd, *dir, offline)
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "do not fetch sources: check only the file and the repository's own skills")
	return cmd
}

// runBundleRepoCheck checks the bundle file of the bundle repository in dir
// and reports its problems.
func runBundleRepoCheck(cmd *cobra.Command, dir string, offline bool) error {
	bundleDir, err := app.OpenBundleDir(dir)
	if err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	check, err := application.CheckBundleDir(cmd.Context(), bundleDir, offline)
	if err != nil {
		return err
	}
	file, problems := check.File, check.Problems
	out := cmd.OutOrStdout()
	errorCount, warningCount := 0, 0
	for _, problem := range problems {
		if problem.Warning {
			warningCount++
			fmt.Fprintln(out, "warning:", problem.Error())
		} else {
			errorCount++
			fmt.Fprintln(out, "error:", problem.Error())
		}
	}
	skillCount := 0
	for _, checked := range file.Bundles {
		skillCount += len(checked.Skills)
	}
	summary := fmt.Sprintf("checked %d bundle(s) with %d skill(s)", len(file.Bundles), skillCount)
	if offline {
		summary += " offline"
	}
	if errorCount+warningCount == 0 {
		fmt.Fprintln(out, summary+": ok")
		return nil
	}
	fmt.Fprintf(out, "%s: %d error(s), %d warning(s)\n", summary, errorCount, warningCount)
	if errorCount > 0 {
		return ExitError{Code: 1}
	}
	return nil
}
