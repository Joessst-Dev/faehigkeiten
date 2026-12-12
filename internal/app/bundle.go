package app

import (
	"cmp"
	"context"
	"fmt"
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
// A linked bundle is resolved first (see ResolveBundle) and returned with the
// skills of its bundle file; the error reports a bundle repository or bundle
// file that could not be read. Other bundles are returned as they are.
func (a *App) LoadBundle(ctx context.Context, b config.Bundle, refresh bool) (config.Bundle, []BundleItem, error) {
	type loaded struct {
		co     *source.Checkout
		skills []skill.Skill
		err    error
	}
	key := func(url, ref string) string { return strings.ToLower(url) + "\x00" + ref }
	sources := map[string]loaded{}
	if b.Linked() {
		var co *source.Checkout
		var skills []skill.Skill
		var err error
		if b, co, skills, err = a.resolveBundle(ctx, b, refresh); err != nil {
			return b, nil, err
		}
		// The skills of the bundle repository itself come from this checkout.
		sources[key(co.URL, b.Ref)] = loaded{co: co, skills: skills}
	}
	items := make([]BundleItem, len(b.Skills))
	for i, bs := range b.Skills {
		items[i].Entry = bs
		k := key(bs.URL, bs.Ref)
		l, ok := sources[k]
		if !ok {
			l.co, l.skills, l.err = a.Load(ctx, bs.URL, bs.Ref, refresh)
			sources[k] = l
		}
		if l.err != nil {
			items[i].Err = l.err
			continue
		}
		items[i].Checkout = l.co
		items[i].Skill, items[i].Err = findBundleSkill(l.skills, bs)
	}
	return b, items, nil
}

// ResolveBundle returns the linked bundle b with the skills of the bundle file
// of its source, fetched again when refresh is set. A local description of b
// takes precedence over the one in the file, and a bundle without a name gets
// the file's. Other bundles are returned as they are.
func (a *App) ResolveBundle(ctx context.Context, b config.Bundle, refresh bool) (config.Bundle, error) {
	if !b.Linked() {
		return b, nil
	}
	b, _, _, err := a.resolveBundle(ctx, b, refresh)
	return b, err
}

func (a *App) resolveBundle(ctx context.Context, b config.Bundle, refresh bool) (config.Bundle, *source.Checkout, []skill.Skill, error) {
	co, skills, err := a.Load(ctx, b.Source, b.Ref, refresh)
	if err != nil {
		return b, nil, nil, err
	}
	file, err := ReadBundleFile(co, b.Ref)
	if err != nil {
		return b, nil, nil, err
	}
	b.Skills = file.Skills
	b.Description = cmp.Or(b.Description, file.Description)
	b.Name = cmp.Or(b.Name, file.Name)
	return b, co, skills, nil
}

// ReadBundleFile reads the bundle file of the bundle repository co, fetched
// with the branch or tag ref ("" for the default branch). Skills without a
// url become skills of co at ref; other urls are normalized, and in a local
// bundle directory paths starting with ./ or ../ are relative to it.
func ReadBundleFile(co *source.Checkout, ref string) (config.Bundle, error) {
	repo := source.DisplayName(co.URL)
	var found []string
	for _, n := range config.BundleFileNames {
		// Like SKILL.md files, a bundle file must not be a symlink, which
		// could point anywhere on disk.
		if fi, err := os.Lstat(filepath.Join(co.Dir, n)); err == nil && fi.Mode().IsRegular() {
			found = append(found, n)
		}
	}
	switch len(found) {
	case 0:
		return config.Bundle{}, fmt.Errorf("%s is not a bundle repository: it has no %s", repo, strings.Join(config.BundleFileNames, ", "))
	case 1:
	default:
		return config.Bundle{}, fmt.Errorf("%s has several bundle files (%s): keep one", repo, strings.Join(found, ", "))
	}
	data, err := os.ReadFile(filepath.Join(co.Dir, found[0]))
	if err != nil {
		return config.Bundle{}, err
	}
	b, err := config.ParseBundleFile(data, filepath.Base(filepath.FromSlash(repo)))
	if err != nil {
		return config.Bundle{}, fmt.Errorf("%s of %s: %w", found[0], repo, err)
	}
	for i := range b.Skills {
		s := &b.Skills[i]
		if s.URL == "" {
			s.URL, s.Ref = co.URL, ref
			continue
		}
		if s.URL, err = bundleSkillSource(co, s.URL); err != nil {
			return config.Bundle{}, fmt.Errorf("%s of %s: skill %s: %w", found[0], repo, s.Name, err)
		}
	}
	return b, nil
}

// bundleSkillSource normalizes the url of a skill in the bundle file of co.
func bundleSkillSource(co *source.Checkout, url string) (string, error) {
	rel := filepath.FromSlash(url)
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "."+string(filepath.Separator)) || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		if !source.IsLocal(co.URL) {
			return "", fmt.Errorf("the relative source %s only works in a bundle directory, not in a git repository", url)
		}
		url = filepath.Join(co.Dir, rel)
	}
	return source.Normalize(url)
}

// BundleFromSource reads the bundle file of the branch or tag ref ("" for the
// default branch) of the bundle repository src, and returns a bundle linked to
// it, named name or else as the file says, and the skills the file lists.
func (a *App) BundleFromSource(ctx context.Context, src, ref, name string) (config.Bundle, []config.BundleSkill, error) {
	co, err := a.Sources.Fetch(ctx, src, ref, true)
	if err != nil {
		return config.Bundle{}, nil, err
	}
	file, err := ReadBundleFile(co, ref)
	if err != nil {
		return config.Bundle{}, nil, err
	}
	if name == "" {
		name = file.Name
	}
	if err := config.ValidateBundleName(name); err != nil {
		return config.Bundle{}, nil, err
	}
	return config.Bundle{Name: name, Source: co.URL, Ref: ref}, file.Skills, nil
}

// IsBundleSource reports whether arg names a bundle repository rather than a
// bundle: a bundle name cannot be a source, since names have no slashes, but a
// local directory in the working directory can look like one, so it needs a
// slash (./name) unless it has a bundle file.
func IsBundleSource(arg string) bool {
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
