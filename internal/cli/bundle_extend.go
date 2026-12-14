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
	out := make([]config.BundleRef, 0, len(args))
	repos := 0
	for _, arg := range args {
		r, err := config.ParseBundleRef(arg)
		if err != nil {
			return nil, err
		}
		if !r.Local() {
			if r.Source, err = source.Normalize(r.Source); err != nil {
				return nil, err
			}
			r.Ref = ref
			repos++
		}
		out = append(out, r)
	}
	if ref != "" && repos == 0 {
		return nil, errors.New("--ref only applies to parents that are bundle repositories")
	}
	return out, nil
}

// refsColumn lists the parents of a bundle for a table.
func refsColumn(refs []config.BundleRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.String()
	}
	return dash(strings.Join(names, ","))
}

// checkExpands expands b, the saved bundle as it is about to be saved, so that
// parents that cannot be read are reported before it is.
func checkExpands(cmd *cobra.Command, a *app.App, b config.Bundle) error {
	if _, err := a.ExpandBundle(cmd.Context(), b, true); err != nil {
		return fmt.Errorf("bundle %s: %w", b.Name, err)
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
			refs, err := parseParents(args[1:], ref)
			if err != nil {
				return err
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			b, err := findBundle(a.Config, args[0])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			var added []string
			for _, r := range refs {
				if slices.ContainsFunc(b.Extends, r.Same) {
					fmt.Fprintf(out, "%s already extends %s\n", b.Name, r)
					continue
				}
				b.Extends = append(b.Extends, r)
				added = append(added, r.String())
			}
			if len(added) == 0 {
				return nil
			}
			if err := a.Config.SetBundleExtends(b.Name, b.Extends); err != nil {
				return err
			}
			if err := checkExpands(cmd, a, b); err != nil {
				return err
			}
			if err := a.Config.Save(); err != nil {
				return err
			}
			fmt.Fprintf(out, "%s now extends %s\n", b.Name, refsColumn(b.Extends))
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the bundle repositories named")
	return cmd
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
			err := changeConfig(func(cfg *config.Config) error {
				b, err := findBundle(cfg, args[0])
				if err != nil {
					return err
				}
				refs := slices.Clone(b.Extends)
				for _, arg := range args[1:] {
					i := slices.IndexFunc(refs, func(r config.BundleRef) bool { return matchesParent(r, arg) })
					if i < 0 {
						return fmt.Errorf("%s does not extend %s (it extends %s)", b.Name, arg, refsColumn(b.Extends))
					}
					removed = append(removed, refs[i].String())
					refs = slices.Delete(refs, i, i+1)
				}
				return cfg.SetBundleExtends(b.Name, refs)
			})
			if err != nil {
				return err
			}
			for _, r := range removed {
				fmt.Fprintf(cmd.OutOrStdout(), "%s no longer extends %s\n", args[0], r)
			}
			return nil
		},
	}
}

// matchesParent reports whether arg names the parent r: as r is written, or
// as it was given on the command line.
func matchesParent(r config.BundleRef, arg string) bool {
	if strings.EqualFold(r.String(), arg) {
		return true
	}
	p, err := config.ParseBundleRef(arg)
	if err != nil {
		return false
	}
	if !p.Local() {
		if p.Source, err = source.Normalize(p.Source); err != nil {
			return false
		}
		if r.Ref != "" && p.Ref == "" {
			p.Ref = r.Ref
		}
	}
	return r.Same(p)
}

// inherited returns the skills ex inherits, with those it excludes.
func inherited(ex *app.Expanded) []app.ExpandedSkill {
	var out []app.ExpandedSkill
	for i, s := range ex.Bundle.Skills {
		if ex.From[i] != "" {
			out = append(out, app.ExpandedSkill{Skill: s, From: ex.From[i]})
		}
	}
	return append(out, ex.Excluded...)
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
			if from != "" {
				if src, err := source.Normalize(from); err == nil {
					from = src
				}
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			b, err := findBundle(a.Config, args[0])
			if err != nil {
				return err
			}
			if b.Linked() {
				return config.LinkedError(b)
			}
			if !b.Inherits() {
				return fmt.Errorf("bundle %s extends no other bundle: remove its own skills with `faehigkeiten bundle rm`", b.Name)
			}
			ex, err := a.ExpandBundle(cmd.Context(), b, true)
			if err != nil {
				return err
			}
			inh := inherited(ex)
			all := make([]config.BundleSkill, len(inh))
			for i, s := range inh {
				all[i] = s.Skill
			}
			out := cmd.OutOrStdout()
			for _, sel := range args[1:] {
				s, err := selectBundleSkill(config.Bundle{Name: b.Name, Skills: all}, from, sel)
				if err != nil {
					if _, own := selectBundleSkill(b, from, sel); own == nil {
						return fmt.Errorf("%s is a skill of %s itself, not inherited: remove it with `faehigkeiten bundle rm`", sel, b.Name)
					}
					return fmt.Errorf("%s does not inherit %s", b.Name, sel)
				}
				if slices.ContainsFunc(b.Exclude, func(e config.BundleExclude) bool { return e.Matches(s) }) {
					fmt.Fprintf(out, "%s is excluded from %s already\n", s.Name, b.Name)
					continue
				}
				b.Exclude = append(b.Exclude, config.ExcludeFor(s, all))
				fmt.Fprintf(out, "excluded %s (from %s)\n", s.Name, inh[slices.Index(all, s)].From)
			}
			if err := a.Config.SetBundleExclude(b.Name, b.Exclude); err != nil {
				return err
			}
			return a.Config.Save()
		},
	}
	cmd.Flags().StringVar(&from, "from", "", "source of the skill, when several inherited ones share a name")
	return cmd
}

func newBundleIncludeCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "include <bundle> <skill>...",
		Short: "Take back inherited skills a bundle excludes",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			var included []string
			err := changeConfig(func(cfg *config.Config) error {
				b, err := findBundle(cfg, args[0])
				if err != nil {
					return err
				}
				ex, err := removeExcludes(b.Name, b.Exclude, args[1:])
				if err != nil {
					return err
				}
				included = args[1:]
				return cfg.SetBundleExclude(b.Name, ex)
			})
			if err != nil {
				return err
			}
			for _, n := range included {
				fmt.Fprintf(cmd.OutOrStdout(), "included %s again\n", n)
			}
			return nil
		},
	}
}

// removeExcludes removes the exclusions of the bundle named name that name or
// path each of sels.
func removeExcludes(name string, ex []config.BundleExclude, sels []string) ([]config.BundleExclude, error) {
	ex = slices.Clone(ex)
	for _, sel := range sels {
		p := strings.Trim(sel, "/")
		n := len(ex)
		ex = slices.DeleteFunc(ex, func(e config.BundleExclude) bool {
			return strings.EqualFold(e.Name, sel) || (e.Path != "" && e.Path == p)
		})
		if len(ex) == n {
			return nil, fmt.Errorf("%s does not exclude %s", name, sel)
		}
	}
	return ex, nil
}

// printExpanded lists the skills of the expanded bundle ex, and where they come
// from when it inherits, then the skills it excludes. Exclusions that match
// nothing are reported on errOut.
func printExpanded(out, errOut io.Writer, ex *app.Expanded) error {
	b := ex.Bundle
	if b.Inherits() {
		fmt.Fprintf(out, "bundle %s extends %s\n", b.Name, refsColumn(b.Extends))
	}
	for _, e := range ex.Unmatched {
		fmt.Fprintf(errOut, "warning: %s excludes %s, which it does not inherit\n", b.Name, e)
	}
	if len(b.Skills) == 0 {
		fmt.Fprintf(out, "bundle %s has no skills\n", b.Name)
	} else {
		head := "NAME\tVERSION\tREPO\tREF\tPATH"
		if b.Inherits() {
			head += "\tFROM"
		}
		tw := newTable(out, head)
		for i, s := range b.Skills {
			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s", s.Name, bundleVersion(s), source.DisplayName(s.URL), dash(s.Ref), s.Path)
			if b.Inherits() {
				fmt.Fprintf(tw, "\t%s", dash(ex.From[i]))
			}
			fmt.Fprintln(tw)
		}
		if err := tw.Flush(); err != nil {
			return err
		}
	}
	if len(ex.Excluded) > 0 {
		names := make([]string, len(ex.Excluded))
		for i, s := range ex.Excluded {
			names[i] = s.Skill.Name + " (from " + s.From + ")"
		}
		fmt.Fprintf(out, "excluded: %s\n", strings.Join(names, ", "))
	}
	return nil
}
