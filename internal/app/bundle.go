package app

import (
	"context"
	"fmt"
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
func (a *App) LoadBundle(ctx context.Context, b config.Bundle, refresh bool) []BundleItem {
	type loaded struct {
		co     *source.Checkout
		skills []skill.Skill
		err    error
	}
	sources := map[string]loaded{}
	items := make([]BundleItem, len(b.Skills))
	for i, bs := range b.Skills {
		items[i].Entry = bs
		key := strings.ToLower(bs.URL) + "\x00" + bs.Ref
		l, ok := sources[key]
		if !ok {
			l.co, l.skills, l.err = a.Load(ctx, bs.URL, bs.Ref, refresh)
			sources[key] = l
		}
		if l.err != nil {
			items[i].Err = l.err
			continue
		}
		items[i].Checkout = l.co
		items[i].Skill, items[i].Err = findBundleSkill(l.skills, bs)
	}
	return items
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
