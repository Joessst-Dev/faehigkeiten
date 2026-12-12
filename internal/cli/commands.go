package cli

import (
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

func newInstallCommand() *cobra.Command {
	var (
		scope    scopeFlags
		agents   []string
		track    string
		ref      string
		all      bool
		force    bool
		listOnly bool
		favsOnly bool
		versions bool
		frozen   bool
	)
	cmd := &cobra.Command{
		Use:   "install [<source> [skill[@version]...]]",
		Short: "Install skills from a repository, or restore missing ones",
		Long: `Install skills from a source: "owner/repo" (GitHub), a git URL or a local directory.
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
  none     never check for updates (default for unversioned skills)`,
		Example: `  faehigkeiten install anthropics/skills pdf docx
  faehigkeiten install anthropics/skills --list
  faehigkeiten install anthropics/skills --list --favourites
  faehigkeiten install anthropics/skills pdf --versions
  faehigkeiten install anthropics/skills pdf@1.2.0
  faehigkeiten install ./my-skills my-skill --global --agent claude-code,codex --track hash
  faehigkeiten install --frozen`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				if listOnly || versions || all || favsOnly || force || ref != "" || track != "" || len(agents) > 0 {
					return errors.New("without a source, install restores missing skills and only takes --frozen, --global and --project")
				}
				return restoreMissing(cmd, scope, frozen)
			}
			if frozen {
				return errors.New("--frozen is only used without a source, to restore missing skills")
			}
			if favsOnly && !listOnly {
				return errors.New("--favourites needs --list")
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			co, skills, err := a.Load(cmd.Context(), args[0], ref, true)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if listOnly {
				if favsOnly {
					skills = slices.DeleteFunc(skills, func(s skill.Skill) bool { return !a.Config.IsFavourite(co.URL, s.Path) })
				}
				printSkills(out, skills)
				return nil
			}
			names, pins, pinned := parseSelectors(args[1:])
			if versions {
				if len(names) != 1 || pins[0] != "" {
					return errors.New("--versions needs exactly one skill name")
				}
				selected, err := app.Select(skills, names)
				if err != nil {
					return err
				}
				// The resolved ref shares the history installs use.
				vs, err := a.Versions(cmd.Context(), co.URL, co.Ref, selected[0].Path, true)
				if err != nil {
					return err
				}
				printVersions(out, vs)
				return nil
			}
			selected := skills
			if !all {
				if len(args) == 1 {
					return fmt.Errorf("name the skills to install or pass --all (use --list to see %d available skills)", len(skills))
				}
				if selected, err = app.Select(skills, names); err != nil {
					return err
				}
			} else {
				if pinned {
					return errors.New("--all cannot be combined with @version")
				}
				if pins, err = allPins(skills, names, pins); err != nil {
					return err
				}
			}
			tracking, err := parseTrack(track)
			if err != nil {
				return err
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
			refreshed := false
			for i, s := range selected {
				v := pins[i]
				req, err := a.Prepare(cmd.Context(), in, co, s, app.Selector{Version: v}, !refreshed)
				if err != nil {
					return err
				}
				// The history only needs updating once per source, which
				// resolving a version does; keeping a pin does not.
				refreshed = refreshed || (v != "" && v != app.Latest)
				req.Agents, req.Tracking, req.Force = targets, tracking, force
				applyTracking(cmd.ErrOrStderr(), &req, s, v)
				e, err := in.Install(req)
				if err != nil {
					return err
				}
				fmt.Fprintf(out, "installed %s (%s) for %s\n", e.Name, install.Describe(e), strings.Join(e.Agents, ", "))
			}
			return in.Lock.Save()
		},
	}
	scope.register(cmd)
	cmd.Flags().StringSliceVarP(&agents, "agent", "a", nil, "target agents (comma separated, see `faehigkeiten agents`)")
	cmd.Flags().StringVarP(&track, "track", "t", "", "tracking mode: version, hash or none")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag to install from")
	cmd.Flags().BoolVar(&all, "all", false, "install every skill in the source")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "overwrite existing skill directories")
	cmd.Flags().BoolVarP(&listOnly, "list", "l", false, "list skills in the source without installing")
	cmd.Flags().BoolVar(&favsOnly, "favourites", false, "with --list, only show favourite skills")
	cmd.Flags().BoolVar(&versions, "versions", false, "list the versions of a skill without installing")
	cmd.Flags().BoolVar(&frozen, "frozen", false, "without a source, fail instead of restoring skills that differ from the lockfile")
	cmd.MarkFlagsMutuallyExclusive("all", "versions")
	cmd.MarkFlagsMutuallyExclusive("list", "versions")
	return cmd
}

// restoreMissing installs the skills of the target's lockfiles that have no
// copy on disk.
func restoreMissing(cmd *cobra.Command, scope scopeFlags, frozen bool) error {
	a, in, err := scope.open()
	if err != nil {
		return err
	}
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	printNotes(errOut, in)
	missing := app.Missing(in)
	if len(missing) == 0 {
		fmt.Fprintln(out, "every skill in the lockfile is installed")
		if len(in.Lock.Changed()) == 0 {
			return nil
		}
		// Share what an earlier run could not.
		return in.Lock.Save()
	}
	failed := 0
	for _, e := range missing {
		got, err := a.Restore(cmd.Context(), in, e, frozen)
		if err != nil {
			failed++
			fmt.Fprintf(errOut, "skipping %v\n", err)
			continue
		}
		fmt.Fprintf(out, "restored %s (%s) for %s\n", got.Name, install.Describe(got), strings.Join(got.Agents, ", "))
	}
	if err := in.Lock.Save(); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d skill(s) could not be restored", failed, len(missing))
	}
	return nil
}

// printNotes prints what syncing with the skills CLI's lockfile changed.
func printNotes(w io.Writer, in *install.Installer) {
	if in.Shared == nil {
		return
	}
	for _, n := range in.Shared.Notes {
		fmt.Fprintln(w, "note:", n)
	}
}

// missingHint tells the user how to restore skills that are not on disk and
// to record changes an earlier run could not write to the skills CLI's
// lockfile.
func missingHint(w io.Writer, in *install.Installer, scope scopeFlags) {
	if n := len(app.Missing(in)); n > 0 {
		fmt.Fprintf(w, "%d skill(s) not on disk; run \"faehigkeiten install%s\" to restore them\n", n, scope.args())
	}
	if n := len(in.Lock.Unshared); n > 0 && in.Shared != nil {
		fmt.Fprintf(w, "%d change(s) not yet in %s; run \"faehigkeiten install%s\" to record them\n", n, filepath.Base(in.Shared.Path), scope.args())
	}
}

// parseSelectors splits skill[@version] arguments into names and version
// selectors, and reports whether any selects a specific version.
func parseSelectors(args []string) (names, pins []string, pinned bool) {
	names = make([]string, len(args))
	pins = make([]string, len(args))
	for i, arg := range args {
		names[i], pins[i] = app.SplitVersion(arg)
		pinned = pinned || (pins[i] != "" && pins[i] != app.Latest)
	}
	return names, pins, pinned
}

// parseTrack parses an optional --track value; empty means not given.
func parseTrack(s string) (lock.Tracking, error) {
	if s == "" {
		return "", nil
	}
	return lock.ParseTracking(s)
}

// applyTracking falls back to hash tracking in req when s has no version and
// tells the user when a pin or that fallback overrides the requested
// tracking; v is the version selector of s.
func applyTracking(w io.Writer, req *install.Request, s skill.Skill, v string) {
	if req.Pinned {
		if v == "" {
			fmt.Fprintf(w, "%s is %s and stays there (install %s@latest to unpin it)\n", s.Name, install.PinLabel(req.Skill.Version), s.Name)
		}
		if req.Tracking != "" && req.Tracking != lock.TrackVersion {
			fmt.Fprintf(w, "%s is pinned, using version tracking\n", s.Name)
		}
		return
	}
	if req.Tracking == lock.TrackVersion && !s.HasVersion() {
		req.Tracking = lock.TrackHash
		fmt.Fprintf(w, "%s has no version, using hash tracking\n", s.Name)
	}
}

// newTable returns a tabwriter for a table on w with its header written.
func newTable(w io.Writer, header string) *tabwriter.Writer {
	tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
	fmt.Fprintln(tw, header)
	return tw
}

func printSkills(w io.Writer, skills []skill.Skill) {
	tw := newTable(w, "NAME\tVERSION\tLICENSE\tPATH\tDESCRIPTION")
	for _, s := range skills {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Name, dash(s.Version), licenseColumn(s.License.Label()), s.Path, truncate(s.Description, 70))
	}
	tw.Flush()
}

// allPins maps the version selectors given with --all (only @latest is
// allowed there) to every skill, so naming pdf@latest unpins pdf.
func allPins(skills []skill.Skill, names, versions []string) ([]string, error) {
	latest := map[string]bool{}
	for i, n := range names {
		if versions[i] != app.Latest {
			continue
		}
		named, err := app.Select(skills, []string{n})
		if err != nil {
			return nil, err
		}
		latest[named[0].Path] = true
	}
	out := make([]string, len(skills))
	for i, s := range skills {
		if latest[s.Path] {
			out[i] = app.Latest
		}
	}
	return out, nil
}

// printVersions lists versions and marks the one at the tip of the ref.
func printVersions(w io.Writer, vs []source.Version) {
	tw := newTable(w, "VERSION\tCOMMIT\tDATE")
	for _, v := range vs {
		latest := ""
		if v.Latest {
			latest = "\t(latest)"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s%s\n", v.Version, source.ShortCommit(v.Commit), v.Date.Format(time.DateOnly), latest)
	}
	tw.Flush()
}

func licenseColumn(label string) string { return dash(truncate(label, 20)) }

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func truncate(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func newListCommand() *cobra.Command {
	var (
		scope    scopeFlags
		favsOnly bool
		bundle   string
	)
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List installed skills",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, in, err := scope.open()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			entries, found := in.Lock.Skills, in.Unmanaged()
			if favsOnly {
				// Unmanaged skills have no source and cannot be favourites.
				entries = slices.DeleteFunc(slices.Clone(entries), func(e lock.Entry) bool { return !a.Config.IsFavourite(e.Source, e.Path) })
				found = nil
				if len(entries) == 0 {
					fmt.Fprintln(out, "no favourite skills installed")
					return nil
				}
			}
			if bundle != "" {
				// Unmanaged skills were not installed from a bundle.
				entries = slices.DeleteFunc(slices.Clone(entries), func(e lock.Entry) bool { return !inBundle(e.Bundles, bundle) })
				found = nil
				if len(entries) == 0 {
					fmt.Fprintf(out, "no skills of bundle %s installed\n", bundle)
					return nil
				}
			}
			foreign := in.Lock.Foreign
			if favsOnly || bundle != "" {
				foreign = nil
			}
			printNotes(cmd.ErrOrStderr(), in)
			if len(entries) == 0 && len(found) == 0 && len(foreign) == 0 {
				fmt.Fprintln(out, "no skills installed")
				missingHint(out, in, scope)
				return nil
			}
			tw := newTable(out, "NAME\tTRACKING\tLICENSE\tAGENTS\tBUNDLES\tSOURCE")
			for _, e := range entries {
				tracking := install.Describe(e)
				if in.Missing(e) {
					tracking = "missing"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", e.Name, tracking, licenseColumn(install.License(e).Label()), strings.Join(e.Agents, ","), bundlesColumn(e.Bundles), source.DisplayName(e.Source))
			}
			for _, x := range foreign {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", x.Name, "skills CLI only", "-", "-", "-", dash(x.Source))
			}
			for _, f := range found {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", f.Name, "not managed", licenseColumn(f.License().Label()), strings.Join(f.Agents, ","), "-", "-")
			}
			if err := tw.Flush(); err != nil {
				return err
			}
			missingHint(out, in, scope)
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&favsOnly, "favourites", false, "only show favourite skills")
	cmd.Flags().StringVar(&bundle, "bundle", "", "only show skills installed from this bundle")
	return cmd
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
			a, err := app.New()
			if err != nil {
				return err
			}
			var text string
			if len(args) == 2 {
				if scope.global || scope.project != "" {
					return errors.New("--global and --project select installed skills; they cannot be used with a source")
				}
				if text, err = a.SkillLicenseText(cmd.Context(), args[0], ref, args[1]); err != nil {
					return err
				}
			} else {
				if ref != "" {
					return errors.New("--ref needs a source")
				}
				in, err := scope.installer(a)
				if err != nil {
					return err
				}
				name := args[0]
				if e, ok := in.Lock.Get(name); ok {
					var note string
					if text, note, err = a.EntryLicenseText(cmd.Context(), in, e); note != "" {
						fmt.Fprintln(cmd.ErrOrStderr(), "note: "+note)
					}
				} else {
					found := in.Unmanaged()
					i := slices.IndexFunc(found, func(f install.Found) bool { return f.Name == name })
					if i < 0 {
						return errNotInstalled(name)
					}
					text, err = app.FoundLicenseText(found[i])
				}
				if err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
			_, err = fmt.Fprint(cmd.OutOrStdout(), text)
			return err
		},
	}
	scope.register(cmd)
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	return cmd
}

func newPreviewCommand() *cobra.Command {
	var (
		scope scopeFlags
		ref   string
		file  string
		all   bool
	)
	cmd := &cobra.Command{
		Use:   "preview [source] <skill[@version]>",
		Short: "Show a skill and its files before installing it",
		Long: `Print a skill's details, the files installing it copies and its SKILL.md.
With --all every file is printed, with --file only the one given. Control
characters and terminal escape sequences are replaced, file names with them
are shown quoted, and binary files are not printed.

With a source, the skill is shown as installing it into the target gives it:
when the target has it pinned, at the pinned version. Without a source the
installed copy of a skill is shown.`,
		Example: `  faehigkeiten preview anthropics/skills pdf
  faehigkeiten preview anthropics/skills pdf --all
  faehigkeiten preview anthropics/skills pdf --file scripts/fill_form.py
  faehigkeiten preview pdf`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.New()
			if err != nil {
				return err
			}
			var p app.Preview
			if len(args) == 2 {
				// The target decides whether a pin is kept, as when installing.
				in, err := scope.installer(a)
				if err != nil {
					if scope.global || scope.project != "" {
						return err
					}
					in = nil // outside of a project: nothing is pinned
				}
				name, version := app.SplitVersion(args[1])
				if p, err = a.PreviewSkill(cmd.Context(), in, args[0], ref, name, app.Selector{Version: version}); err != nil {
					return err
				}
			} else {
				if ref != "" {
					return errors.New("--ref needs a source")
				}
				in, err := scope.installer(a)
				if err != nil {
					return err
				}
				name := args[0]
				var v any
				if e, ok := in.Lock.Get(name); ok {
					v = e
				} else {
					found := in.Unmanaged()
					i := slices.IndexFunc(found, func(f install.Found) bool { return f.Name == name })
					if i < 0 {
						return errNotInstalled(name)
					}
					v = found[i]
				}
				if p, err = app.PreviewInstalled(in, v); err != nil {
					return fmt.Errorf("%s: %w", name, err)
				}
			}
			if note := p.Note(); note != "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "note: "+note)
			}
			if file != "" {
				return printPreviewFile(cmd, p, file)
			}
			return printPreview(cmd.OutOrStdout(), p, all)
		},
	}
	scope.register(cmd)
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	cmd.Flags().StringVar(&file, "file", "", "print only this file of the skill (a path from the file list)")
	cmd.Flags().BoolVar(&all, "all", false, "print every file of the skill")
	cmd.MarkFlagsMutuallyExclusive("file", "all")
	return cmd
}

// printPreview prints the details and files of p, then its SKILL.md, or with
// all every file.
func printPreview(w io.Writer, p app.Preview, all bool) error {
	s := p.Skill
	version, license := s.Version, s.License.Label()
	if version == "" {
		version = "-"
	}
	if license == "" {
		license = "-"
	}
	fmt.Fprintf(w, "name:        %s\n", s.Name)
	if s.Description != "" {
		fmt.Fprintf(w, "description: %s\n", s.Description)
	}
	fmt.Fprintf(w, "version:     %s\nlicense:     %s\nfrom:        %s\n\n", version, license, p.Origin)
	fmt.Fprintf(w, "%s:\n", p.Summary())
	width, unprintable := 0, 0
	for _, f := range p.Files {
		width = max(width, len(app.FormatSize(f.Size)))
	}
	for _, f := range p.Files {
		mark := ""
		if f.Unprintable() {
			mark, unprintable = "  (unprintable name)", unprintable+1
		}
		fmt.Fprintf(w, "  %*s  %s%s\n", width, app.FormatSize(f.Size), f.Display(), mark)
	}
	if unprintable > 0 {
		fmt.Fprintf(w, "warning: %d file(s) with control characters in the name, shown quoted; they are installed too\n", unprintable)
	}
	for _, f := range p.Files {
		if !all && f.Path != skill.FileName {
			continue
		}
		fmt.Fprintf(w, "\n==> %s <==\n", f.Display())
		t, err := p.Read(f.Path)
		switch {
		case err != nil:
			fmt.Fprintf(w, "(cannot be read: %v)\n", err)
		case t.Binary:
			fmt.Fprintf(w, "(binary, %s, not shown)\n", app.FormatSize(t.Size))
		default:
			fmt.Fprint(w, t.Text)
			if t.Truncated {
				fmt.Fprintf(w, "(truncated: only the first %s of %s are shown)\n", app.FormatSize(skill.MaxPreviewSize), app.FormatSize(t.Size))
			}
		}
	}
	return nil
}

// printPreviewFile prints the text of one file of p.
func printPreviewFile(cmd *cobra.Command, p app.Preview, file string) error {
	// Unprintable names can be given as the file list shows them, quoted.
	file = strings.TrimPrefix(filepath.ToSlash(file), "./")
	i := slices.IndexFunc(p.Files, func(f skill.File) bool { return f.Path == file || f.Display() == file })
	if i < 0 {
		return fmt.Errorf("%s has no file %s; it has: %s", p.Skill.Name, skill.File{Path: file}.Display(), strings.Join(previewPaths(p), ", "))
	}
	file = p.Files[i].Path
	t, err := p.Read(file)
	switch {
	case err != nil:
		return err
	case t.Binary:
		return fmt.Errorf("%s is a binary file (%s)", p.Files[i].Display(), app.FormatSize(t.Size))
	case t.Truncated:
		fmt.Fprintf(cmd.ErrOrStderr(), "note: only the first %s of %s are shown\n", app.FormatSize(skill.MaxPreviewSize), app.FormatSize(t.Size))
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), t.Text)
	return err
}

func previewPaths(p app.Preview) []string {
	out := make([]string, len(p.Files))
	for i, f := range p.Files {
		out[i] = f.Display()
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
			a, in, err := scope.open()
			if err != nil {
				return err
			}
			printNotes(cmd.ErrOrStderr(), in)
			missingHint(cmd.ErrOrStderr(), in, scope)
			sts := update.Check(cmd.Context(), a.Sources, in)
			available, failed := printStatuses(cmd.OutOrStdout(), sts)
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
func printStatuses(w io.Writer, sts []update.Status) (available, failed int) {
	if len(sts) == 0 {
		fmt.Fprintln(w, "no tracked skills")
		return 0, 0
	}
	tw := newTable(w, "NAME\tTRACKING\tINSTALLED\tLATEST\tSTATUS")
	for _, s := range sts {
		var status string
		if s.Err != nil {
			status = "error: " + s.Err.Error()
			failed++
		} else {
			status = describeStatus(s)
			// Pinned skills are not updated, so they don't count as available.
			if s.Updatable() {
				available++
			}
		}
		cur, latest := s.Current, s.Latest
		if s.Entry.Tracking == lock.TrackHash {
			cur, latest = skill.ShortHash(cur), skill.ShortHash(latest)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", s.Entry.Name, s.Entry.Tracking, dash(cur), dash(latest), status)
	}
	tw.Flush()
	return available, failed
}

// describeStatus renders the notes of a status as "first (rest, …)".
func describeStatus(s update.Status) string {
	notes := s.Notes()
	if s.Updatable() && s.Modified {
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
			a, in, err := scope.open()
			if err != nil {
				return err
			}
			printNotes(cmd.ErrOrStderr(), in)
			missingHint(cmd.ErrOrStderr(), in, scope)
			if unpin && len(args) == 0 {
				return errors.New("--unpin needs the names of the skills to unpin")
			}
			for _, name := range args {
				if _, ok := in.Lock.Get(name); !ok {
					return errNotInstalled(name)
				}
			}
			out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
			updated, failed, unpinned := 0, 0, 0
			for _, s := range update.Check(cmd.Context(), a.Sources, in) {
				if len(args) > 0 && !slices.Contains(args, s.Entry.Name) {
					continue
				}
				switch updateOne(out, errOut, in, s, unpin, force) {
				case resultUpdated:
					updated++
				case resultUnpinned:
					unpinned++
				case resultFailed:
					failed++
				}
			}
			if updated+unpinned > 0 {
				if err := in.Lock.Save(); err != nil {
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
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVarP(&force, "force", "f", false, "also update skills with local changes, overwriting them")
	cmd.Flags().BoolVar(&unpin, "unpin", false, "unpin the named skills and update them to the latest version")
	return cmd
}

// updateResult is what updateOne did with a skill.
type updateResult int

const (
	resultSkipped updateResult = iota
	resultUpdated
	resultUnpinned
	resultFailed
)

// updateOne updates or unpins the skill of s as the flags of the update
// command ask, reporting on out and errOut.
func updateOne(out, errOut io.Writer, in *install.Installer, s update.Status, unpin, force bool) updateResult {
	if s.Err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", s.Entry.Name, s.Err)
		return resultFailed
	}
	if s.Entry.Pinned && !unpin {
		if s.Available {
			fmt.Fprintf(errOut, "skipping %s: %s (use --unpin to update it)\n", s.Entry.Name, install.PinLabel(s.Entry.Version))
		}
		return resultSkipped
	}
	changes := s.Updatable() || (s.Entry.Pinned && s.UnpinChanges())
	if !changes && !s.Entry.Pinned {
		return resultSkipped
	}
	if changes && s.Modified && !force {
		fmt.Fprintf(errOut, "warning: skipping %s: it was modified locally and updating would overwrite your changes (use --force)\n", s.Entry.Name)
		return resultSkipped
	}
	var (
		e   lock.Entry
		err error
	)
	if s.Entry.Pinned {
		var reinstalled bool
		e, reinstalled, err = update.Unpin(in, s)
		if err == nil && !reinstalled {
			fmt.Fprintf(out, "unpinned %s (already at the latest version %s)\n", e.Name, e.Version)
			return resultUnpinned
		}
	} else {
		e, err = update.Apply(in, s)
	}
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", s.Entry.Name, err)
		return resultFailed
	}
	if s.Modified {
		fmt.Fprintf(errOut, "warning: overwrote local changes to %s\n", e.Name)
	}
	fmt.Fprintf(out, "updated %s (%s)\n", e.Name, install.Describe(e))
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
			_, in, err := scope.open()
			if err != nil {
				return err
			}
			for _, name := range args {
				if err := in.Uninstall(name); err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), "removed", name)
			}
			return in.Lock.Save()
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
			a, in, err := scope.open()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			if skillsLock {
				if err := initSkillsLock(out, a, in); err != nil {
					return err
				}
			}
			if err := in.Lock.Init(); errors.Is(err, fs.ErrExist) {
				if !skillsLock {
					fmt.Fprintf(out, "%s already exists\n", in.Lock.Path())
				}
				return nil
			} else if err != nil {
				return err
			}
			fmt.Fprintln(out, "created", in.Lock.Path())
			if n := len(in.Adoptable()); n > 0 {
				fmt.Fprintf(out, "%d unmanaged skill(s) found; run \"faehigkeiten adopt --all%s\" to manage them\n", n, scope.args())
			}
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&skillsLock, "skills-lock", false, "also create the lockfile of the skills CLI (npx skills) and keep it in step")
	return cmd
}

// initSkillsLock creates the skills CLI's lockfile of in's target, attaches
// it and writes the installed skills to it.
func initSkillsLock(out io.Writer, a *app.App, in *install.Installer) error {
	p := install.SharedPath(in.Target)
	kind := skillslock.Project
	if in.Target.Scope == agent.ScopeGlobal {
		kind = skillslock.Global
	}
	switch err := skillslock.Create(p, kind); {
	case errors.Is(err, fs.ErrExist):
		fmt.Fprintf(out, "%s already exists\n", p)
	case err != nil:
		return err
	default:
		fmt.Fprintln(out, "created", p)
	}
	if in.Shared == nil {
		sh, err := in.AttachShared(p, a.DefaultAgents(in.Target))
		if err != nil {
			return err
		}
		sh.TreeHash = a.Sources.TreeHash
	}
	// Attaching marked the skills it does not record yet for sharing.
	n := len(in.Lock.Changed())
	if n == 0 {
		return nil
	}
	if err := in.Lock.Save(); err != nil {
		return err
	}
	fmt.Fprintf(out, "recorded %d skill(s) in %s\n", n, filepath.Base(p))
	return nil
}

func newTrackCommand() *cobra.Command {
	var (
		scope scopeFlags
		all   bool
	)
	cmd := &cobra.Command{
		Use:   "track <version|hash|none> [skill...]",
		Short: "Change how installed skills are checked for updates",
		Long: `Change the tracking mode of installed skills. No files are reinstalled: the
recorded content hash is kept, so local edits are still detected, and the
version is the recorded one or else read from the installed copy. When the
installed copy has no version, the source is fetched: if upstream declares
one, the skill is tracked from 0.0.0, so any upstream version is offered as
an update. Skills that were untracked use their installed content as the
baseline. The next check compares against the new mode.

Pinned skills always use version tracking; unpin them first with
"faehigkeiten update <skill> --unpin". If a named skill cannot switch,
nothing is changed. With --all, skills that cannot switch are skipped and
reported, the others are saved, and the exit status is 1.`,
		Example: `  faehigkeiten track hash pdf
  faehigkeiten track version --all
  faehigkeiten track none my-notes`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) > 1) {
				return errors.New("name the skills to change or use --all")
			}
			mode, err := lock.ParseTracking(args[0])
			if err != nil {
				return err
			}
			a, in, err := scope.open()
			if err != nil {
				return err
			}
			var names []string
			for _, name := range args[1:] {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
			if all {
				if len(in.Lock.Skills) == 0 {
					return fmt.Errorf("no managed skills in this target (see \"faehigkeiten adopt\")")
				}
				for _, e := range in.Lock.Skills {
					names = append(names, e.Name)
				}
			}
			// Every skill is switched before anything is reported, so an
			// error for a named skill leaves the lockfile unsaved and nothing
			// claimed as done.
			r := a.NewRetracker(in)
			var lines []string
			changed, skipped := false, 0
			for _, name := range names {
				prev, ok := in.Lock.Get(name)
				if !ok {
					return errNotInstalled(name)
				}
				if prev.Tracking == mode {
					lines = append(lines, fmt.Sprintf("%s already uses %s tracking", name, mode))
					continue
				}
				e, err := r.Retracked(cmd.Context(), prev, mode)
				switch {
				case err != nil && !all:
					return err
				case err != nil:
					skipped++
					fmt.Fprintf(cmd.ErrOrStderr(), "skipping %s: %v\n", name, err)
				default:
					in.Lock.Upsert(e)
					changed = true
					lines = append(lines, fmt.Sprintf("%s: %s → %s", name, install.Describe(prev), install.Describe(e)))
				}
			}
			var saveErr error
			if changed {
				saveErr = in.Lock.Save()
			}
			if saveErr != nil && !errors.Is(saveErr, lock.ErrNotShared) {
				return saveErr
			}
			for _, l := range lines {
				fmt.Fprintln(cmd.OutOrStdout(), l)
			}
			if saveErr != nil {
				return saveErr // changed, but not yet in the skills CLI's lockfile
			}
			if skipped > 0 {
				return fmt.Errorf("%d of %d skill(s) could not switch to %s tracking", skipped, len(names), mode)
			}
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().BoolVar(&all, "all", false, "change every installed skill")
	return cmd
}

func newSearchCommand() *cobra.Command {
	var (
		refresh  bool
		remote   bool
		favsOnly bool
		limit    int
	)
	cmd := &cobra.Command{
		Use:   "search <query>",
		Short: "Search skills in known repositories (or on skills.sh with --remote)",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.New()
			if err != nil {
				return err
			}
			q := strings.Join(args, " ")
			out := cmd.OutOrStdout()
			if remote && favsOnly {
				return errors.New("--favourites cannot be combined with --remote")
			}
			if remote {
				hits, err := a.Remote.Search(cmd.Context(), q, limit)
				if err != nil {
					return err
				}
				tw := newTable(out, "NAME\tINSTALLS\tSOURCE")
				for _, h := range hits {
					fmt.Fprintf(tw, "%s\t%d\t%s\n", h.Name, h.Installs, h.Source)
				}
				return tw.Flush()
			}
			idx, err := a.Index(cmd.Context(), refresh, func(done, total int, r registry.Repo, _ []registry.Entry, err error) {
				if err != nil {
					fmt.Fprintf(cmd.ErrOrStderr(), "[%d/%d] %s: %v\n", done, total, r.Name, err)
				}
			})
			if err != nil {
				return err
			}
			hits := idx.Search(q)
			if favsOnly {
				hits = slices.DeleteFunc(hits, func(h registry.Entry) bool { return !a.Config.IsFavourite(h.Repo.URL, h.Path) })
			}
			if len(hits) > limit {
				hits = hits[:limit]
			}
			tw := newTable(out, "NAME\tREPO\tVERSION\tLICENSE\tDESCRIPTION")
			for _, h := range hits {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", h.Name, h.Repo.Name, dash(h.Version), licenseColumn(h.License), truncate(h.Description, 60))
			}
			return tw.Flush()
		},
	}
	cmd.Flags().BoolVar(&refresh, "refresh", false, "re-fetch all repositories before searching")
	cmd.Flags().BoolVar(&remote, "remote", false, "search the skills.sh directory instead of known repositories")
	cmd.Flags().BoolVar(&favsOnly, "favourites", false, "only show favourite skills")
	cmd.Flags().IntVarP(&limit, "limit", "n", 30, "maximum number of results")
	return cmd
}

func newRepoCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "repo", Short: "Manage skill repositories"}
	var name, ref string
	add := &cobra.Command{
		Use:   "add <source>",
		Short: "Add a skill repository (owner/repo, git URL or local directory)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, err := source.Normalize(args[0])
			if err != nil {
				return err
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if !cfg.AddRepo(config.Repo{Name: name, URL: src, Ref: ref}) {
				return fmt.Errorf("%s is already configured", src)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "added", src)
			return cfg.Save()
		},
	}
	add.Flags().StringVar(&name, "name", "", "display name")
	add.Flags().StringVar(&ref, "ref", "", "branch or tag")
	rm := &cobra.Command{
		Use:   "remove <source>",
		Short: "Remove a user-added repository",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, err := source.Normalize(args[0])
			if err != nil {
				src = args[0]
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if !cfg.RemoveRepo(src) {
				return fmt.Errorf("%s is not a user-added repository", src)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "removed", src)
			return cfg.Save()
		},
	}
	list := &cobra.Command{
		Use:   "list",
		Short: "List known and user-added repositories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			tw := newTable(cmd.OutOrStdout(), "NAME\tKIND\tURL\tDESCRIPTION")
			for _, r := range registry.Repos(cfg) {
				kind := "builtin"
				if r.Custom {
					kind = "custom"
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Name, kind, r.URL, truncate(r.Description, 50))
			}
			return tw.Flush()
		},
	}
	cmd.AddCommand(add, rm, list)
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
	var ref string
	add := &cobra.Command{
		Use:   "add <source> <skill>...",
		Short: "Mark skills of a source as favourites",
		Args:  cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.New()
			if err != nil {
				return err
			}
			co, skills, err := a.Load(cmd.Context(), args[0], ref, false)
			if err != nil {
				return err
			}
			selected, err := app.Select(skills, args[1:])
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			for _, s := range selected {
				if a.Config.AddFavourite(config.Favourite{Name: s.Name, URL: co.URL, Ref: ref, Path: s.Path}) {
					fmt.Fprintln(out, "added", s.Name)
				} else {
					fmt.Fprintf(out, "%s is already a favourite\n", s.Name)
				}
			}
			return a.Config.Save()
		},
	}
	add.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	rm := &cobra.Command{
		Use:     "remove <source> <skill>...",
		Aliases: []string{"rm"},
		Short:   "Unmark favourite skills by name or path",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, err := source.Normalize(args[0])
			if err != nil {
				src = args[0]
			}
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			for _, n := range args[1:] {
				f, err := findFavourite(cfg.FavouriteList(), src, n)
				if err != nil {
					return err
				}
				cfg.RemoveFavourite(f.URL, f.Path)
				fmt.Fprintln(cmd.OutOrStdout(), "removed", f.Name)
			}
			return cfg.Save()
		},
	}
	list := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List favourite skills",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			favs := cfg.FavouriteList()
			if len(favs) == 0 {
				fmt.Fprintln(out, "no favourites")
				return nil
			}
			config.SortFavourites(favs)
			tw := newTable(out, "NAME\tREPO\tPATH")
			for _, f := range favs {
				fmt.Fprintf(tw, "%s\t%s\t%s\n", f.Name, source.DisplayName(f.URL), f.Path)
			}
			return tw.Flush()
		},
	}
	cmd.AddCommand(add, rm, list)
	return cmd
}

// findFavourite returns the favourite in the source src named by sel, a
// skill path or a name. A name shared by several skills is an error.
func findFavourite(favs []config.Favourite, src, sel string) (config.Favourite, error) {
	p := strings.Trim(sel, "/")
	if i := slices.IndexFunc(favs, func(f config.Favourite) bool { return f.Is(src, p) }); i >= 0 {
		return favs[i], nil
	}
	var named []config.Favourite
	for _, f := range favs {
		if strings.EqualFold(f.Name, sel) && f.FromSource(src) {
			named = append(named, f)
		}
	}
	switch len(named) {
	case 0:
		return config.Favourite{}, fmt.Errorf("%s is not a favourite in %s", sel, src)
	case 1:
		return named[0], nil
	}
	paths := make([]string, len(named))
	for i, f := range named {
		paths[i] = f.Path
	}
	return config.Favourite{}, fmt.Errorf("several favourites in %s are named %s; name one by its path: %s", src, sel, strings.Join(paths, ", "))
}

func newAgentsCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "agents",
		Short: "List supported agents and their skill directories",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := app.New()
			if err != nil {
				return err
			}
			tw := newTable(cmd.OutOrStdout(), "ID\tNAME\tPROJECT DIR\tGLOBAL DIR")
			for _, ag := range a.Agents.All() {
				global := ag.GlobalDir
				if !filepath.IsAbs(global) {
					global = "~/" + global
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", ag.ID, ag.Name, ag.ProjectDir, global)
			}
			return tw.Flush()
		},
	}
}

func newAdoptCommand() *cobra.Command {
	var (
		scope     scopeFlags
		from, ref string
		skillPath string
		track     string
		local     bool
		all       bool
	)
	cmd := &cobra.Command{
		Use:   "adopt <skill...>",
		Short: "Manage skills that were not installed by faehigkeiten",
		Long: `Record skills found in agent directories (shown as "not managed" by
"faehigkeiten list") in the lockfile, so they can be tracked for updates.
The files are left untouched.

Without --from, the known repositories are searched for a skill with the same
name; a source with identical content is preferred. Use --local to manage a
skill without a source (no update tracking). Use --all to adopt every
unmanaged skill in the target; skills that cannot be adopted are skipped and
reported.`,
		Example: `  faehigkeiten adopt pdf
  faehigkeiten adopt golang-cli --from samber/cc-skills-golang --track version
  faehigkeiten adopt my-notes --local
  faehigkeiten adopt --all`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if all == (len(args) > 0) {
				return fmt.Errorf("name the skills to adopt or use --all")
			}
			if local && (from != "" || track != "") {
				return fmt.Errorf("--local cannot be combined with --from or --track")
			}
			if all && ref != "" && from == "" {
				// The skills come from different repositories with their own refs.
				return fmt.Errorf("--ref can only be used with --all together with --from")
			}
			if skillPath != "" && (all || len(args) > 1) {
				return fmt.Errorf("--path can only be used with a single skill")
			}
			a, err := app.New()
			if err != nil {
				return err
			}
			tracking, err := parseTrack(track)
			if err != nil {
				return err
			}
			in, err := scope.installer(a)
			if err != nil {
				return err
			}
			found, err := collectFound(in, args, all)
			if err != nil {
				return err
			}
			out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
			var res []app.Resolution
			if local {
				for _, f := range found {
					res = append(res, app.Resolution{Req: install.AdoptRequest{Found: f}})
				}
			} else {
				// A skill reached through --all was not named by the user, so
				// only an identical copy is accepted as its source.
				opts := app.AdoptOptions{From: from, Ref: ref, Path: skillPath, Tracking: tracking, IdenticalOnly: all}
				res = a.NewResolver().ResolveAll(cmd.Context(), found, opts)
			}
			var reqs []install.AdoptRequest
			var errs []error
			for i, r := range res {
				f := found[i]
				if r.Err != nil {
					errs = append(errs, fmt.Errorf("%s: %w", f.Name, adoptHint(r.Err, scope.args())))
					continue
				}
				if tracking == lock.TrackVersion && r.Req.Tracking == lock.TrackHash {
					fmt.Fprintf(errOut, "%s has no upstream version, using hash tracking\n", f.Name)
				}
				reqs = append(reqs, r.Req)
			}
			entries, adoptErrs, err := in.AdoptAll(reqs)
			errs = append(errs, adoptErrs...)
			if len(found) == 1 && len(errs) == 1 {
				// A single skill: its own error says it all.
				return errors.Unwrap(errs[0])
			}
			for _, err := range errs {
				fmt.Fprintf(errOut, "skipping %v\n", err)
			}
			if err != nil && !errors.Is(err, lock.ErrNotShared) {
				return err
			}
			printAdopted(out, entries)
			if err != nil {
				return err // adopted, but not yet in the skills CLI's lockfile
			}
			if len(errs) > 0 {
				return fmt.Errorf("%d of %d skill(s) could not be adopted", len(errs), len(found))
			}
			return nil
		},
	}
	scope.register(cmd)
	cmd.Flags().StringVar(&from, "from", "", "source repository (owner/repo, git URL or local directory)")
	cmd.Flags().StringVar(&ref, "ref", "", "branch or tag of the source")
	cmd.Flags().StringVar(&skillPath, "path", "", "path of the skill inside the source (default: found by name)")
	cmd.Flags().StringVarP(&track, "track", "t", "", "tracking mode: version, hash or none (default: version if upstream is versioned, hash otherwise)")
	cmd.Flags().BoolVar(&local, "local", false, "manage without a source; no update tracking")
	cmd.Flags().BoolVar(&all, "all", false, "adopt every unmanaged skill in the target")
	return cmd
}

// collectFound returns the unmanaged skills to adopt: every one with all,
// else the named ones without duplicates.
func collectFound(in *install.Installer, names []string, all bool) ([]install.Found, error) {
	if all {
		found := in.Adoptable()
		if len(found) == 0 {
			return nil, fmt.Errorf("no unmanaged skills in this target")
		}
		return found, nil
	}
	var found []install.Found
	for _, name := range names {
		if slices.ContainsFunc(found, func(f install.Found) bool { return f.Name == name }) {
			continue
		}
		f, err := app.FindUnmanaged(in, name)
		if err != nil {
			return nil, err
		}
		found = append(found, f)
	}
	return found, nil
}

func printAdopted(w io.Writer, entries []lock.Entry) {
	for _, e := range entries {
		if e.Source == "" {
			fmt.Fprintf(w, "adopted %s (local only, untracked)\n", e.Name)
		} else {
			fmt.Fprintf(w, "adopted %s from %s (%s)\n", e.Name, source.DisplayName(e.Source), install.Describe(e))
		}
	}
}

// adoptHint adds the commands that resolve a NoSourceError; scope holds the
// flags selecting the target the user ran with.
func adoptHint(err error, scope string) error {
	var ns *app.NoSourceError
	if !errors.As(err, &ns) {
		return err
	}
	if len(ns.Candidates) == 0 {
		return fmt.Errorf("%w; use --from <source> or --local", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%v\n  keep your copy without a source:\n    faehigkeiten adopt %s%s --local", err, ns.Name, scope)
	b.WriteString("\n  or track a source that differs (the next update replaces your copy):")
	for _, c := range ns.Candidates {
		fmt.Fprintf(&b, "\n    faehigkeiten adopt %s%s --from %s --path %s", ns.Name, scope, shellQuote(c.Entry.Repo.URL), shellQuote(c.Entry.Path))
		if c.Entry.Repo.Ref != "" {
			fmt.Fprintf(&b, " --ref %s", shellQuote(c.Entry.Repo.Ref))
		}
	}
	return errors.New(b.String())
}

var (
	shellSafe   = regexp.MustCompile(`^[A-Za-z0-9_./:@~+=,-]+$`)
	windowsSafe = regexp.MustCompile(`^[A-Za-z0-9_./\\:@~+=,-]+$`)
)

// shellQuote quotes s for the user's shell when it contains other characters:
// single quotes for POSIX shells, double quotes (understood by cmd.exe and
// PowerShell) on Windows, where backslashes are path separators.
func shellQuote(s string) string {
	if runtime.GOOS == "windows" {
		if windowsSafe.MatchString(s) {
			return s
		}
		return `"` + s + `"`
	}
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
