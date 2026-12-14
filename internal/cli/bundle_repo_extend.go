package cli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
)

// bundleRepoFlags are the flags of the `bundle repo` commands that change
// the parents and exclusions of a bundle. Each command registers only the
// ones it takes: extend --bundle and --ref, unextend --bundle, and exclude
// --bundle and --from.
type bundleRepoFlags struct {
	bundle string
	ref    string
	from   string
}

func newBundleRepoExtendCommand(dir *string) *cobra.Command {
	var flags bundleRepoFlags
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
			return runBundleRepoExtend(cmd, args, *dir, &flags)
		},
	}
	cmd.Flags().StringVarP(&flags.bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&flags.ref, "ref", "", "branch or tag of the bundle repositories named")
	return cmd
}

// runBundleRepoExtend makes a bundle of the bundle repository in dir extend
// the parents args.
func runBundleRepoExtend(cmd *cobra.Command, args []string, dir string, flags *bundleRepoFlags) error {
	parents, err := parseParents(args, flags.ref)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	var added []string
	var name string
	_, err = changeBundleDir(dir, func(bundleDir *app.BundleDir) error {
		var err error
		if name, err = pickBundle(bundleDir, flags.bundle); err != nil {
			return err
		}
		added, err = bundleRepoExtend(out, bundleDir, name, parents)
		return err
	})
	if err != nil {
		return err
	}
	if len(added) > 0 {
		fmt.Fprintf(out, "%s now extends %s\n", name, strings.Join(added, ", "))
	}
	return nil
}

// bundleRepoExtend adds parents to the bundle named name of bundleDir, unless
// it extends them already, and returns the added ones as the file writes
// them.
func bundleRepoExtend(out io.Writer, bundleDir *app.BundleDir, name string, parents []config.BundleRef) ([]string, error) {
	raw, err := bundleDir.File.Bundle(name)
	if err != nil {
		return nil, err
	}
	file, err := bundleDir.Read()
	if err != nil {
		return nil, err
	}
	normalized, _ := file.Find(name)
	var added []string
	for _, parent := range parents {
		addition, err := bundleRepoAddParent(bundleDir, &raw, &normalized, parent)
		if err != nil {
			return nil, err
		}
		if !addition.isNew {
			fmt.Fprintf(out, "%s already extends %s\n", name, parent)
			continue
		}
		added = append(added, addition.written.String())
	}
	return added, bundleDir.File.SetExtends(name, raw.Extends)
}

// parentAddition is a parent as the bundle file writes it, and whether it was
// added.
type parentAddition struct {
	written config.BundleRef
	isNew   bool
}

// bundleRepoAddParent adds parent to raw, a bundle as the file of bundleDir
// writes it, and to normalized, the same bundle as others read it, unless
// normalized extends it already. It returns parent as the file writes it and
// whether it was added.
func bundleRepoAddParent(bundleDir *app.BundleDir, raw, normalized *config.Bundle, parent config.BundleRef) (parentAddition, error) {
	written, err := bundleDir.WriteRef(parent)
	if err != nil {
		return parentAddition{}, err
	}
	read := parent
	if read.Local() || bundleDir.Own(read.Source, read.Ref) {
		read = written
	}
	if slices.ContainsFunc(normalized.Extends, read.Same) {
		return parentAddition{written: written}, nil
	}
	raw.Extends = append(raw.Extends, written)
	normalized.Extends = append(normalized.Extends, read)
	return parentAddition{written: written, isNew: true}, nil
}

func newBundleRepoUnextendCommand(dir *string) *cobra.Command {
	var flags bundleRepoFlags
	cmd := &cobra.Command{
		Use:   "unextend <parent>...",
		Short: "Stop a bundle of the bundle file inheriting the skills of other bundles",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleRepoUnextend(cmd, args, *dir, &flags)
		},
	}
	cmd.Flags().StringVarP(&flags.bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	return cmd
}

// runBundleRepoUnextend removes the parents args from a bundle of the bundle
// repository in dir.
func runBundleRepoUnextend(cmd *cobra.Command, args []string, dir string, flags *bundleRepoFlags) error {
	var removed []string
	var name string
	_, err := changeBundleDir(dir, func(bundleDir *app.BundleDir) error {
		var err error
		if name, err = pickBundle(bundleDir, flags.bundle); err != nil {
			return err
		}
		raw, err := bundleDir.File.Bundle(name)
		if err != nil {
			return err
		}
		matches := func(parent config.BundleRef, arg string) bool { return bundleRepoMatchesParent(bundleDir, parent, arg) }
		removal, err := bundleRemoveParents(name, raw.Extends, args, matches)
		removed = removal.removed
		if err != nil {
			return err
		}
		return bundleDir.File.SetExtends(name, removal.left)
	})
	if err != nil {
		return err
	}
	for _, removedParent := range removed {
		fmt.Fprintf(cmd.OutOrStdout(), "%s no longer extends %s\n", name, removedParent)
	}
	return nil
}

// bundleRepoMatchesParent reports whether arg names parent, a parent as the
// bundle file of bundleDir writes it: as matchesParent does, or as a bundle
// of the same bundle repository.
func bundleRepoMatchesParent(bundleDir *app.BundleDir, parent config.BundleRef, arg string) bool {
	if matchesParent(parent, arg) {
		return true
	}
	given, err := config.ParseBundleRef(arg)
	return err == nil && !given.Local() && !parent.Local() && strings.EqualFold(given.Bundle, parent.Bundle) && bundleDir.SameSource(parent.Source, given.Source)
}

func newBundleRepoExcludeCommand(dir *string) *cobra.Command {
	var flags bundleRepoFlags
	cmd := &cobra.Command{
		Use:   "exclude <skill>...",
		Short: "Leave out skills a bundle of the bundle file inherits",
		Long: `Leave out skills that a bundle of the bundle file inherits from the bundles
it extends, by name or path (--from tells skills of several sources with
the same name apart). The parents are read as others will read them.`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			flags.from = bundleNormalizeSource(flags.from)
			application, err := app.New()
			if err != nil {
				return err
			}
			_, err = changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				name, err := pickBundle(bundleDir, flags.bundle)
				if err != nil {
					return err
				}
				return bundleRepoExclude(cmd.Context(), cmd.OutOrStdout(), application, bundleDir, name, flags.from, args)
			})
			return err
		},
	}
	cmd.Flags().StringVarP(&flags.bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	cmd.Flags().StringVar(&flags.from, "from", "", "source of the skill, when several inherited ones share a name")
	return cmd
}

// bundleRepoExclude excludes the inherited skills named by selectors, from
// the source from if it is set, from the bundle named name of bundleDir, and
// reports each on out.
func bundleRepoExclude(ctx context.Context, out io.Writer, application *app.App, bundleDir *app.BundleDir, name, from string, selectors []string) error {
	raw, err := bundleDir.File.Bundle(name)
	if err != nil {
		return err
	}
	if !raw.Inherits() {
		return fmt.Errorf("bundle %s extends no other bundle: remove its own skills with `faehigkeiten bundle repo rm`", name)
	}
	expanded, err := application.ExpandDirBundle(ctx, bundleDir, name, true)
	if err != nil {
		return err
	}
	inheritance := newBundleInheritance(expanded)
	for _, selector := range selectors {
		found, err := inheritance.find(name, from, selector)
		if err != nil {
			return fmt.Errorf("%s does not inherit %s", name, selector)
		}
		if bundleExcludesSkill(expanded.Bundle.Exclude, found) {
			fmt.Fprintf(out, "%s is excluded from %s already\n", found.Name, name)
			continue
		}
		written, err := bundleDir.WriteExclude(inheritance.exclusion(found))
		if err != nil {
			return err
		}
		raw.Exclude = append(raw.Exclude, written)
		expanded.Bundle.Exclude = append(expanded.Bundle.Exclude, inheritance.exclusion(found))
		fmt.Fprintf(out, "excluded %s (from %s)\n", found.Name, inheritance.origin(found))
	}
	return bundleDir.File.SetExclude(name, raw.Exclude)
}

func newBundleRepoIncludeCommand(dir *string) *cobra.Command {
	var bundle string
	cmd := &cobra.Command{
		Use:   "include <skill>...",
		Short: "Take back inherited skills a bundle of the bundle file excludes",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := changeBundleDir(*dir, func(bundleDir *app.BundleDir) error {
				name, err := pickBundle(bundleDir, bundle)
				if err != nil {
					return err
				}
				raw, err := bundleDir.File.Bundle(name)
				if err != nil {
					return err
				}
				excludes, err := removeExcludes(name, raw.Exclude, args)
				if err != nil {
					return err
				}
				return bundleDir.File.SetExclude(name, excludes)
			})
			if err != nil {
				return err
			}
			for _, includedName := range args {
				fmt.Fprintf(cmd.OutOrStdout(), "included %s again\n", includedName)
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&bundle, "bundle", "b", "", "bundle to change, when the bundle file lists several")
	return cmd
}

// publishedInheritance returns the parents and exclusions of the saved
// bundle as the bundle file of bundleDir writes them, which defines the
// bundles named names once it is published. A saved parent becomes the
// bundle of the file with its name, or the bundle repository it is linked
// to.
func publishedInheritance(bundleDir *app.BundleDir, appConfig *config.Config, saved config.Bundle, names []string) (inheritance, error) {
	refs, err := bundlePublishedParents(bundleDir, appConfig, saved, names)
	if err != nil {
		return inheritance{}, err
	}
	excludes, err := bundlePublishedExcludes(bundleDir, saved)
	if err != nil {
		return inheritance{}, err
	}
	return inheritance{extends: refs, exclude: excludes}, nil
}

// inheritance is what a bundle inherits: its parents and its exclusions.
type inheritance struct {
	extends []config.BundleRef
	exclude []config.BundleExclude
}

// bundlePublishedParents returns the parents of the saved bundle as the
// bundle file of bundleDir writes them.
func bundlePublishedParents(bundleDir *app.BundleDir, appConfig *config.Config, saved config.Bundle, names []string) ([]config.BundleRef, error) {
	var refs []config.BundleRef
	for _, parent := range saved.Extends {
		published, err := bundlePublishedParent(appConfig, saved.Name, parent, names)
		if err != nil {
			return nil, err
		}
		resolved := published.ref
		if published.inFile {
			refs = append(refs, resolved)
			continue
		}
		written, err := bundleDir.WriteRef(resolved)
		if err != nil {
			return nil, fmt.Errorf("%s extends %s: %w", saved.Name, resolved, err)
		}
		refs = append(refs, written)
	}
	return refs, nil
}

// publishedParent is a parent of a saved bundle as it is published, and
// whether the bundle file defines it.
type publishedParent struct {
	ref    config.BundleRef
	inFile bool
}

// bundlePublishedParent resolves parent, a parent of the saved bundle named
// bundleName: a saved parent becomes the bundle repository it is linked to,
// or stays as it is when the bundle file defines it among names (then inFile
// is true).
func bundlePublishedParent(appConfig *config.Config, bundleName string, parent config.BundleRef, names []string) (publishedParent, error) {
	if !parent.Local() {
		return publishedParent{ref: parent}, nil
	}
	savedParent, ok := appConfig.Bundle(parent.Bundle)
	switch {
	case ok && savedParent.Linked():
		return publishedParent{ref: config.BundleRef{Source: savedParent.Source, Ref: savedParent.Ref, Bundle: savedParent.RepoBundle}}, nil
	case slices.ContainsFunc(names, func(name string) bool { return strings.EqualFold(name, parent.Bundle) }):
		return publishedParent{ref: parent, inFile: true}, nil
	}
	return publishedParent{}, fmt.Errorf("%s extends the saved bundle %s, which the bundle file does not define: publish %s to it first", bundleName, parent.Bundle, parent.Bundle)
}

// bundlePublishedExcludes returns the exclusions of the saved bundle as the
// bundle file of bundleDir writes them.
func bundlePublishedExcludes(bundleDir *app.BundleDir, saved config.Bundle) ([]config.BundleExclude, error) {
	var excludes []config.BundleExclude
	for _, exclude := range saved.Exclude {
		// A path without a url matches that path from any source in the
		// configuration, but a bundle file reads it as its own repository.
		if exclude.Path != "" && exclude.URL == "" {
			return nil, fmt.Errorf("%s excludes %s from any source, which a bundle file cannot say: give the exclusion the url of the skill, or exclude it by name alone", saved.Name, exclude)
		}
		written, err := bundleDir.WriteExclude(exclude)
		if err != nil {
			return nil, fmt.Errorf("%s excludes %s: %w", saved.Name, exclude, err)
		}
		excludes = append(excludes, written)
	}
	return excludes, nil
}
