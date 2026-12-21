package app

import (
	"cmp"
	"context"
	"fmt"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// Missing returns the managed skills of installer that have no copy on disk,
// e.g. after cloning a project whose skill directories are not committed.
func Missing(installer *install.Installer) []lock.Entry {
	var missing []lock.Entry
	for _, entry := range installer.Lock.Skills {
		if installer.Missing(entry) {
			missing = append(missing, entry)
		}
	}
	return missing
}

// Restore installs the missing skill entry again as its lockfile entry
// records it: from its source at its recorded commit (or the tip of its ref when it
// has none), for its agents, keeping its tracking mode and pin. With frozen,
// it fails instead when the fetched skill differs from the recorded content.
// The lockfile is not saved.
func (a *App) Restore(ctx context.Context, installer *install.Installer, entry lock.Entry, frozen bool) (lock.Entry, error) {
	if entry.Source == "" {
		return lock.Entry{}, fmt.Errorf("%s is managed without a source and cannot be restored", entry.Name)
	}
	restoredSource, err := a.restoreSource(ctx, entry)
	if err != nil {
		return lock.Entry{}, fmt.Errorf("%s: %w", entry.Name, err)
	}
	checkout, restored := restoredSource.Checkout, restoredSource.Skill
	if frozen {
		if err := checkFrozen(installer, entry, restored); err != nil {
			return lock.Entry{}, err
		}
	}
	agents, err := a.restoreAgents(installer, entry)
	if err != nil {
		return lock.Entry{}, err
	}
	got, err := installer.Install(install.Request{
		Skill: restored, Checkout: checkout, Agents: agents, Name: entry.Name,
		Tracking: install.RestoreTracking(entry, restored), Pinned: entry.Pinned,
	})
	if err != nil {
		return lock.Entry{}, err
	}
	if !entry.InstalledAt.IsZero() {
		got.InstalledAt = entry.InstalledAt
		installer.Lock.Upsert(got)
	}
	return got, nil
}

// restoreAgents returns the agents entry is recorded for that installer
// knows, or else the default agents of its target.
func (a *App) restoreAgents(installer *install.Installer, entry lock.Entry) ([]agent.Agent, error) {
	var agents []agent.Agent
	for _, agentID := range entry.Agents {
		if known, ok := installer.Registry.Get(agentID); ok {
			agents = append(agents, known)
		}
	}
	if len(agents) > 0 {
		return agents, nil
	}
	return a.Agents.Lookup(a.DefaultAgents(installer.Target))
}

func (a *App) restoreSource(ctx context.Context, entry lock.Entry) (FoundSkill, error) {
	if entry.Commit != "" {
		return a.LoadCommit(ctx, entry.Source, entry.Ref, entry.Path, entry.Commit)
	}
	loaded, err := a.Load(ctx, entry.Source, entry.Ref, false)
	if err != nil {
		return FoundSkill{}, err
	}
	for _, candidate := range loaded.Skills {
		if entry.Path != "" && candidate.Path == entry.Path || entry.Path == "" && install.DirName(candidate.Name) == entry.Name {
			return FoundSkill{Checkout: loaded.Checkout, Skill: candidate}, nil
		}
	}
	if err := loaded.invalidError(cmp.Or(entry.Path, entry.Name)); err != nil {
		return FoundSkill{}, err
	}
	return FoundSkill{}, fmt.Errorf("skill %q not found in %s", entry.Path, source.DisplayName(loaded.Checkout.URL))
}

// checkFrozen fails when restored differs from what the lockfiles record for
// entry.
func checkFrozen(installer *install.Installer, entry lock.Entry, restored skill.Skill) error {
	if matches, recorded := installer.Shared.MatchesRecorded(entry.Name, restored.Dir); recorded {
		if !matches {
			return fmt.Errorf("%s differs from the content recorded in %s", entry.Name, skillslock.ProjectFileName)
		}
		return nil
	}
	if entry.Hash == "" {
		return fmt.Errorf("%s has no recorded content hash to verify", entry.Name)
	}
	if got, err := skill.Hash(restored.Dir); err != nil || got != entry.Hash {
		return fmt.Errorf("%s differs from the content recorded in %s", entry.Name, lock.FileName)
	}
	return nil
}
