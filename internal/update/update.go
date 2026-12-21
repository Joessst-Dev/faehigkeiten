// Package update checks tracked skills against their sources and applies updates.
package update

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Masterminds/semver/v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// Fetcher makes a source available on disk.
type Fetcher interface {
	Fetch(ctx context.Context, sourceURL, ref string, refresh bool) (*source.Checkout, error)
}

// Status is the update state of one installed skill.
type Status struct {
	Entry lock.Entry
	// Current is the installed version or hash.
	Current string
	// Latest is the upstream version or hash.
	Latest    string
	Available bool
	// Modified reports local edits to the installed copy; applying an update
	// overwrites them.
	Modified bool
	Err      error

	skill    skill.Skill
	checkout *source.Checkout
}

// Check fetches the sources of all tracked entries of the installer's
// lockfile and compares them with the installed state. Untracked entries are
// skipped.
func Check(ctx context.Context, fetcher Fetcher, installer *install.Installer) []Status {
	lockfile := installer.Lock
	type key struct{ sourceURL, ref string }
	checkouts := map[key]*source.Checkout{}
	fetchErrs := map[key]error{}

	var statuses []Status
	for _, entry := range lockfile.Skills {
		if entry.Tracking == lock.TrackNone || entry.Tracking == "" || entry.Source == "" {
			continue
		}
		status := Status{Entry: entry}
		if modified, err := installer.Modified(entry); err == nil {
			status.Modified = modified
		}
		sourceKey := key{entry.Source, entry.Ref}
		checkout, seen := checkouts[sourceKey]
		err := fetchErrs[sourceKey]
		if !seen && err == nil {
			checkout, err = fetcher.Fetch(ctx, entry.Source, entry.Ref, true)
			checkouts[sourceKey], fetchErrs[sourceKey] = checkout, err
		}
		if err != nil {
			status.Err = err
			statuses = append(statuses, status)
			continue
		}
		status.checkout = checkout
		compare(&status, checkout)
		statuses = append(statuses, status)
	}
	return statuses
}

// Updatable reports whether Apply can update the skill: an update is
// available and the skill is not pinned. Local modifications are not
// considered; callers decide whether to overwrite them.
func (st Status) Updatable() bool {
	return st.Err == nil && st.Available && !st.Entry.Pinned
}

// Notes describes the state of a successfully checked skill, most important
// first, e.g. ["pinned", "newer version available", "locally modified"].
func (st Status) Notes() []string {
	var notes []string
	switch {
	case st.Entry.Pinned:
		notes = append(notes, "pinned")
		if st.Available {
			notes = append(notes, "newer version available")
		}
	case st.Available:
		notes = append(notes, "update available")
	default:
		notes = append(notes, "up to date")
	}
	if st.Modified {
		notes = append(notes, "locally modified")
	}
	return notes
}

// upstreamError describes err, why the skill of entry could not be read in
// checkout, its upstream source.
func upstreamError(entry lock.Entry, checkout *source.Checkout, err error) error {
	var invalid *skill.FrontmatterError
	if errors.As(err, &invalid) {
		return fmt.Errorf("skill %s: %s in %s has %w", entry.Name, path.Join(entry.Path, skill.FileName), source.DisplayName(checkout.URL), invalid)
	}
	return fmt.Errorf("skill %s no longer found at %s: %w", entry.Name, entry.Path, err)
}

func compare(status *Status, checkout *source.Checkout) {
	entry := status.Entry
	dir, err := checkout.SkillDir(entry.Path)
	if err != nil {
		status.Err = fmt.Errorf("skill %s: %w", entry.Name, err)
		return
	}
	upstream, err := skill.LoadDir(dir, checkout.Dir)
	if err != nil {
		status.Err = upstreamError(entry, checkout, err)
		return
	}
	upstream.Path = entry.Path
	status.skill = upstream

	switch entry.Tracking {
	case lock.TrackVersion:
		status.Current, status.Latest = entry.Version, upstream.Version
		if upstream.Version == "" {
			status.Err = fmt.Errorf("skill %s no longer declares a version; reinstall with hash tracking", entry.Name)
			return
		}
		status.Available = Newer(upstream.Version, entry.Version)
	case lock.TrackHash:
		hash, err := skill.Hash(dir)
		if err != nil {
			status.Err = err
			return
		}
		status.Current, status.Latest = entry.Hash, hash
		status.Available = hash != entry.Hash
	}
}

// Newer reports whether latest is newer than current. Semantic versions are
// compared numerically; anything else counts as newer when it differs.
func Newer(latest, current string) bool {
	latestVersion, latestErr := semver.NewVersion(latest)
	currentVersion, currentErr := semver.NewVersion(current)
	if latestErr == nil && currentErr == nil {
		return latestVersion.GreaterThan(currentVersion)
	}
	return latest != current
}

// ErrPinned is returned when applying an update to a pinned skill.
var ErrPinned = errors.New("skill is pinned")

// Apply reinstalls the skill of an available update with its recorded agents
// and tracking mode. Pinned skills are refused; see Unpin. The lockfile is
// not saved.
func Apply(installer *install.Installer, status Status) (lock.Entry, error) {
	if status.Entry.Pinned {
		return lock.Entry{}, fmt.Errorf("%w: %s is pinned at %s", ErrPinned, status.Entry.Name, status.Entry.Version)
	}
	if !status.Available || status.checkout == nil {
		return lock.Entry{}, fmt.Errorf("no update available for %s", status.Entry.Name)
	}
	// Agents defined only in someone else's configuration are skipped here but
	// kept in the lockfile.
	var agents []agent.Agent
	for _, agentID := range status.Entry.Agents {
		if known, ok := installer.Registry.Get(agentID); ok {
			agents = append(agents, known)
		}
	}
	if len(agents) == 0 {
		return lock.Entry{}, fmt.Errorf("none of the agents of %s (%s) are known on this machine", status.Entry.Name, strings.Join(status.Entry.Agents, ", "))
	}
	entry, err := installer.Install(install.Request{
		Skill:    status.skill,
		Checkout: status.checkout,
		Agents:   agents,
		Tracking: status.Entry.Tracking,
		// Keep the installed directory name even if upstream renamed the skill.
		Name:  status.Entry.Name,
		Force: true,
	})
	if err != nil {
		return lock.Entry{}, err
	}
	// Keep the unknown agents, and those Install added (see
	// install.CanonicalAgent).
	status.Entry.Agents = slices.Clone(status.Entry.Agents)
	for _, agentID := range entry.Agents {
		if !slices.Contains(status.Entry.Agents, agentID) {
			status.Entry.Agents = append(status.Entry.Agents, agentID)
		}
	}
	entry.Agents = status.Entry.Agents
	installer.Lock.Upsert(entry)
	return entry, nil
}

// UnpinChanges reports whether Unpin reinstalls the skill: upstream differs
// from the pinned version, newer or not, or has other content under the same
// version (fixes made without a version bump).
func (st Status) UnpinChanges() bool {
	if st.Err != nil || st.checkout == nil {
		return false
	}
	if st.Current != st.Latest {
		return true
	}
	// Hashed only here: checks never need it. An unreadable upstream is
	// treated as a change, so reinstalling reports the error.
	hash, err := skill.Hash(st.skill.Dir)
	return err != nil || hash != st.Entry.Hash
}

// Unpinned is the outcome of unpinning a skill.
type Unpinned struct {
	// Entry is the skill's lockfile entry without the pin.
	Entry lock.Entry
	// Reinstalled is set when the skill was reinstalled from upstream.
	Reinstalled bool
}

// Unpin removes the pin of a skill. When upstream differs from the pinned
// version, even when it is older, the skill is reinstalled from upstream and
// Reinstalled is set. The lockfile is not saved.
func Unpin(installer *install.Installer, status Status) (Unpinned, error) {
	status.Entry.Pinned = false
	if !status.UnpinChanges() {
		installer.Lock.Upsert(status.Entry)
		return Unpinned{Entry: status.Entry}, nil
	}
	status.Available = true
	entry, err := Apply(installer, status)
	return Unpinned{Entry: entry, Reinstalled: err == nil}, err
}
