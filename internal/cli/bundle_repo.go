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
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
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

// fileName names the bundle file of d.
func fileName(d *app.BundleDir) string { return filepath.Base(d.File.Path) }

// pickBundle returns the name of the bundle of d's bundle file named name, or
// with an empty name of its only bundle.
func pickBundle(d *app.BundleDir, name string) (string, error) {
	b, err := d.File.Bundle(name)
	if errors.Is(err, config.ErrBundleAmbiguous) {
		return "", fmt.Errorf("%w: name one with --bundle", err)
	}
	return b.Name, err
}

// changeBundleDir opens the bundle repository in dir, applies change and
// saves its bundle file.
func changeBundleDir(dir string, change func(*app.BundleDir) error) (*app.BundleDir, error) {
	d, err := app.OpenBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if err := change(d); err != nil {
		return nil, err
	}
	return d, d.File.Save()
}

func newBundleRepoInitCommand(dir *string) *cobra.Command {
	var name, desc string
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
				abs, err := filepath.Abs(target)
				if err != nil {
					return err
				}
				name = config.BundleNameFrom(filepath.Base(abs))
			}
			d, err := app.CreateBundleDir(target, config.Bundle{Name: name, Description: desc})
			if err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(d.Dir, "skills"), 0o755); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "created %s with bundle %s in %s\n", fileName(d), name, d.Dir)
			fmt.Fprint(out, `next:
  faehigkeiten bundle repo skill <name>             write a skill of your own
  faehigkeiten bundle repo add <source> <skill>...  add skills of other repositories
  faehigkeiten bundle repo check                    check it as others will read it
then commit and push it; others link it with "faehigkeiten bundle import <repository>"
`)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "name of the bundle (default: the name of the directory)")
	cmd.Flags().StringVarP(&desc, "description", "d", "", "description of the bundle")
	return cmd
}

func newBundleRepoCreateCommand(dir *string) *cobra.Command {
	var desc string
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
			d, err := changeBundleDir(*dir, func(d *app.BundleDir) error {
				var err error
				if !d.File.Multi() {
					if first, err = pickBundle(d, ""); err != nil {
						return err
					}
				}
				converted, err = d.File.CreateBundle(config.Bundle{Name: args[0], Description: desc})
				return err
			})
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if converted {
				fmt.Fprintf(out, "%s now lists several bundles: those linked to it without naming one must name %s, as <repository>#%s\n", fileName(d), first, first)
			}
			fmt.Fprintln(out, "created bundle", args[0])
			return nil
		},
	}
	cmd.Flags().StringVarP(&desc, "description", "d", "", "description of the bundle")
	return cmd
}

func newBundleRepoDeleteCommand(dir *string) *cobra.Command {
	return &cobra.Command{
		Use:   "delete <bundle>",
		Short: "Remove a bundle from the bundle file",
		Long:  `Remove a bundle from the bundle file. Its skills stay in the repository.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if _, err := changeBundleDir(*dir, func(d *app.BundleDir) error { return d.File.DeleteBundle(args[0]) }); err != nil {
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
			_, err := changeBundleDir(*dir, func(d *app.BundleDir) error {
				multi = d.File.Multi()
				return d.File.RenameBundle(args[0], args[1])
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
			_, err := changeBundleDir(*dir, func(d *app.BundleDir) error { return d.File.SetDescription(args[0], args[1]) })
			return err
		},
	}
}

// putSkills adds skills to the bundle named name of d and reports each.
func putSkills(out io.Writer, d *app.BundleDir, name string, skills []config.BundleSkill) error {
	for _, s := range skills {
		change, err := d.File.PutSkill(name, s)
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
	return nil
}

func newBundleRepoAddCommand(dir *string) *cobra.Command {
	var (
		bundle string
		ref    string
		local  bool
	)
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
			switch {
			case local && ref != "":
				return errors.New("--ref cannot be combined with --local: skills of the repository come from the branch or tag the bundle is linked with")
			case !local && len(args) < 2:
				return errors.New("name a source and the skills to add, or use --local")
			}
			d, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			name, err := pickBundle(d, bundle)
			if err != nil {
				return err
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			src, selectors := d.Dir, args
			if !local {
				src, selectors = args[0], args[1:]
			} else if len(selectors) == 0 {
				if selectors, err = unlistedSelectors(d, name); err != nil {
					return err
				}
			}
			found, err := sourceBundleSkills(cmd, a, src, ref, selectors)
			if err != nil {
				return err
			}
			skills, err := d.BundleSkills(found)
			if err != nil {
				return err
			}
			if err := putSkills(cmd.OutOrStdout(), d, name, skills); err != nil {
				return err
			}
			return d.File.Save()
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	cmd.Flags().BoolVar(&local, "local", false, "add skills of the bundle repository itself")
	return cmd
}

// unlistedSelectors returns the paths of the skills of d that the bundle named
// name does not list.
func unlistedSelectors(d *app.BundleDir, name string) ([]string, error) {
	file, err := d.Read()
	if err != nil {
		return nil, err
	}
	b, _ := file.Find(name)
	skills, err := d.Skills()
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, s := range skills {
		if !slices.ContainsFunc(b.Skills, func(x config.BundleSkill) bool { return x.Is(d.Dir, s.Path) }) {
			paths = append(paths, s.Path)
		}
	}
	if len(paths) == 0 {
		if len(skills) == 0 {
			return nil, fmt.Errorf("%s has no skills of its own: write one with `faehigkeiten bundle repo skill <name>`", filepath.Base(d.Dir))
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
			_, err := changeBundleDir(*dir, func(d *app.BundleDir) error {
				name, err := pickBundle(d, bundle)
				if err != nil {
					return err
				}
				if from != "" {
					if src, err := source.Normalize(from); err == nil {
						from = src
					}
				}
				for _, sel := range args {
					// Skills are chosen by their normalized sources and removed
					// as the file writes them, in the same order.
					raw, err := d.File.Bundle(name)
					if err != nil {
						return err
					}
					file, err := d.Read()
					if err != nil {
						return err
					}
					norm, _ := file.Find(name)
					s, err := selectBundleSkill(norm, from, sel)
					if err != nil {
						return err
					}
					w := raw.Skills[slices.Index(norm.Skills, s)]
					if _, err := d.File.RemoveSkill(name, w.URL, w.Path); err != nil {
						return err
					}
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
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several in the bundle share a name")
	return cmd
}

func newBundleRepoSkillCommand(dir *string) *cobra.Command {
	var (
		bundle, desc, path string
		noAdd              bool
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
			d, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			var name string
			if !noAdd {
				if name, err = pickBundle(d, bundle); err != nil {
					return err
				}
			}
			s, err := d.ScaffoldSkill(path, args[0], desc)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintln(out, "created", s.Path+"/"+skill.FileName)
			if noAdd {
				return nil
			}
			if err := putSkills(out, d, name, []config.BundleSkill{s}); err != nil {
				return err
			}
			return d.File.Save()
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to add the skill to, when the bundle file lists several")
	cmd.Flags().StringVarP(&desc, "description", "d", "", "description of the skill: what it does and when to use it")
	cmd.Flags().StringVar(&path, "path", "", "directory of the skill in the repository (default: skills/<name>)")
	cmd.Flags().BoolVar(&noAdd, "no-add", false, "only write the skill, without adding it to a bundle")
	return cmd
}

func newBundleRepoPublishCommand(dir *string) *cobra.Command {
	var (
		as          string
		force, link bool
	)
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
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			b, err := findBundle(cfg, args[0])
			if err != nil {
				return err
			}
			if b.Linked() {
				return fmt.Errorf("bundle %s comes from %s already", b.Name, app.LinkedFrom(b))
			}
			name := cmp.Or(as, b.Name)
			if err := os.MkdirAll(*dir, 0o755); err != nil {
				return err
			}
			d, err := app.InspectBundleDir(*dir)
			if err != nil {
				return err
			}
			if link && d.Origin == "" {
				_, err := d.Link(name)
				return err
			}
			out := cmd.OutOrStdout()
			if len(config.BundleFilesIn(d.Dir)) == 0 {
				refs, ex, err := publishedInheritance(d, cfg, b, []string{name})
				if err != nil {
					return err
				}
				if d, err = app.CreateBundleDir(d.Dir, config.Bundle{Name: name, Description: b.Description, Skills: b.Skills}); err != nil {
					return err
				}
				if len(refs) > 0 || len(ex) > 0 {
					if err := cmp.Or(d.File.SetExtends(name, refs), d.File.SetExclude(name, ex)); err != nil {
						return err
					}
					if err := d.File.Save(); err != nil {
						return err
					}
				}
			} else if d, err = publishInto(out, d.Dir, cfg, b, name, force); err != nil {
				return err
			}
			fmt.Fprintf(out, "published bundle %s to %s (%d skills)\n", name, fileName(d), len(b.Skills))
			if !link {
				return nil
			}
			l, err := d.Link(name)
			if err != nil {
				return err
			}
			l.Name = b.Name
			if err := cfg.PutBundle(l); err != nil {
				return err
			}
			if err := cfg.Save(); err != nil {
				return err
			}
			fmt.Fprintf(out, "bundle %s now comes from %s: commit and push %s before installing it\n", b.Name, app.LinkedFrom(l), fileName(d))
			return nil
		},
	}
	cmd.Flags().StringVar(&as, "as", "", "name of the bundle in the bundle file (default: its name)")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "replace the skills of a bundle with the same name")
	cmd.Flags().BoolVar(&link, "link", false, "link the saved bundle to the repository afterwards")
	return cmd
}

// publishInto writes b as the bundle named name into the bundle file of the
// bundle repository in dir, and returns it.
func publishInto(out io.Writer, dir string, cfg *config.Config, b config.Bundle, name string, force bool) (*app.BundleDir, error) {
	d, err := app.OpenBundleDir(dir)
	if err != nil {
		return nil, err
	}
	skills, err := d.BundleSkills(b.Skills)
	if err != nil {
		return nil, err
	}
	file, err := d.File.Parse()
	if err != nil {
		return nil, err
	}
	refs, ex, err := publishedInheritance(d, cfg, b, append(file.Names(), name))
	if err != nil {
		return nil, err
	}
	existing, err := d.File.Bundle(name)
	switch {
	case errors.Is(err, config.ErrBundleNotFound):
		first, _ := pickBundle(d, "")
		converted, err := d.File.CreateBundle(config.Bundle{Name: name, Description: b.Description, Skills: skills})
		if err != nil {
			return nil, err
		}
		if converted {
			fmt.Fprintf(out, "%s now lists several bundles: those linked to it without naming one must name %s, as <repository>#%s\n", fileName(d), first, first)
		}
	case err != nil:
		return nil, err
	case !force:
		return nil, fmt.Errorf("%w: %s in %s; pass --force to replace its skills or --as to publish it under another name", config.ErrBundleExists, existing.Name, fileName(d))
	default:
		if err := d.File.SetSkills(existing.Name, skills); err != nil {
			return nil, err
		}
		if b.Description != "" {
			if err := d.File.SetDescription(existing.Name, b.Description); err != nil {
				return nil, err
			}
		}
	}
	if existing.Name == "" {
		existing.Name = name
	}
	if err := cmp.Or(d.File.SetExtends(existing.Name, refs), d.File.SetExclude(existing.Name, ex)); err != nil {
		return nil, err
	}
	return d, d.File.Save()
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
			d, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			file, err := d.File.Parse()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for i, b := range file.Bundles {
				if i > 0 {
					fmt.Fprintln(out)
				}
				fmt.Fprintf(out, "bundle %s", b.Name)
				if b.Description != "" {
					fmt.Fprintf(out, ": %s", truncate(b.Description, 70))
				}
				fmt.Fprintln(out)
				if b.Inherits() {
					fmt.Fprintf(out, "extends: %s\n", refsColumn(b.Extends))
				}
				if len(b.Exclude) > 0 {
					ex := make([]string, len(b.Exclude))
					for i, e := range b.Exclude {
						ex[i] = e.String()
					}
					fmt.Fprintf(out, "exclude: %s\n", strings.Join(ex, ", "))
				}
				if len(b.Skills) == 0 {
					fmt.Fprintln(out, "no skills")
					continue
				}
				tw := newTable(out, "NAME\tVERSION\tSOURCE\tREF\tPATH")
				for _, s := range b.Skills {
					fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Name, bundleVersion(s), cmp.Or(s.URL, "(this repository)"), dash(s.Ref), s.Path)
				}
				if err := tw.Flush(); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func newBundleRepoCheckCommand(dir *string) *cobra.Command {
	var offline bool
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check that the bundles of the bundle file can be installed",
		Long: `Read the bundle file as others will and check that every skill is found in
its source and every pinned version in its history, and that the bundles
that bundles extend can be read. It warns about skills of the repository
that no bundle lists, about exclusions that leave out no inherited skill
and, in a git repository, about changes that are not committed, which
others do not get.

With --offline, sources are not fetched: only the bundle file, the skills
of the repository itself and the bundles it extends of its own are checked. Exits with status 1 if there
are errors, so it can run in CI.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			d, err := app.OpenBundleDir(*dir)
			if err != nil {
				return err
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			file, problems, err := a.CheckBundleDir(cmd.Context(), d, offline)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			errs, warnings := 0, 0
			for _, p := range problems {
				if p.Warning {
					warnings++
					fmt.Fprintln(out, "warning:", p.Error())
				} else {
					errs++
					fmt.Fprintln(out, "error:", p.Error())
				}
			}
			skills := 0
			for _, b := range file.Bundles {
				skills += len(b.Skills)
			}
			summary := fmt.Sprintf("checked %d bundle(s) with %d skill(s)", len(file.Bundles), skills)
			if offline {
				summary += " offline"
			}
			if errs+warnings == 0 {
				fmt.Fprintln(out, summary+": ok")
				return nil
			}
			fmt.Fprintf(out, "%s: %d error(s), %d warning(s)\n", summary, errs, warnings)
			if errs > 0 {
				return ExitError{Code: 1}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&offline, "offline", false, "do not fetch sources: check only the file and the repository's own skills")
	return cmd
}
