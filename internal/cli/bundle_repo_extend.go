package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

func newBundleRepoExtendCommand(dir *string) *cobra.Command {
	var bundle, ref string
	cmd := &cobra.Command{
		Use:   "extend <parent>...",
		Short: "Make a bundle of the bundle file inherit the skills of other bundles",
		Long: `Make a bundle of the bundle file inherit the skills of other bundles:
bundles of the same file by name, or bundles of other bundle repositories
as <repository>[#bundle] (with --ref for a branch or tag). In a git
repository, other repositories can only be owner/repo or git URLs.
"faehigkeiten bundle repo check" reads them as others will.`,
		Example: `  faehigkeiten bundle repo extend -b web base
  faehigkeiten bundle repo extend my-org/shared#go --ref v2`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			refs, err := parseParents(args, ref)
			if err != nil {
				return err
			}
			var added []string
			var name string
			_, err = changeBundleDir(*dir, func(d *app.BundleDir) error {
				if name, err = pickBundle(d, bundle); err != nil {
					return err
				}
				raw, err := d.File.Bundle(name)
				if err != nil {
					return err
				}
				file, err := d.Read()
				if err != nil {
					return err
				}
				norm, _ := file.Find(name)
				for _, r := range refs {
					w, err := d.WriteRef(r)
					if err != nil {
						return err
					}
					read := r
					if read.Local() || d.Own(read.Source, read.Ref) {
						read = w
					}
					if slices.ContainsFunc(norm.Extends, read.Same) {
						fmt.Fprintf(cmd.OutOrStdout(), "%s already extends %s\n", name, r)
						continue
					}
					raw.Extends = append(raw.Extends, w)
					norm.Extends = append(norm.Extends, read)
					added = append(added, w.String())
				}
				return d.File.SetExtends(name, raw.Extends)
			})
			if err != nil {
				return err
			}
			if len(added) > 0 {
				fmt.Fprintf(cmd.OutOrStdout(), "%s now extends %s\n", name, strings.Join(added, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the bundle repositories named")
	return cmd
}

func newBundleRepoUnextendCommand(dir *string) *cobra.Command {
	var bundle string
	cmd := &cobra.Command{
		Use:   "unextend <parent>...",
		Short: "Stop a bundle of the bundle file inheriting the skills of other bundles",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var removed []string
			var name string
			_, err := changeBundleDir(*dir, func(d *app.BundleDir) error {
				var err error
				if name, err = pickBundle(d, bundle); err != nil {
					return err
				}
				raw, err := d.File.Bundle(name)
				if err != nil {
					return err
				}
				refs := slices.Clone(raw.Extends)
				for _, arg := range args {
					i := slices.IndexFunc(refs, func(r config.BundleRef) bool {
						if matchesParent(r, arg) {
							return true
						}
						p, err := config.ParseBundleRef(arg)
						return err == nil && !p.Local() && !r.Local() && strings.EqualFold(p.Bundle, r.Bundle) && d.SameSource(r.Source, p.Source)
					})
					if i < 0 {
						return fmt.Errorf("%s does not extend %s (it extends %s)", name, arg, refsColumn(raw.Extends))
					}
					removed = append(removed, refs[i].String())
					refs = slices.Delete(refs, i, i+1)
				}
				return d.File.SetExtends(name, refs)
			})
			if err != nil {
				return err
			}
			for _, r := range removed {
				fmt.Fprintf(cmd.OutOrStdout(), "%s no longer extends %s\n", name, r)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	return cmd
}

func newBundleRepoExcludeCommand(dir *string) *cobra.Command {
	var bundle, from string
	cmd := &cobra.Command{
		Use:   "exclude <skill>...",
		Short: "Leave out skills a bundle of the bundle file inherits",
		Long: `Leave out skills that a bundle of the bundle file inherits from the bundles
it extends, by name or path (--from tells skills of several sources with
the same name apart). The parents are read as others will read them.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if from != "" {
				if src, err := source.Normalize(from); err == nil {
					from = src
				}
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			_, err = changeBundleDir(*dir, func(d *app.BundleDir) error {
				name, err := pickBundle(d, bundle)
				if err != nil {
					return err
				}
				raw, err := d.File.Bundle(name)
				if err != nil {
					return err
				}
				if !raw.Inherits() {
					return fmt.Errorf("bundle %s extends no other bundle: remove its own skills with `faehigkeiten bundle repo rm`", name)
				}
				ex, err := a.ExpandDirBundle(cmd.Context(), d, name, true)
				if err != nil {
					return err
				}
				inh := inherited(ex)
				all := make([]config.BundleSkill, len(inh))
				for i, s := range inh {
					all[i] = s.Skill
				}
				for _, sel := range args {
					s, err := selectBundleSkill(config.Bundle{Name: name, Skills: all}, from, sel)
					if err != nil {
						return fmt.Errorf("%s does not inherit %s", name, sel)
					}
					if slices.ContainsFunc(ex.Bundle.Exclude, func(e config.BundleExclude) bool { return e.Matches(s) }) {
						fmt.Fprintf(cmd.OutOrStdout(), "%s is excluded from %s already\n", s.Name, name)
						continue
					}
					e, err := d.WriteExclude(config.ExcludeFor(s, all))
					if err != nil {
						return err
					}
					raw.Exclude = append(raw.Exclude, e)
					ex.Bundle.Exclude = append(ex.Bundle.Exclude, config.ExcludeFor(s, all))
					fmt.Fprintf(cmd.OutOrStdout(), "excluded %s (from %s)\n", s.Name, inh[slices.Index(all, s)].From)
				}
				return d.File.SetExclude(name, raw.Exclude)
			})
			return err
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several inherited ones share a name")
	return cmd
}

func newBundleRepoIncludeCommand(dir *string) *cobra.Command {
	var bundle string
	cmd := &cobra.Command{
		Use:   "include <skill>...",
		Short: "Take back inherited skills a bundle of the bundle file excludes",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := changeBundleDir(*dir, func(d *app.BundleDir) error {
				name, err := pickBundle(d, bundle)
				if err != nil {
					return err
				}
				raw, err := d.File.Bundle(name)
				if err != nil {
					return err
				}
				ex, err := removeExcludes(name, raw.Exclude, args)
				if err != nil {
					return err
				}
				return d.File.SetExclude(name, ex)
			})
			if err != nil {
				return err
			}
			for _, n := range args {
				fmt.Fprintf(cmd.OutOrStdout(), "included %s again\n", n)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	return cmd
}

// publishedInheritance returns the parents and exclusions of the saved
// bundle b as the bundle file of d writes them, which defines the bundles
// named names once b is published. A saved parent becomes the bundle of the
// file with its name, or the bundle repository it is linked to.
func publishedInheritance(d *app.BundleDir, cfg *config.Config, b config.Bundle, names []string) ([]config.BundleRef, []config.BundleExclude, error) {
	var refs []config.BundleRef
	for _, r := range b.Extends {
		if r.Local() {
			p, ok := cfg.Bundle(r.Bundle)
			switch {
			case ok && p.Linked():
				r = config.BundleRef{Source: p.Source, Ref: p.Ref, Bundle: p.RepoBundle}
			case slices.ContainsFunc(names, func(n string) bool { return strings.EqualFold(n, r.Bundle) }):
				refs = append(refs, r)
				continue
			default:
				return nil, nil, fmt.Errorf("%s extends the saved bundle %s, which the bundle file does not define: publish %s to it first", b.Name, r.Bundle, r.Bundle)
			}
		}
		w, err := d.WriteRef(r)
		if err != nil {
			return nil, nil, fmt.Errorf("%s extends %s: %w", b.Name, r, err)
		}
		refs = append(refs, w)
	}
	var ex []config.BundleExclude
	for _, e := range b.Exclude {
		// A path without a url matches that path from any source in the
		// configuration, but a bundle file reads it as its own repository.
		if e.Path != "" && e.URL == "" {
			return nil, nil, fmt.Errorf("%s excludes %s from any source, which a bundle file cannot say: give the exclusion the url of the skill, or exclude it by name alone", b.Name, e)
		}
		w, err := d.WriteExclude(e)
		if err != nil {
			return nil, nil, fmt.Errorf("%s excludes %s: %w", b.Name, e, err)
		}
		ex = append(ex, w)
	}
	return refs, ex, nil
}
