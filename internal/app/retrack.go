package app

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// Retracker switches installed skills to other tracking modes, checking
// upstream for the choices that need it (see install.Choice.NeedsUpstream).
// Each source is fetched at most once; it is safe for concurrent use.
type Retracker struct {
	app       *App
	installer *install.Installer
	checkouts memo[*source.Checkout]
}

// NewRetracker returns a retracker for the skills of installer.
func (a *App) NewRetracker(installer *install.Installer) *Retracker {
	return &Retracker{app: a, installer: installer}
}

// Retracked returns entry as it is recorded after switching it to tracking
// mode tracking, or why it cannot switch. The lockfile is not changed.
func (r *Retracker) Retracked(ctx context.Context, entry lock.Entry, tracking lock.Tracking) (lock.Entry, error) {
	return r.Confirm(ctx, r.installer.Retracked(entry, tracking))
}

// Confirm returns the entry of choice, or why it cannot switch. A choice that
// needs upstream is only valid when upstream declares a version: the skill
// then records install.UnknownVersion, like adopting such a copy, so any
// upstream version is offered as an update.
func (r *Retracker) Confirm(ctx context.Context, choice install.Choice) (lock.Entry, error) {
	if choice.Err != nil || !choice.NeedsUpstream {
		return choice.Entry, choice.Err
	}
	entry := choice.Entry
	upstream, err := r.upstream(ctx, entry)
	if err != nil {
		return lock.Entry{}, fmt.Errorf("skill %s has no version installed; checking upstream: %w", entry.Name, err)
	}
	if !upstream.HasVersion() {
		return lock.Entry{}, fmt.Errorf("skill %s has no version, installed or upstream; use hash tracking instead", entry.Name)
	}
	return entry, nil
}

// upstream reads the SKILL.md of entry at the tip of its source.
func (r *Retracker) upstream(ctx context.Context, entry lock.Entry) (skill.Skill, error) {
	// NUL cannot appear in a URL or ref, so keys cannot collide.
	checkout, err := r.checkouts.get(ctx, entry.Source+"\x00"+entry.Ref, func() (*source.Checkout, error) {
		return r.app.Sources.Fetch(ctx, entry.Source, entry.Ref, true)
	})
	if err != nil {
		return skill.Skill{}, err
	}
	dir, err := checkout.SkillDir(entry.Path)
	if err != nil {
		return skill.Skill{}, err
	}
	return skill.ParseFile(filepath.Join(dir, skill.FileName))
}
