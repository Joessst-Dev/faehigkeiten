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

// LoadBundle fetches the sources of the skills of bundle, each source and ref
// only once, and finds every skill in its source: by path, or by name when the
// skill moved. The items are in the order of the bundle's skills; failures are
// reported per item.
//
// The bundle is expanded first (see ExpandBundle): it is returned resolved,
// with the skills it installs, and the items include its inherited skills and,
// after the others, those it excludes. The error reports a bundle repository,
// bundle file or parent that could not be read.
func (a *App) LoadBundle(ctx context.Context, bundle config.Bundle, refresh bool) (LoadedBundle, error) {
	return a.loadBundle(a.newExpander(ctx, refresh, false), bundle)
}

// LoadedBundle is a bundle, resolved and expanded, with its skills as found
// in their sources.
type LoadedBundle struct {
	// Bundle is the bundle with the skills it installs. When loading fails,
	// it is the bundle as far as it was resolved.
	Bundle config.Bundle
	// Items are its skills, inherited and own ones, then the excluded ones.
	Items []BundleItem
}

// loadBundle is LoadBundle with bundleExpander, whose sources it shares.
func (a *App) loadBundle(bundleExpander *expander, bundle config.Bundle) (LoadedBundle, error) {
	expanded, err := bundleExpander.root(bundle)
	if err != nil {
		if expanded != nil {
			bundle = expanded.Bundle
		}
		return LoadedBundle{Bundle: bundle}, err
	}
	entries := make([]ExpandedSkill, 0, len(expanded.Bundle.Skills)+len(expanded.Excluded))
	for i, bundleSkill := range expanded.Bundle.Skills {
		entries = append(entries, ExpandedSkill{Skill: bundleSkill, From: expanded.From[i]})
	}
	entries = append(entries, expanded.Excluded...)
	items := make([]BundleItem, len(entries))
	for i, entry := range entries {
		bundleSkill := entry.Skill
		items[i].Entry, items[i].From, items[i].Excluded = bundleSkill, entry.From, i >= len(expanded.Bundle.Skills)
		// The skills of a bundle repository itself come from its checkout,
		// which the expander loaded with the same source and ref.
		loaded, err := bundleExpander.sources.load(bundleExpander.ctx, bundleSkill.URL, bundleSkill.Ref)
		if err != nil {
			items[i].Err = err
			continue
		}
		items[i].Checkout = loaded.Checkout
		items[i].Skill, items[i].Err = findBundleSkill(loaded, bundleSkill)
	}
	return LoadedBundle{Bundle: expanded.Bundle, Items: items}, nil
}

// ResolveBundle returns bundle expanded (see ExpandBundle): a linked bundle with the
// skills of the bundle file of its source, fetched again when refresh is set,
// and a bundle that extends others with their skills. A local description of
// a linked bundle takes precedence over the one in the file, and a bundle
// without a name gets the file's.
func (a *App) ResolveBundle(ctx context.Context, bundle config.Bundle, refresh bool) (config.Bundle, error) {
	expanded, err := a.ExpandBundle(ctx, bundle, refresh)
	if err != nil {
		return bundle, err
	}
	return expanded.Bundle, nil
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

// ReadBundleRepo fetches the bundle repository sourceURL at the branch or tag
// ref ("" for the default branch), updating a cached clone when refresh is set,
// and reads its bundle file.
func (a *App) ReadBundleRepo(ctx context.Context, sourceURL, ref string, refresh bool) (*BundleRepo, error) {
	loaded, err := a.Load(ctx, sourceURL, ref, refresh)
	if err != nil {
		return nil, err
	}
	return newBundleRepo(sourceURL, ref, loaded.Checkout)
}

// newBundleRepo reads the bundle file of checkout, the checkout of sourceURL
// fetched with the branch or tag ref.
func newBundleRepo(sourceURL, ref string, checkout *source.Checkout) (*BundleRepo, error) {
	file, err := ReadBundleFile(checkout, ref)
	if err != nil {
		return nil, err
	}
	return &BundleRepo{Src: sourceURL, Checkout: checkout, Ref: ref, File: file}, nil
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
	if bundle, ok := r.File.Find(name); ok {
		return bundle, nil
	}
	return config.Bundle{}, fmt.Errorf("%s defines no bundle %s (it has %s)", r.Name(), name, strings.Join(r.File.Names(), ", "))
}

// Link returns the bundle linked to bundle of the repository, named name or
// else as bundle is.
func (r *BundleRepo) Link(bundle config.Bundle, name string) (config.Bundle, error) {
	name = cmp.Or(name, bundle.Name)
	if err := config.ValidateBundleName(name); err != nil {
		return config.Bundle{}, err
	}
	linked := config.Bundle{Name: name, Source: r.Checkout.URL, Ref: r.Ref}
	if r.File.Multi {
		linked.RepoBundle = bundle.Name
	}
	return linked, nil
}

// Resolve returns bundle, linked to the repository, with the skills, parents
// and exclusions of its bundle in the bundle file, not expanded. A local
// description of bundle takes precedence over the one in the file, and a
// bundle without a name gets the file's.
func (r *BundleRepo) Resolve(bundle config.Bundle) (config.Bundle, error) {
	fileBundle, err := r.Bundle(bundle.RepoBundle)
	if err != nil {
		return bundle, err
	}
	bundle.Skills, bundle.Extends, bundle.Exclude = fileBundle.Skills, fileBundle.Extends, fileBundle.Exclude
	bundle.Description = cmp.Or(bundle.Description, fileBundle.Description)
	bundle.Name = cmp.Or(bundle.Name, fileBundle.Name)
	return bundle, nil
}

// ReadBundleFile reads the bundle file of the bundle repository checkout,
// fetched with the branch or tag ref ("" for the default branch). Skills
// without a url become skills of the checkout at ref; other urls are
// normalized, and in a local bundle directory paths starting with ./ or ../
// are relative to it.
func ReadBundleFile(checkout *source.Checkout, ref string) (config.BundleFile, error) {
	return readBundleFile(checkout, ref, rulesOf(checkout.URL))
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

// rulesOf returns the rules for the bundle file of the bundle repository
// sourceURL.
func rulesOf(sourceURL string) sourceRules {
	switch {
	case source.IsLocal(sourceURL):
		return rulesDir
	case source.IsFileURL(sourceURL):
		return rulesFileURL
	}
	return rulesRemote
}

func readBundleFile(checkout *source.Checkout, ref string, rules sourceRules) (config.BundleFile, error) {
	repo := source.DisplayName(checkout.URL)
	found := config.BundleFilesIn(checkout.Dir)
	switch len(found) {
	case 0:
		return config.BundleFile{}, fmt.Errorf("%s is not a bundle repository: it has no %s", repo, strings.Join(config.BundleFileNames, ", "))
	case 1:
	default:
		return config.BundleFile{}, fmt.Errorf("%s has several bundle files (%s): keep one", repo, strings.Join(found, ", "))
	}
	data, err := os.ReadFile(filepath.Join(checkout.Dir, found[0]))
	if err != nil {
		return config.BundleFile{}, err
	}
	file, err := config.ParseBundleFile(data, filepath.Base(filepath.FromSlash(repo)))
	if err != nil {
		return config.BundleFile{}, fmt.Errorf("%s of %s: %w", found[0], repo, err)
	}
	for _, bundle := range file.Bundles {
		if err := normalizeBundleSources(checkout, ref, rules, bundle); err != nil {
			return config.BundleFile{}, fmt.Errorf("%s of %s: %w", found[0], repo, err)
		}
	}
	return file, nil
}

// normalizeBundleSources normalizes, in place, the sources of the parents,
// exclusions and skills of bundle, a bundle of the bundle file of checkout
// read with rules, as readBundleFile describes.
func normalizeBundleSources(checkout *source.Checkout, ref string, rules sourceRules, bundle config.Bundle) error {
	if err := normalizeBundleExtends(checkout, rules, bundle); err != nil {
		return err
	}
	if err := normalizeBundleExcludes(checkout, rules, bundle); err != nil {
		return err
	}
	return normalizeBundleSkills(checkout, ref, rules, bundle)
}

// normalizeBundleExtends normalizes the sources of the parents of bundle.
func normalizeBundleExtends(checkout *source.Checkout, rules sourceRules, bundle config.Bundle) error {
	for i := range bundle.Extends {
		parent := &bundle.Extends[i]
		if parent.Local() {
			continue
		}
		src, err := bundleSkillSource(checkout, parent.Source, rules)
		if err != nil {
			return fmt.Errorf("bundle %s extends %s: %w", bundle.Name, parent, err)
		}
		parent.Source = src
	}
	return nil
}

// normalizeBundleExcludes normalizes the sources of the exclusions of bundle.
func normalizeBundleExcludes(checkout *source.Checkout, rules sourceRules, bundle config.Bundle) error {
	for i := range bundle.Exclude {
		exclude := &bundle.Exclude[i]
		if exclude.URL == "" {
			// Like a skill without a url, an exclusion by path means this
			// repository; one by name alone matches the skill from any
			// source.
			if exclude.Path != "" {
				exclude.URL = checkout.URL
			}
			continue
		}
		src, err := bundleSkillSource(checkout, exclude.URL, rules)
		if err != nil {
			return fmt.Errorf("bundle %s excludes %s: %w", bundle.Name, exclude, err)
		}
		exclude.URL = src
	}
	return nil
}

// normalizeBundleSkills normalizes the sources of the skills of bundle; those
// without one become skills of checkout at ref.
func normalizeBundleSkills(checkout *source.Checkout, ref string, rules sourceRules, bundle config.Bundle) error {
	var err error
	for i := range bundle.Skills {
		bundleSkill := &bundle.Skills[i]
		if bundleSkill.URL == "" {
			bundleSkill.URL, bundleSkill.Ref = checkout.URL, ref
			continue
		}
		if bundleSkill.URL, err = bundleSkillSource(checkout, bundleSkill.URL, rules); err != nil {
			return fmt.Errorf("skill %s: %w", bundleSkill.Name, err)
		}
	}
	return nil
}

// bundleSkillSource normalizes the url of a skill in the bundle file of
// checkout, read with rules. The working directory never matters. A bundle fetched from
// elsewhere can only name git URLs and owner/repo: it must not point at
// directories of the machine it is installed on. Bundles on this machine (a
// directory, or a repository given as a file:// URL) can also name local
// sources; in a bundle directory, relative paths are relative to it.
func bundleSkillSource(checkout *source.Checkout, url string, rules sourceRules) (string, error) {
	relativePath := filepath.FromSlash(url)
	explicit := relativePath == "." || relativePath == ".." || strings.HasPrefix(relativePath, "."+string(filepath.Separator)) || strings.HasPrefix(relativePath, ".."+string(filepath.Separator))
	switch {
	case rules == rulesDir:
		if filepath.IsAbs(relativePath) || source.IsFileURL(url) {
			return source.Normalize(url)
		}
		dir := filepath.Join(checkout.Dir, relativePath)
		if fileInfo, err := os.Stat(dir); err == nil && fileInfo.IsDir() {
			return dir, nil
		}
		if explicit {
			return "", fmt.Errorf("%s is not a directory next to the bundle file", url)
		}
	case explicit:
		return "", fmt.Errorf("the relative source %s only works in a bundle directory, not in a git repository", url)
	case rules == rulesFileURL:
		if filepath.IsAbs(relativePath) || source.IsFileURL(url) {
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
		if fileInfo, err := os.Stat(dir); err == nil && fileInfo.IsDir() {
			file = true
		}
	}
	if file {
		return fmt.Errorf("%s does not exist", arg)
	}
	return nil
}

// LinkedFrom describes the bundle repository of the linked bundle, as
// owner/repo@ref#bundle.
func LinkedFrom(bundle config.Bundle) string {
	description := source.DisplayName(bundle.Source)
	if bundle.Ref != "" {
		description += "@" + bundle.Ref
	}
	if bundle.RepoBundle != "" {
		description += "#" + bundle.RepoBundle
	}
	return description
}

// SplitBundleSource splits a bundle repository given as repo#bundle into the
// repository and the name of one of its bundles. Without a valid bundle name
// after the last "#", or when arg is a file or directory, bundle is "".
func SplitBundleSource(arg string) (repo, bundle string) {
	if _, err := os.Stat(arg); err == nil {
		return arg, ""
	}
	hashIndex := strings.LastIndex(arg, "#")
	if hashIndex <= 0 || config.ValidateBundleName(arg[hashIndex+1:]) != nil {
		return arg, ""
	}
	return arg[:hashIndex], arg[hashIndex+1:]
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
	for _, fileName := range config.BundleFileNames {
		if fileInfo, err := os.Stat(filepath.Join(arg, fileName)); err == nil && fileInfo.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// findBundleSkill finds bundleSkill among skills by its path, or else by its
// name if exactly one skill has it. A skill at its path whose SKILL.md could
// not be parsed is reported, not replaced by another with its name.
func findBundleSkill(loaded LoadedSource, bundleSkill config.BundleSkill) (skill.Skill, error) {
	var named []skill.Skill
	for _, candidate := range loaded.Skills {
		if candidate.Path == bundleSkill.Path {
			return candidate, nil
		}
		if strings.EqualFold(candidate.Name, bundleSkill.Name) {
			named = append(named, candidate)
		}
	}
	if err := loaded.invalidAt(bundleSkill.Path); err != nil {
		return skill.Skill{}, err
	}
	if len(named) == 1 {
		return named[0], nil
	}
	if err := loaded.invalidError(bundleSkill.Path, bundleSkill.Name); err != nil {
		return skill.Skill{}, err
	}
	return skill.Skill{}, fmt.Errorf("skill %s not found in %s", bundleSkill.Name, source.DisplayName(bundleSkill.URL))
}

// NewBundleSkill describes candidate of checkout, fetched with the branch or
// tag ref ("" for the default branch), as a bundle skill. A version other
// than "" or Latest is installed pinned.
func NewBundleSkill(checkout *source.Checkout, ref string, candidate skill.Skill, version string) config.BundleSkill {
	if version == Latest {
		version = ""
	}
	return config.BundleSkill{Name: candidate.Name, URL: checkout.URL, Ref: ref, Path: candidate.Path, Version: version}
}

// BundleSkillFromEntry describes an installed skill as a bundle skill;
// pinned skills keep their version. Skills without a source (local only)
// cannot be part of a bundle.
func BundleSkillFromEntry(entry lock.Entry) (config.BundleSkill, bool) {
	if entry.Source == "" {
		return config.BundleSkill{}, false
	}
	bundleSkill := config.BundleSkill{Name: entry.Name, URL: entry.Source, Ref: entry.Ref, Path: entry.Path}
	if entry.Pinned {
		bundleSkill.Version = entry.Version
	}
	return bundleSkill, true
}

// BundleSkillsFromInstalled describes the installed skills of entries as
// bundle skills, and returns the names of the local-only ones it left out.
func BundleSkillsFromInstalled(entries []lock.Entry) (skills []config.BundleSkill, skipped []string) {
	for _, entry := range entries {
		bundleSkill, ok := BundleSkillFromEntry(entry)
		if !ok {
			skipped = append(skipped, entry.Name)
			continue
		}
		skills = append(skills, bundleSkill)
	}
	return skills, skipped
}

// HistoryRefresher decides when installing several pinned skills needs to
// update the cached history: once per source and ref.
type HistoryRefresher map[string]bool

// Refresh reports whether the history of checkout must be updated before
// looking up the version of a skill installed with selector, and records that
// it was.
func (r HistoryRefresher) Refresh(checkout *source.Checkout, selector Selector) bool {
	if selector.Version == "" || selector.Version == Latest || selector.Commit != "" {
		return false
	}
	key := strings.ToLower(checkout.URL) + "\x00" + checkout.Ref
	if r[key] {
		return false
	}
	r[key] = true
	return true
}
