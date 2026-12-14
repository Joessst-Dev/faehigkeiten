package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// BundleItem is a skill of a bundle as found in its source.
type BundleItem struct {
	Entry    config.BundleSkill
	Checkout *source.Checkout
	Skill    skill.Skill
	// Err reports that the source could not be fetched or no longer has the
	// skill.
	Err error
	// From names the bundle the skill is inherited from, "" for a skill of
	// the bundle itself.
	From string
	// Excluded marks an inherited skill that the bundle excludes: it is not
	// installed.
	Excluded bool
}

// Selector returns the version selector to install the item with: its
// pinned version, or "" to install the newest version and keep an existing
// pin, like installing a skill without a version does.
func (it BundleItem) Selector() Selector { return Selector{Version: it.Entry.Version} }

// LoadBundle fetches the sources of the skills of b, each source and ref only
// once, and finds every skill in its source: by path, or by name when the
// skill moved. The items are in the order of b's skills; failures are
// reported per item.
//
// The bundle is expanded first (see ExpandBundle): it is returned resolved,
// with the skills it installs, and the items include its inherited skills and,
// after the others, those it excludes. The error reports a bundle repository,
// bundle file or parent that could not be read.
func (a *App) LoadBundle(ctx context.Context, b config.Bundle, refresh bool) (config.Bundle, []BundleItem, error) {
	return a.loadBundle(a.newExpander(ctx, refresh, false), b)
}

// loadBundle is LoadBundle with the expander x, whose sources it shares.
func (a *App) loadBundle(x *expander, b config.Bundle) (config.Bundle, []BundleItem, error) {
	ex, err := x.root(b)
	if err != nil {
		if ex != nil {
			b = ex.Bundle
		}
		return b, nil, err
	}
	entries := make([]ExpandedSkill, 0, len(ex.Bundle.Skills)+len(ex.Excluded))
	for i, s := range ex.Bundle.Skills {
		entries = append(entries, ExpandedSkill{Skill: s, From: ex.From[i]})
	}
	entries = append(entries, ex.Excluded...)
	items := make([]BundleItem, len(entries))
	for i, e := range entries {
		bs := e.Skill
		items[i].Entry, items[i].From, items[i].Excluded = bs, e.From, i >= len(ex.Bundle.Skills)
		// The skills of a bundle repository itself come from its checkout,
		// which x loaded with the same source and ref.
		co, skills, err := x.src.load(x.ctx, bs.URL, bs.Ref)
		if err != nil {
			items[i].Err = err
			continue
		}
		items[i].Checkout = co
		items[i].Skill, items[i].Err = findBundleSkill(skills, bs)
	}
	return ex.Bundle, items, nil
}

// ResolveBundle returns b expanded (see ExpandBundle): a linked bundle with the
// skills of the bundle file of its source, fetched again when refresh is set,
// and a bundle that extends others with their skills. A local description of
// a linked bundle takes precedence over the one in the file, and a bundle
// without a name gets the file's.
func (a *App) ResolveBundle(ctx context.Context, b config.Bundle, refresh bool) (config.Bundle, error) {
	ex, err := a.ExpandBundle(ctx, b, refresh)
	if err != nil {
		return b, err
	}
	return ex.Bundle, nil
}

// BundleRepo is a bundle repository with the bundles of its bundle file.
type BundleRepo struct {
	// Src is the repository as it was given, for messages.
	Src      string
	Checkout *source.Checkout
	// Ref is the branch or tag it was fetched with ("" for the default
	// branch), which its own skills come from.
	Ref  string
	File config.BundleFile
}

// ReadBundleRepo fetches the bundle repository src at the branch or tag ref
// ("" for the default branch), updating a cached clone when refresh is set,
// and reads its bundle file.
func (a *App) ReadBundleRepo(ctx context.Context, src, ref string, refresh bool) (*BundleRepo, error) {
	co, _, err := a.Load(ctx, src, ref, refresh)
	if err != nil {
		return nil, err
	}
	return newBundleRepo(src, ref, co)
}

// newBundleRepo reads the bundle file of the checkout co of src, fetched with
// the branch or tag ref.
func newBundleRepo(src, ref string, co *source.Checkout) (*BundleRepo, error) {
	file, err := ReadBundleFile(co, ref)
	if err != nil {
		return nil, err
	}
	return &BundleRepo{Src: src, Checkout: co, Ref: ref, File: file}, nil
}

// Name describes the repository, as owner/repo.
func (r *BundleRepo) Name() string { return source.DisplayName(r.Checkout.URL) }

// Bundle returns the bundle of the bundle file named name, ignoring case, or
// with an empty name the only one.
func (r *BundleRepo) Bundle(name string) (config.Bundle, error) {
	if name == "" {
		if len(r.File.Bundles) == 1 {
			return r.File.Bundles[0], nil
		}
		return config.Bundle{}, fmt.Errorf("%s defines several bundles (%s): name one as %s#<bundle>", r.Name(), strings.Join(r.File.Names(), ", "), r.Src)
	}
	if b, ok := r.File.Find(name); ok {
		return b, nil
	}
	return config.Bundle{}, fmt.Errorf("%s defines no bundle %s (it has %s)", r.Name(), name, strings.Join(r.File.Names(), ", "))
}

// Link returns the bundle linked to b of the repository, named name or else
// as b is.
func (r *BundleRepo) Link(b config.Bundle, name string) (config.Bundle, error) {
	name = cmp.Or(name, b.Name)
	if err := config.ValidateBundleName(name); err != nil {
		return config.Bundle{}, err
	}
	l := config.Bundle{Name: name, Source: r.Checkout.URL, Ref: r.Ref}
	if r.File.Multi {
		l.RepoBundle = b.Name
	}
	return l, nil
}

// Resolve returns the bundle b linked to the repository with the skills,
// parents and exclusions of its bundle in the bundle file, not expanded. A local description of b takes precedence
// over the one in the file, and a bundle without a name gets the file's.
func (r *BundleRepo) Resolve(b config.Bundle) (config.Bundle, error) {
	fb, err := r.Bundle(b.RepoBundle)
	if err != nil {
		return b, err
	}
	b.Skills, b.Extends, b.Exclude = fb.Skills, fb.Extends, fb.Exclude
	b.Description = cmp.Or(b.Description, fb.Description)
	b.Name = cmp.Or(b.Name, fb.Name)
	return b, nil
}

// ReadBundleFile reads the bundle file of the bundle repository co, fetched
// with the branch or tag ref ("" for the default branch). Skills without a
// url become skills of co at ref; other urls are normalized, and in a local
// bundle directory paths starting with ./ or ../ are relative to it.
func ReadBundleFile(co *source.Checkout, ref string) (config.BundleFile, error) {
	return readBundleFile(co, ref, rulesOf(co.URL))
}

// sourceRules are the sources the bundle file of a bundle repository may
// name, which depend on where it is read from.
type sourceRules int

const (
	// rulesRemote applies to bundle repositories fetched from elsewhere: only
	// owner/repo and git URLs.
	rulesRemote sourceRules = iota
	// rulesFileURL applies to a repository given as a file:// URL: also
	// absolute paths and file:// URLs.
	rulesFileURL
	// rulesDir applies to a bundle directory: also paths relative to it.
	rulesDir
)

// rulesOf returns the rules for the bundle file of the bundle repository src.
func rulesOf(src string) sourceRules {
	switch {
	case source.IsLocal(src):
		return rulesDir
	case source.IsFileURL(src):
		return rulesFileURL
	}
	return rulesRemote
}

func readBundleFile(co *source.Checkout, ref string, rules sourceRules) (config.BundleFile, error) {
	repo := source.DisplayName(co.URL)
	found := config.BundleFilesIn(co.Dir)
	switch len(found) {
	case 0:
		return config.BundleFile{}, fmt.Errorf("%s is not a bundle repository: it has no %s", repo, strings.Join(config.BundleFileNames, ", "))
	case 1:
	default:
		return config.BundleFile{}, fmt.Errorf("%s has several bundle files (%s): keep one", repo, strings.Join(found, ", "))
	}
	data, err := os.ReadFile(filepath.Join(co.Dir, found[0]))
	if err != nil {
		return config.BundleFile{}, err
	}
	f, err := config.ParseBundleFile(data, filepath.Base(filepath.FromSlash(repo)))
	if err != nil {
		return config.BundleFile{}, fmt.Errorf("%s of %s: %w", found[0], repo, err)
	}
	for _, b := range f.Bundles {
		for i := range b.Extends {
			r := &b.Extends[i]
			if r.Local() {
				continue
			}
			src, err := bundleSkillSource(co, r.Source, rules)
			if err != nil {
				return config.BundleFile{}, fmt.Errorf("%s of %s: bundle %s extends %s: %w", found[0], repo, b.Name, r, err)
			}
			r.Source = src
		}
		for i := range b.Exclude {
			e := &b.Exclude[i]
			if e.URL == "" {
				// Like a skill without a url, an exclusion by path
				// means this repository; one by name alone matches
				// the skill from any source.
				if e.Path != "" {
					e.URL = co.URL
				}
				continue
			}
			src, err := bundleSkillSource(co, e.URL, rules)
			if err != nil {
				return config.BundleFile{}, fmt.Errorf("%s of %s: bundle %s excludes %s: %w", found[0], repo, b.Name, e, err)
			}
			e.URL = src
		}
		for i := range b.Skills {
			s := &b.Skills[i]
			if s.URL == "" {
				s.URL, s.Ref = co.URL, ref
				continue
			}
			if s.URL, err = bundleSkillSource(co, s.URL, rules); err != nil {
				return config.BundleFile{}, fmt.Errorf("%s of %s: skill %s: %w", found[0], repo, s.Name, err)
			}
		}
	}
	return f, nil
}

// bundleSkillSource normalizes the url of a skill in the bundle file of co,
// read with rules. The working directory never matters. A bundle fetched from
// elsewhere can only name git URLs and owner/repo: it must not point at
// directories of the machine it is installed on. Bundles on this machine (a
// directory, or a repository given as a file:// URL) can also name local
// sources; in a bundle directory, relative paths are relative to it.
func bundleSkillSource(co *source.Checkout, url string, rules sourceRules) (string, error) {
	rel := filepath.FromSlash(url)
	explicit := rel == "." || rel == ".." || strings.HasPrefix(rel, "."+string(filepath.Separator)) || strings.HasPrefix(rel, ".."+string(filepath.Separator))
	switch {
	case rules == rulesDir:
		if filepath.IsAbs(rel) || source.IsFileURL(url) {
			return source.Normalize(url)
		}
		dir := filepath.Join(co.Dir, rel)
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			return dir, nil
		}
		if explicit {
			return "", fmt.Errorf("%s is not a directory next to the bundle file", url)
		}
	case explicit:
		return "", fmt.Errorf("the relative source %s only works in a bundle directory, not in a git repository", url)
	case rules == rulesFileURL:
		if filepath.IsAbs(rel) || source.IsFileURL(url) {
			return source.Normalize(url)
		}
	}
	return source.NormalizeRemote(url)
}

// CheckImportPath reports when arg, given to import a bundle from a file or a
// bundle repository, is clearly a file path that does not exist (it ends in
// .yaml, .yml or .json, or its directory exists and it is not owner/repo) or
// may not be read, so that
// a mistyped path is not taken for owner/repo. It returns nil when arg exists
// or may be a source, also as repo#bundle.
func CheckImportPath(arg string) error {
	arg, _ = SplitBundleSource(arg)
	_, err := os.Stat(arg)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrPermission):
		return err
	}
	// Other errors mean there is no such file. A URL is not even a valid
	// file name on Windows, which is not reported as fs.ErrNotExist.
	file := false
	switch strings.ToLower(filepath.Ext(arg)) {
	case ".yaml", ".yml", ".json":
		file = true
	}
	// owner/repo looks like a path in a directory owner, which may exist.
	if dir := filepath.Dir(arg); dir != "." && !source.IsShorthand(arg) {
		if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
			file = true
		}
	}
	if file {
		return fmt.Errorf("%s does not exist", arg)
	}
	return nil
}

// LinkedFrom describes the bundle repository of the linked bundle b, as
// owner/repo@ref#bundle.
func LinkedFrom(b config.Bundle) string {
	s := source.DisplayName(b.Source)
	if b.Ref != "" {
		s += "@" + b.Ref
	}
	if b.RepoBundle != "" {
		s += "#" + b.RepoBundle
	}
	return s
}

// SplitBundleSource splits a bundle repository given as repo#bundle into the
// repository and the name of one of its bundles. Without a valid bundle name
// after the last "#", or when arg is a file or directory, bundle is "".
func SplitBundleSource(arg string) (repo, bundle string) {
	if _, err := os.Stat(arg); err == nil {
		return arg, ""
	}
	i := strings.LastIndex(arg, "#")
	if i <= 0 || config.ValidateBundleName(arg[i+1:]) != nil {
		return arg, ""
	}
	return arg[:i], arg[i+1:]
}

// IsBundleSource reports whether arg names a bundle repository (or one of its
// bundles, as repo#bundle) rather than a bundle: a bundle name cannot be a
// source, since names have no slashes, but a local directory in the working
// directory can look like one, so it needs a slash (./name) unless it has a
// bundle file.
func IsBundleSource(arg string) bool {
	arg, _ = SplitBundleSource(arg)
	if config.ValidateBundleName(arg) != nil {
		_, err := source.Normalize(arg)
		return err == nil
	}
	for _, n := range config.BundleFileNames {
		if fi, err := os.Stat(filepath.Join(arg, n)); err == nil && fi.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// findBundleSkill finds bs among skills by its path, or else by its name if
// exactly one skill has it.
func findBundleSkill(skills []skill.Skill, bs config.BundleSkill) (skill.Skill, error) {
	var named []skill.Skill
	for _, s := range skills {
		if s.Path == bs.Path {
			return s, nil
		}
		if strings.EqualFold(s.Name, bs.Name) {
			named = append(named, s)
		}
	}
	if len(named) == 1 {
		return named[0], nil
	}
	return skill.Skill{}, fmt.Errorf("skill %s not found in %s", bs.Name, source.DisplayName(bs.URL))
}

// NewBundleSkill describes s of the checkout co, fetched with the branch or
// tag ref ("" for the default branch), as a bundle skill. A version other
// than "" or Latest is installed pinned.
func NewBundleSkill(co *source.Checkout, ref string, s skill.Skill, version string) config.BundleSkill {
	if version == Latest {
		version = ""
	}
	return config.BundleSkill{Name: s.Name, URL: co.URL, Ref: ref, Path: s.Path, Version: version}
}

// BundleSkillFromEntry describes an installed skill as a bundle skill;
// pinned skills keep their version. Skills without a source (local only)
// cannot be part of a bundle.
func BundleSkillFromEntry(e lock.Entry) (config.BundleSkill, bool) {
	if e.Source == "" {
		return config.BundleSkill{}, false
	}
	bs := config.BundleSkill{Name: e.Name, URL: e.Source, Ref: e.Ref, Path: e.Path}
	if e.Pinned {
		bs.Version = e.Version
	}
	return bs, true
}

// BundleSkillsFromInstalled describes the installed skills of entries as
// bundle skills, and returns the names of the local-only ones it left out.
func BundleSkillsFromInstalled(entries []lock.Entry) (skills []config.BundleSkill, skipped []string) {
	for _, e := range entries {
		if bs, ok := BundleSkillFromEntry(e); ok {
			skills = append(skills, bs)
		} else {
			skipped = append(skipped, e.Name)
		}
	}
	return skills, skipped
}

// HistoryRefresher decides when installing several pinned skills needs to
// update the cached history: once per source and ref.
type HistoryRefresher map[string]bool

// Refresh reports whether the history of co must be updated before looking up
// the version of a skill installed with sel, and records that it was.
func (r HistoryRefresher) Refresh(co *source.Checkout, sel Selector) bool {
	if sel.Version == "" || sel.Version == Latest || sel.Commit != "" {
		return false
	}
	key := strings.ToLower(co.URL) + "\x00" + co.Ref
	if r[key] {
		return false
	}
	r[key] = true
	return true
}
