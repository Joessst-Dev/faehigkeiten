package app

import (
	"context"
	"fmt"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// Missing returns the managed skills of in that have no copy on disk, e.g.
// after cloning a project whose skill directories are not committed.
func Missing(in *install.Installer) []lock.Entry {
	var out []lock.Entry
	for _, e := range in.Lock.Skills {
		if in.Missing(e) {
			out = append(out, e)
		}
	}
	return out
}

// Restore installs the missing skill e again as its lockfile entry records
// it: from its source at its recorded commit (or the tip of its ref when it
// has none), for its agents, keeping its tracking mode and pin. With frozen,
// it fails instead when the fetched skill differs from the recorded content.
// The lockfile is not saved.
func (a *App) Restore(ctx context.Context, in *install.Installer, e lock.Entry, frozen bool) (lock.Entry, error) {
	if e.Source == "" {
		return lock.Entry{}, fmt.Errorf("%s is managed without a source and cannot be restored", e.Name)
	}
	co, s, err := a.restoreSource(ctx, e)
	if err != nil {
		return lock.Entry{}, fmt.Errorf("%s: %w", e.Name, err)
	}
	if frozen {
		if err := checkFrozen(in, e, s); err != nil {
			return lock.Entry{}, err
		}
	}
	var agents []agent.Agent
	for _, id := range e.Agents {
		if ag, ok := in.Registry.Get(id); ok {
			agents = append(agents, ag)
		}
	}
	if len(agents) == 0 {
		if agents, err = a.Agents.Lookup(a.DefaultAgents(in.Target)); err != nil {
			return lock.Entry{}, err
		}
	}
	got, err := in.Install(install.Request{
		Skill: s, Checkout: co, Agents: agents, Name: e.Name,
		Tracking: install.RestoreTracking(e, s), Pinned: e.Pinned,
	})
	if err != nil {
		return lock.Entry{}, err
	}
	if !e.InstalledAt.IsZero() {
		got.InstalledAt = e.InstalledAt
		in.Lock.Upsert(got)
	}
	return got, nil
}

func (a *App) restoreSource(ctx context.Context, e lock.Entry) (*source.Checkout, skill.Skill, error) {
	if e.Commit != "" {
		return a.LoadCommit(ctx, e.Source, e.Ref, e.Path, e.Commit)
	}
	co, skills, err := a.Load(ctx, e.Source, e.Ref, false)
	if err != nil {
		return nil, skill.Skill{}, err
	}
	for _, s := range skills {
		if e.Path != "" && s.Path == e.Path || e.Path == "" && install.DirName(s.Name) == e.Name {
			return co, s, nil
		}
	}
	return nil, skill.Skill{}, fmt.Errorf("skill %q not found in %s", e.Path, source.DisplayName(co.URL))
}

// checkFrozen fails when s differs from what the lockfiles record for e.
func checkFrozen(in *install.Installer, e lock.Entry, s skill.Skill) error {
	if want := in.Shared.ExpectedHash(e.Name); want != "" {
		if got, err := skillslock.Hash(s.Dir); err != nil || got != want {
			return fmt.Errorf("%s differs from the content recorded in %s", e.Name, skillslock.ProjectFileName)
		}
		return nil
	}
	if e.Hash == "" {
		return fmt.Errorf("%s has no recorded content hash to verify", e.Name)
	}
	if got, err := skill.Hash(s.Dir); err != nil || got != e.Hash {
		return fmt.Errorf("%s differs from the content recorded in %s", e.Name, lock.FileName)
	}
	return nil
}
