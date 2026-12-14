package install

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/skillslock"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// CanonicalAgent is the agent whose directory (.agents/skills) holds the copy
// of a project skill that the skills CLI hashes and links agents to.
const CanonicalAgent = "agents"

// Shared keeps the lockfile of the skills CLI ("npx skills", see package
// skillslock) in step with the installer's lockfile, so a team can use both
// tools. The skills CLI's lockfile records which skills are installed and
// where they come from; faehigkeiten's own lockfile adds what only it knows,
// like the tracking mode and the agents.
type Shared struct {
	Path string
	Kind skillslock.Kind
	// TreeHash returns the git tree hash of a skill directory in a checkout,
	// which global lockfiles record; "" when unknown.
	TreeHash func(checkout *source.Checkout, skillPath string) string
	// Notes describes changes the sync made that the user should know of.
	Notes []string

	installer  *Installer
	treeHashes map[string]string
}

// SharedPath returns where the skills CLI keeps its lockfile for target.
func SharedPath(target Target) string {
	if target.Scope == agent.ScopeGlobal {
		return skillslock.GlobalPath(target.Home)
	}
	return filepath.Join(target.ProjectRoot, skillslock.ProjectFileName)
}

// AttachShared syncs the installer's lockfile with the skills CLI's lockfile
// at path, if there is one, and keeps it in step from then on: every save of
// the lockfile also writes the skills that changed to path. Skills without
// a copy on disk are recorded for defaults, the agents to restore them for.
// It returns nil when there is no file at path.
func (in *Installer) AttachShared(path string, defaults []string) (*Shared, error) {
	kind := skillslock.Project
	if in.Target.Scope == agent.ScopeGlobal {
		kind = skillslock.Global
	}
	sharedFile, err := skillslock.Load(path, kind)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, skillslock.ErrUnsupportedVersion) {
		return nil, fmt.Errorf("%w; please upgrade faehigkeiten", err)
	}
	if err != nil {
		return nil, err
	}
	shared := &Shared{Path: path, Kind: kind, installer: in, treeHashes: map[string]string{}}
	sharedFile.Upgrade(in.Target.ProjectRoot)
	shared.sync(sharedFile, defaults)
	in.Shared = shared
	in.Lock.OnSave = shared.save
	return shared, nil
}

func (sh *Shared) base() string {
	if sh.Kind == skillslock.Project {
		return sh.installer.Target.ProjectRoot
	}
	return ""
}

// sync updates the installer's lockfile from sharedFile in memory. Entries it
// takes from sharedFile are not recorded as changed, so sharedFile is only
// written for skills faehigkeiten changes.
func (sh *Shared) sync(sharedFile *skillslock.File, defaults []string) {
	installer := sh.installer
	installer.Lock.Foreign = nil
	// Changes an earlier run could not share are newer than the shared
	// entries: the next save writes them.
	unshared := map[string]bool{}
	for _, name := range installer.Lock.Changed() {
		unshared[name] = true
	}
	unmanaged := sync.OnceValue(func() map[string]Found {
		found := map[string]Found{}
		for _, candidate := range installer.Unmanaged() {
			found[candidate.Name] = candidate
		}
		return found
	})
	for _, name := range sharedFile.Names() {
		sh.syncEntry(sharedFile, name, unshared[name], unmanaged, defaults)
	}
	sh.syncRemoved(sharedFile, unshared)
}

// syncEntry takes the entry of name from sharedFile into the installer's
// lockfile, unless the lockfile has newer changes (unshared) or already
// records it. unmanaged returns the unmanaged skills by name.
func (sh *Shared) syncEntry(sharedFile *skillslock.File, name string, unshared bool, unmanaged func() map[string]Found, defaults []string) {
	installer := sh.installer
	recorded, ok := sharedFile.Skills[name]
	if !ok {
		installer.Lock.Foreign = append(installer.Lock.Foreign, lock.Foreign{Name: name, Reason: "unreadable entry"})
		return
	}
	entry, err := sh.entryFor(name, recorded)
	if err != nil {
		installer.Lock.Foreign = append(installer.Lock.Foreign, lock.Foreign{Name: name, Source: recorded.Source, Reason: err.Error()})
		return
	}
	previous, managed := installer.Lock.Get(name)
	if unshared || managed && previous.SkillsLock == entry.SkillsLock {
		return
	}
	found := unmanaged()
	if managed {
		entry = sh.refreshed(previous, entry)
	} else {
		entry = sh.adopted(entry, found[name], recorded, defaults)
	}
	if err := entry.Validate(); err != nil {
		installer.Lock.Foreign = append(installer.Lock.Foreign, lock.Foreign{Name: name, Source: recorded.Source, Reason: err.Error()})
		return
	}
	installer.Lock.Put(entry)
}

// syncRemoved forgets the skills the skills CLI removed from sharedFile and
// marks those never shared as changed, so the next save shares them.
func (sh *Shared) syncRemoved(sharedFile *skillslock.File, unshared map[string]bool) {
	installer := sh.installer
	for _, entry := range slices.Clone(installer.Lock.Skills) {
		switch {
		case sharedFile.Has(entry.Name), unshared[entry.Name]:
		case entry.SkillsLock != "":
			// Synced before and gone now: the skills CLI removed it.
			installer.Lock.Forget(entry.Name)
		case entry.Source != "":
			// Never synced: share it with the next save.
			installer.Lock.MarkChanged(entry.Name)
		}
	}
}

// entryFor returns the source fields of recorded as an entry of name.
func (sh *Shared) entryFor(name string, recorded skillslock.Entry) (lock.Entry, error) {
	if err := lock.ValidateName(name); err != nil {
		return lock.Entry{}, err
	}
	if !skillslock.Supported(recorded.SourceType) {
		return lock.Entry{}, fmt.Errorf("source type %q is not supported by faehigkeiten", recorded.SourceType)
	}
	sourceURL, err := recorded.SourceOf(sh.base())
	if err != nil {
		return lock.Entry{}, err
	}
	return lock.Entry{
		Name:       name,
		Source:     sourceURL,
		Path:       recorded.SkillDir(),
		Ref:        recorded.Ref,
		Commit:     recorded.Commit,
		SkillsLock: recorded.Fingerprint(sh.Kind),
	}, nil
}

// refreshed applies the source fields of shared to previous, an entry the
// skills CLI changed since it was synced, and records the installed copy again.
func (sh *Shared) refreshed(previous, shared lock.Entry) lock.Entry {
	entry := previous
	if shared.Source != previous.Source {
		entry.Bundles = nil // another skill now, as when Install replaces it from another source
	}
	entry.Source, entry.Path, entry.Ref, entry.Commit, entry.SkillsLock = shared.Source, shared.Path, shared.Ref, shared.Commit, shared.SkillsLock
	if entry.Pinned && previous.SkillsLock != "" && entry.Commit != previous.Commit {
		entry.Pinned = false
		sh.Notes = append(sh.Notes, fmt.Sprintf("%s was changed with the skills CLI and is no longer pinned", entry.Name))
	}
	sh.addCanonical(&entry)
	dir, err := sh.installer.InstalledDir(entry)
	if err != nil {
		return entry // missing; restored from the shared entry
	}
	installedSkill, err := skill.LoadDir(dir, dir)
	if err != nil {
		return entry
	}
	if entry.Tracking == lock.TrackVersion && !entry.Pinned {
		entry.Version = installedSkill.Version
		if !installedSkill.HasVersion() {
			entry.Tracking, entry.Version = lock.TrackHash, ""
		}
	}
	if entry.Tracking != lock.TrackNone {
		if hash, err := skill.Hash(dir); err == nil {
			entry.Hash = hash
		}
	}
	SetLicense(&entry, installedSkill.License)
	return entry
}

// adopted completes entry, a skill only the shared lockfile records as
// recorded, from its copies on disk found, if any.
func (sh *Shared) adopted(entry lock.Entry, found Found, recorded skillslock.Entry, defaults []string) lock.Entry {
	entry.InstalledAt = sh.installer.now()
	if installedAt, err := time.Parse(time.RFC3339, recorded.InstalledAt); err == nil {
		entry.InstalledAt = installedAt.UTC().Truncate(time.Second)
	}
	entry.Tracking = lock.TrackHash
	if len(found.Dirs) == 0 {
		// Missing: record the agents to restore it for. The tracking mode
		// is chosen when it is restored (see RestoreTracking).
		entry.Agents = slices.Clone(defaults)
		sh.addCanonical(&entry)
		return entry
	}
	entry.Agents = sh.installer.distinctAgents(found.Agents)
	sh.addCanonical(&entry)
	if installedSkill, err := skill.LoadDir(found.Dirs[0], found.Dirs[0]); err == nil {
		entry.Tracking = DefaultAdoptTracking(installedSkill)
		if entry.Tracking == lock.TrackVersion {
			entry.Version = installedSkill.Version
		}
		SetLicense(&entry, installedSkill.License)
	}
	if hash, err := skill.Hash(found.Dirs[0]); err == nil {
		entry.Hash = hash
	}
	return entry
}

// distinctAgents keeps one agent per skill directory: agents sharing a
// directory (like .agents/skills) all see a copy there.
func (in *Installer) distinctAgents(ids []string) []string {
	var distinct, dirs []string
	for _, agentID := range ids {
		knownAgent, ok := in.Registry.Get(agentID)
		if !ok {
			continue
		}
		dir, err := in.Target.dir(knownAgent)
		if err != nil || slices.Contains(dirs, dir) {
			continue
		}
		dirs = append(dirs, dir)
		distinct = append(distinct, agentID)
	}
	return distinct
}

// canonicalDir returns the directory holding the canonical copies of project
// skills, or "" outside projects.
func (sh *Shared) canonicalDir() string {
	if sh == nil || sh.Kind != skillslock.Project {
		return ""
	}
	canonicalAgent, ok := sh.installer.Registry.Get(CanonicalAgent)
	if !ok {
		return ""
	}
	dir, err := sh.installer.Target.dir(canonicalAgent)
	if err != nil {
		return ""
	}
	return dir
}

// addCanonical records the canonical agent for entry when its directory is
// not covered by entry's agents and, unless entry is missing, holds a copy.
func (sh *Shared) addCanonical(entry *lock.Entry) {
	canonical := sh.canonicalDir()
	if canonical == "" {
		return
	}
	dirs, _ := sh.installer.entryDirs(*entry)
	if slices.Contains(dirs, canonical) {
		return
	}
	if exists(filepath.Join(canonical, entry.Name)) || !sh.installer.anyCopy(*entry) {
		entry.Agents = append(entry.Agents, CanonicalAgent)
	}
}

// withCanonical returns agents with the canonical agent added, unless one of
// them already installs into its directory.
func (sh *Shared) withCanonical(agents []agent.Agent) []agent.Agent {
	canonical := sh.canonicalDir()
	if canonical == "" {
		return agents
	}
	if dirs, err := sh.installer.Target.Dirs(agents); err == nil && slices.Contains(dirs, canonical) {
		return agents
	}
	canonicalAgent, _ := sh.installer.Registry.Get(CanonicalAgent)
	return append(slices.Clone(agents), canonicalAgent)
}

// IsShared reports whether the installer keeps a skills CLI lockfile in step.
func (in *Installer) IsShared() bool { return in.Shared != nil }

// recordTree remembers the tree hash of an installed skill for the next save
// of a global lockfile.
func (sh *Shared) recordTree(name string, checkout *source.Checkout, skillPath string) {
	if sh == nil || sh.Kind != skillslock.Global {
		return
	}
	treeHash := ""
	if sh.TreeHash != nil {
		treeHash = sh.TreeHash(checkout, skillPath)
	}
	sh.treeHashes[name] = treeHash
}

// save writes the changed skills of lockfile to the shared lockfile and
// records their new fingerprints in lockfile.
func (sh *Shared) save(lockfile *lock.File, changed []string) error {
	if len(changed) == 0 {
		return nil
	}
	if err := sh.ensureCanonicalCopies(lockfile, changed); err != nil {
		return err
	}
	written := map[string]string{}
	err := skillslock.Update(sh.Path, sh.Kind, func(sharedFile *skillslock.File) error {
		sharedFile.Upgrade(sh.installer.Target.ProjectRoot)
		sh.writeChanged(sharedFile, lockfile, changed, written)
		return nil
	})
	if err != nil {
		return fmt.Errorf("update %s: %w", sh.Path, err)
	}
	for name, fingerprint := range written {
		if entry, ok := lockfile.Get(name); ok {
			entry.SkillsLock = fingerprint
			lockfile.Put(entry)
		}
		delete(sh.treeHashes, name)
	}
	return nil
}

// ensureCanonicalCopies gives the changed skills of lockfile with a source
// their canonical copy: skills managed before the shared lockfile existed may
// lack the copy that the skills CLI checks.
func (sh *Shared) ensureCanonicalCopies(lockfile *lock.File, changed []string) error {
	for _, name := range changed {
		entry, ok := lockfile.Get(name)
		if !ok || entry.Source == "" {
			continue
		}
		if err := sh.installer.EnsureCanonical(entry); err != nil {
			return err
		}
	}
	return nil
}

// writeChanged writes the changed skills of lockfile to sharedFile and
// records the fingerprints of the entries it wrote in written.
func (sh *Shared) writeChanged(sharedFile *skillslock.File, lockfile *lock.File, changed []string, written map[string]string) {
	for _, name := range changed {
		if _, ok := lockfile.GetForeign(name); ok {
			continue
		}
		entry, ok := lockfile.Get(name)
		if !ok {
			sharedFile.Delete(name)
			continue
		}
		if entry.Source == "" {
			continue // managed without a source, which the skills CLI cannot record
		}
		previous, had := sharedFile.Skills[name]
		if !had && sharedFile.Has(name) {
			continue // an entry faehigkeiten cannot read; leave it alone
		}
		updated := sh.sharedEntry(entry, previous, had)
		sharedFile.Set(name, updated)
		written[name] = updated.Fingerprint(sh.Kind)
	}
}

// sharedEntry returns entry as an entry of the shared lockfile, based on
// previous, its current entry there if had.
func (sh *Shared) sharedEntry(entry lock.Entry, previous skillslock.Entry, had bool) skillslock.Entry {
	updated := previous
	oldSource, _ := previous.SourceOf(sh.base())
	sameSource := had && oldSource == entry.Source
	updated.SetSource(entry.Source, sh.base(), sh.Kind)
	// Without a ref the skills CLI follows the default branch; keep that
	// rather than recording the branch faehigkeiten resolved it to.
	if !sameSource || previous.Ref != "" {
		updated.Ref = entry.Ref
	}
	updated.Commit = entry.Commit
	if !sameSource || previous.SkillDir() != entry.Path {
		updated.SkillPath = skillslock.SkillPathFor(entry.Path)
		updated.SkillName = ""
	}
	dir := sh.hashedDir(entry)
	switch sh.Kind {
	case skillslock.Project:
		if dir == "" {
			break // missing: keep the recorded hash
		}
		hashDir := skillslock.Hash
		if updated.ComputedHashScope == skillslock.ScopeSkillFile {
			hashDir = skillslock.HashSkillFile
		}
		if hash, err := hashDir(dir); err == nil {
			updated.ComputedHash = hash
		}
	case skillslock.Global:
		hash, recorded := sh.treeHashes[entry.Name]
		switch {
		case recorded:
		case updated.SourceType == skillslock.TypeLocal && dir != "":
			hash, _ = skillslock.Hash(dir)
		case sameSource && previous.Commit == entry.Commit:
			hash = previous.SkillFolderHash
		case sh.TreeHash != nil:
			// Installed in an earlier run that could not share it.
			hash = sh.TreeHash(&source.Checkout{URL: entry.Source, Ref: entry.Ref, Commit: entry.Commit}, entry.Path)
		}
		updated.SkillFolderHash = hash
		if updated.InstalledAt == "" {
			updated.InstalledAt = skillslock.Timestamp(entry.InstalledAt)
		}
		updated.UpdatedAt = skillslock.Timestamp(sh.installer.now())
	}
	return updated
}

// hashedDir returns the copy of entry that the skills CLI hashes: the
// canonical copy of a project skill, else the first copy; "" when entry is
// missing.
func (sh *Shared) hashedDir(entry lock.Entry) string {
	if canonical := sh.canonicalDir(); canonical != "" && exists(filepath.Join(canonical, entry.Name)) {
		return filepath.Join(canonical, entry.Name)
	}
	dir, err := sh.installer.InstalledDir(entry)
	if err != nil {
		return ""
	}
	return dir
}

// anyCopy reports whether any agent directory of entry holds a copy.
func (in *Installer) anyCopy(entry lock.Entry) bool {
	_, err := in.InstalledDir(entry)
	return err == nil
}

// Missing reports whether no agent directory holds a copy of entry's skill,
// e.g. after cloning a project whose skill directories are not committed.
func (in *Installer) Missing(entry lock.Entry) bool { return !in.anyCopy(entry) }

// RestoreTracking returns the tracking mode to restore entry with from
// atCommit, the skill at its recorded commit: entry's own, unless entry was
// taken from a shared lockfile without a copy on disk and so has no tracking
// state yet.
func RestoreTracking(entry lock.Entry, atCommit skill.Skill) lock.Tracking {
	if entry.Pinned {
		return lock.TrackVersion
	}
	if entry.Tracking == lock.TrackHash && entry.Hash == "" && entry.Version == "" {
		return DefaultAdoptTracking(atCommit)
	}
	if entry.Tracking == lock.TrackVersion && !atCommit.HasVersion() {
		return lock.TrackHash
	}
	return entry.Tracking
}

// MatchesRecorded reports whether the skill folder dir has the content the
// shared lockfile records for name, as skillslock.File.Matches checks it.
// The file is read as it is on disk, not upgraded: upgrading verifies a
// version 1 hash against the canonical copy, which a restore lacks.
func (sh *Shared) MatchesRecorded(name, dir string) (matches, recorded bool) {
	if sh == nil {
		return false, false
	}
	sharedFile, err := skillslock.Load(sh.Path, sh.Kind)
	if err != nil {
		return false, false
	}
	return sharedFile.Matches(name, dir)
}

// EnsureCanonical gives a project skill a copy in .agents/skills, the copy
// the skills CLI hashes and links to, when a skills CLI lockfile is kept in
// step and the skill has copies elsewhere only. The lockfile is not saved.
func (in *Installer) EnsureCanonical(entry lock.Entry) error {
	dir, err := in.InstalledDir(entry)
	if err != nil {
		return nil // missing; restoring it installs the copy
	}
	before := len(entry.Agents)
	if err := in.copyCanonical(&entry, dir); err != nil {
		return err
	}
	if len(entry.Agents) != before {
		in.Lock.Upsert(entry)
	}
	return nil
}
