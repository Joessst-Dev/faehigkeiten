package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Joessst-Dev/faehigkeiten/internal/app"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// parseParents reads parents given on the command line: saved bundles by
// name, or bundle repositories as repo[#bundle], fetched with the branch or
// tag ref.
func parseParents(args []string, ref string) ([]config.BundleRef, error) {
	parents := make([]config.BundleRef, 0, len(args))
	repoCount := 0
	for _, arg := range args {
		parent, err := bundleParseParent(arg, ref)
		if err != nil {
			return nil, err
		}
		if !parent.Local() {
			repoCount++
		}
		parents = append(parents, parent)
	}
	if ref != "" && repoCount == 0 {
		return nil, errors.New("--ref only applies to parents that are bundle repositories")
	}
	return parents, nil
}

// bundleParseParent reads one parent given on the command line, with a
// normalized source and the branch or tag ref when it is a bundle
// repository.
func bundleParseParent(arg, ref string) (config.BundleRef, error) {
	parent, err := config.ParseBundleRef(arg)
	if err != nil || parent.Local() {
		return parent, err
	}
	if parent.Source, err = source.Normalize(parent.Source); err != nil {
		return parent, err
	}
	parent.Ref = ref
	return parent, nil
}

// refsColumn lists the parents of a bundle for a table.
func refsColumn(parents []config.BundleRef) string {
	names := make([]string, len(parents))
	for i, parent := range parents {
		names[i] = parent.String()
	}
	return dash(strings.Join(names, ","))
}

// checkExpands expands bundle, the saved bundle as it is about to be saved,
// so that parents that cannot be read are reported before it is.
func checkExpands(cmd *cobra.Command, application *app.App, bundle config.Bundle) error {
	if _, err := application.ExpandBundle(cmd.Context(), bundle, true); err != nil {
		return fmt.Errorf("bundle %s: %w", bundle.Name, err)
	}
	return nil
}

func newBundleExtendCommand() *cobra.Command {
	var ref string
	cmd := &cobra.Command{
		Use:   "extend <bundle> <parent>...",
		Short: "Make a bundle inherit the skills of other bundles",
		Long: `Make a bundle inherit the skills of other bundles: saved bundles by name, or
bundles of bundle repositories as <repository>[#bundle] (with --ref for a
branch or tag). Parents are read whenever the bundle is shown or installed;
their skills come first, in the order of the parents, and the bundle's own
skills replace inherited ones with the same source and path.`,
		Example: `  faehigkeiten bundle extend go-svc base
  faehigkeiten bundle extend go-svc my-org/bundles#go --ref v2`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleExtend(cmd, args, ref)
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the bundle repositories named")
	return cmd
}

// runBundleExtend makes the bundle named args[0] extend the parents args[1:].
func runBundleExtend(cmd *cobra.Command, args []string, ref string) error {
	parents, err := parseParents(args[1:], ref)
	if err != nil {
		return err
	}
	application, err := app.New()
	if err != nil {
		return err
	}
	extended, err := findBundle(application.Config, args[0])
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	var added []string
	for _, parent := range parents {
		if slices.ContainsFunc(extended.Extends, parent.Same) {
			fmt.Fprintf(out, "%s already extends %s\n", extended.Name, parent)
			continue
		}
		extended.Extends = append(extended.Extends, parent)
		added = append(added, parent.String())
	}
	if len(added) == 0 {
		return nil
	}
	if err := application.Config.SetBundleExtends(extended.Name, extended.Extends); err != nil {
		return err
	}
	if err := checkExpands(cmd, application, extended); err != nil {
		return err
	}
	if err := application.Config.Save(); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s now extends %s\n", extended.Name, refsColumn(extended.Extends))
	return nil
}

func newBundleUnextendCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "unextend <bundle> <parent>...",
		Short: "Stop a bundle inheriting the skills of other bundles",
		Long: `Remove parents of a bundle, named as they are listed by "faehigkeiten bundle
show" or as they were given to "faehigkeiten bundle extend".`,
		Args: cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var removed []string
			err := changeConfig(func(appConfig *config.Config) error {
				extended, err := findBundle(appConfig, args[0])
				if err != nil {
					return err
				}
				removal, err := bundleRemoveParents(extended.Name, extended.Extends, args[1:], matchesParent)
				removed = removal.removed
				if err != nil {
					return err
				}
				return appConfig.SetBundleExtends(extended.Name, removal.left)
			})
			if err != nil {
				return err
			}
			for _, removedParent := range removed {
				fmt.Fprintf(cmd.OutOrStdout(), "%s no longer extends %s\n", args[0], removedParent)
			}
			return nil
		},
	}
}

// parentRemoval is the outcome of removing parents of a bundle.
type parentRemoval struct {
	// left are the parents left.
	left []config.BundleRef
	// removed are the removed parents as they are written.
	removed []string
}

// bundleRemoveParents removes, for each of args, the first of parents that
// matches it, from the bundle named bundleName. It returns the parents left
// and the removed ones as they are written.
func bundleRemoveParents(bundleName string, parents []config.BundleRef, args []string, matches func(config.BundleRef, string) bool) (parentRemoval, error) {
	removal := parentRemoval{left: slices.Clone(parents)}
	for _, arg := range args {
		index := slices.IndexFunc(removal.left, func(parent config.BundleRef) bool { return matches(parent, arg) })
		if index < 0 {
			return parentRemoval{}, fmt.Errorf("%s does not extend %s (it extends %s)", bundleName, arg, refsColumn(parents))
		}
		removal.removed = append(removal.removed, removal.left[index].String())
		removal.left = slices.Delete(removal.left, index, index+1)
	}
	return removal, nil
}

// matchesParent reports whether arg names the parent: as parent is written,
// or as it was given on the command line.
func matchesParent(parent config.BundleRef, arg string) bool {
	if strings.EqualFold(parent.String(), arg) {
		return true
	}
	given, err := config.ParseBundleRef(arg)
	if err != nil {
		return false
	}
	if given.Local() {
		return parent.Same(given)
	}
	if given.Source, err = source.Normalize(given.Source); err != nil {
		return false
	}
	if parent.Ref != "" && given.Ref == "" {
		given.Ref = parent.Ref
	}
	return parent.Same(given)
}

// inherited returns the skills expanded inherits, with those it excludes.
func inherited(expanded *app.Expanded) []app.ExpandedSkill {
	var inheritedSkills []app.ExpandedSkill
	for i, bundleSkill := range expanded.Bundle.Skills {
		if expanded.From[i] != "" {
			inheritedSkills = append(inheritedSkills, app.ExpandedSkill{Skill: bundleSkill, From: expanded.From[i]})
		}
	}
	return append(inheritedSkills, expanded.Excluded...)
}

// bundleInheritance holds the skills an expanded bundle inherits, with those
// it excludes, to pick skills to exclude from them.
type bundleInheritance struct {
	inherited []app.ExpandedSkill
	skills    []config.BundleSkill
}

// newBundleInheritance returns the inherited skills of expanded.
func newBundleInheritance(expanded *app.Expanded) bundleInheritance {
	inheritedSkills := inherited(expanded)
	skills := make([]config.BundleSkill, len(inheritedSkills))
	for i, inheritedSkill := range inheritedSkills {
		skills[i] = inheritedSkill.Skill
	}
	return bundleInheritance{inherited: inheritedSkills, skills: skills}
}

// find returns the inherited skill named by selector, from the source from if
// it is set, of the bundle named bundleName.
func (bi bundleInheritance) find(bundleName, from, selector string) (config.BundleSkill, error) {
	return selectBundleSkill(config.Bundle{Name: bundleName, Skills: bi.skills}, from, selector)
}

// origin returns the bundle the inherited skill found comes from.
func (bi bundleInheritance) origin(found config.BundleSkill) string {
	return bi.inherited[slices.Index(bi.skills, found)].From
}

// exclusion returns the exclusion that leaves out the inherited skill found.
func (bi bundleInheritance) exclusion(found config.BundleSkill) config.BundleExclude {
	return config.ExcludeFor(found, bi.skills)
}

// bundleExcludesSkill reports whether one of excludes matches bundleSkill.
func bundleExcludesSkill(excludes []config.BundleExclude, bundleSkill config.BundleSkill) bool {
	return slices.ContainsFunc(excludes, func(exclude config.BundleExclude) bool { return exclude.Matches(bundleSkill) })
}

func newBundleExcludeCommand() *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:   "exclude <bundle> <skill>...",
		Short: "Leave out skills a bundle inherits",
		Long: `Leave out skills a bundle inherits from the bundles it extends, by name or
path (--from tells skills of several sources with the same name apart).
"faehigkeiten bundle include" takes them back.`,
		Example: `  faehigkeiten bundle exclude go-svc golang-testing`,
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runBundleExclude(cmd, args, bundleNormalizeSource(from))
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several inherited ones share a name")
	return cmd
}

// runBundleExclude excludes the inherited skills args[1:] from the bundle
// named args[0].
func runBundleExclude(cmd *cobra.Command, args []string, from string) error {
	application, err := app.New()
	if err != nil {
		return err
	}
	saved, err := findBundle(application.Config, args[0])
	if err != nil {
		return err
	}
	if saved.Linked() {
		return config.LinkedError(saved)
	}
	if !saved.Inherits() {
		return fmt.Errorf("bundle %s extends no other bundle: remove its own skills with `faehigkeiten bundle rm`", saved.Name)
	}
	expanded, err := application.ExpandBundle(cmd.Context(), saved, true)
	if err != nil {
		return err
	}
	inheritance := newBundleInheritance(expanded)
	out := cmd.OutOrStdout()
	for _, selector := range args[1:] {
		if err := bundleExcludeInherited(out, &saved, inheritance, from, selector); err != nil {
			return err
		}
	}
	if err := application.Config.SetBundleExclude(saved.Name, saved.Exclude); err != nil {
		return err
	}
	return application.Config.Save()
}

// bundleExcludeInherited adds the exclusion of the inherited skill named by
// selector to saved and reports it on out.
func bundleExcludeInherited(out io.Writer, saved *config.Bundle, inheritance bundleInheritance, from, selector string) error {
	found, err := inheritance.find(saved.Name, from, selector)
	if err != nil {
		if _, ownErr := selectBundleSkill(*saved, from, selector); ownErr == nil {
			return fmt.Errorf("%s is a skill of %s itself, not inherited: remove it with `faehigkeiten bundle rm`", selector, saved.Name)
		}
		return fmt.Errorf("%s does not inherit %s", saved.Name, selector)
	}
	if bundleExcludesSkill(saved.Exclude, found) {
		fmt.Fprintf(out, "%s is excluded from %s already\n", found.Name, saved.Name)
		return nil
	}
	saved.Exclude = append(saved.Exclude, inheritance.exclusion(found))
	fmt.Fprintf(out, "excluded %s (from %s)\n", found.Name, inheritance.origin(found))
	return nil
}

func newBundleIncludeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "include <bundle> <skill>...",
		Short: "Take back inherited skills a bundle excludes",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var included []string
			err := changeConfig(func(appConfig *config.Config) error {
				saved, err := findBundle(appConfig, args[0])
				if err != nil {
					return err
				}
				excludes, err := removeExcludes(saved.Name, saved.Exclude, args[1:])
				if err != nil {
					return err
				}
				included = args[1:]
				return appConfig.SetBundleExclude(saved.Name, excludes)
			})
			if err != nil {
				return err
			}
			for _, includedName := range included {
				fmt.Fprintf(cmd.OutOrStdout(), "included %s again\n", includedName)
			}
			return nil
		},
	}
}

// removeExcludes removes the exclusions of the bundle named name that name or
// path each of selectors.
func removeExcludes(name string, excludes []config.BundleExclude, selectors []string) ([]config.BundleExclude, error) {
	excludes = slices.Clone(excludes)
	for _, selector := range selectors {
		path := strings.Trim(selector, "/")
		countBefore := len(excludes)
		excludes = slices.DeleteFunc(excludes, func(exclude config.BundleExclude) bool {
			return strings.EqualFold(exclude.Name, selector) || (exclude.Path != "" && exclude.Path == path)
		})
		if len(excludes) == countBefore {
			return nil, fmt.Errorf("%s does not exclude %s", name, selector)
		}
	}
	return excludes, nil
}

// printExpanded lists the skills of the expanded bundle, and where they come
// from when it inherits, then the skills it excludes. Exclusions that match
// nothing are reported on errOut.
func printExpanded(out, errOut io.Writer, expanded *app.Expanded) error {
	shown := expanded.Bundle
	if shown.Inherits() {
		fmt.Fprintf(out, "bundle %s extends %s\n", shown.Name, refsColumn(shown.Extends))
	}
	for _, unmatched := range expanded.Unmatched {
		fmt.Fprintf(errOut, "warning: %s excludes %s, which it does not inherit\n", shown.Name, unmatched)
	}
	if err := bundlePrintExpandedSkills(out, expanded); err != nil {
		return err
	}
	if len(expanded.Excluded) > 0 {
		names := make([]string, len(expanded.Excluded))
		for i, excluded := range expanded.Excluded {
			names[i] = excluded.Skill.Name + " (from " + excluded.From + ")"
		}
		fmt.Fprintf(out, "excluded: %s\n", strings.Join(names, ", "))
	}
	return nil
}

// bundlePrintExpandedSkills lists the skills of the expanded bundle as a
// table, with the bundle each comes from when it inherits.
func bundlePrintExpandedSkills(out io.Writer, expanded *app.Expanded) error {
	shown := expanded.Bundle
	if len(shown.Skills) == 0 {
		fmt.Fprintf(out, "bundle %s has no skills\n", shown.Name)
		return nil
	}
	head := "NAME\tVERSION\tREPO\tREF\tPATH"
	if shown.Inherits() {
		head += "\tFROM"
	}
	table := newTable(out, head)
	for i, bundleSkill := range shown.Skills {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s", bundleSkill.Name, bundleVersion(bundleSkill), source.DisplayName(bundleSkill.URL), dash(bundleSkill.Ref), bundleSkill.Path)
		if shown.Inherits() {
			fmt.Fprintf(table, "\t%s", dash(expanded.From[i]))
		}
		fmt.Fprintln(table)
	}
	return table.Flush()
}
