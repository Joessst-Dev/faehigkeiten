package install

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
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
	TreeHash func(co *source.Checkout, skillPath string) string
	// Notes describes changes the sync made that the user should know of.
	Notes []string

	in         *Installer
	treeHashes map[string]string
}

// SharedPath returns where the skills CLI keeps its lockfile for t.
func SharedPath(t Target) string {
	if t.Scope == agent.ScopeGlobal {
		return skillslock.GlobalPath(t.Home)
	}
	return filepath.Join(t.ProjectRoot, skillslock.ProjectFileName)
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
	f, err := skillslock.Load(path, kind)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, skillslock.ErrUnsupportedVersion) {
		return nil, fmt.Errorf("%w; please upgrade faehigkeiten", err)
	}
	if err != nil {
		return nil, err
	}
	sh := &Shared{Path: path, Kind: kind, in: in, treeHashes: map[string]string{}}
	f.Upgrade(in.Target.ProjectRoot)
	sh.sync(f, defaults)
	in.Shared = sh
	in.Lock.OnSave = sh.save
	return sh, nil
}

func (sh *Shared) base() string {
	if sh.Kind == skillslock.Project {
		return sh.in.Target.ProjectRoot
	}
	return ""
}

// sync updates the installer's lockfile from f in memory. Entries it takes
// from f are not recorded as changed, so f is only written for skills
// faehigkeiten changes.
func (sh *Shared) sync(f *skillslock.File, defaults []string) {
	in := sh.in
	in.Lock.Foreign = nil
	// Changes an earlier run could not share are newer than the shared
	// entries: the next save writes them.
	unshared := map[string]bool{}
	for _, name := range in.Lock.Changed() {
		unshared[name] = true
	}
	var found map[string]Found
	for _, name := range f.Names() {
		se, ok := f.Skills[name]
		if !ok {
			in.Lock.Foreign = append(in.Lock.Foreign, lock.Foreign{Name: name, Reason: "unreadable entry"})
			continue
		}
		e, err := sh.entryFor(name, se)
		if err != nil {
			in.Lock.Foreign = append(in.Lock.Foreign, lock.Foreign{Name: name, Source: se.Source, Reason: err.Error()})
			continue
		}
		prev, managed := in.Lock.Get(name)
		if unshared[name] || managed && prev.SkillsLock == e.SkillsLock {
			continue
		}
		if found == nil {
			found = map[string]Found{}
			for _, f := range in.Unmanaged() {
				found[f.Name] = f
			}
		}
		if managed {
			e = sh.refreshed(prev, e)
		} else {
			e = sh.adopted(e, found[name], se, defaults)
		}
		if err := e.Validate(); err != nil {
			in.Lock.Foreign = append(in.Lock.Foreign, lock.Foreign{Name: name, Source: se.Source, Reason: err.Error()})
			continue
		}
		in.Lock.Put(e)
	}
	for _, e := range slices.Clone(in.Lock.Skills) {
		switch {
		case f.Has(e.Name), unshared[e.Name]:
		case e.SkillsLock != "":
			// Synced before and gone now: the skills CLI removed it.
			in.Lock.Forget(e.Name)
		case e.Source != "":
			// Never synced: share it with the next save.
			in.Lock.MarkChanged(e.Name)
		}
	}
}

// entryFor returns the source fields of se as an entry of name.
func (sh *Shared) entryFor(name string, se skillslock.Entry) (lock.Entry, error) {
	if err := lock.ValidateName(name); err != nil {
		return lock.Entry{}, err
	}
	if !skillslock.Supported(se.SourceType) {
		return lock.Entry{}, fmt.Errorf("source type %q is not supported by faehigkeiten", se.SourceType)
	}
	src, err := se.SourceOf(sh.base())
	if err != nil {
		return lock.Entry{}, err
	}
	return lock.Entry{
		Name:       name,
		Source:     src,
		Path:       se.SkillDir(),
		Ref:        se.Ref,
		Commit:     se.Commit,
		SkillsLock: se.Fingerprint(sh.Kind),
	}, nil
}

// refreshed applies the source fields of shared to prev, an entry the skills
// CLI changed since it was synced, and records the installed copy again.
func (sh *Shared) refreshed(prev, shared lock.Entry) lock.Entry {
	in := sh.in
	e := prev
	if shared.Source != prev.Source {
		e.Bundles = nil // another skill now, as when Install replaces it from another source
	}
	e.Source, e.Path, e.Ref, e.Commit, e.SkillsLock = shared.Source, shared.Path, shared.Ref, shared.Commit, shared.SkillsLock
	if e.Pinned && prev.SkillsLock != "" && e.Commit != prev.Commit {
		e.Pinned = false
		sh.Notes = append(sh.Notes, fmt.Sprintf("%s was changed with the skills CLI and is no longer pinned", e.Name))
	}
	sh.addCanonical(&e)
	dir, err := in.InstalledDir(e)
	if err != nil {
		return e // missing; restored from the shared entry
	}
	s, err := skill.LoadDir(dir, dir)
	if err != nil {
		return e
	}
	if e.Tracking == lock.TrackVersion && !e.Pinned {
		e.Version = s.Version
		if !s.HasVersion() {
			e.Tracking, e.Version = lock.TrackHash, ""
		}
	}
	if e.Tracking != lock.TrackNone {
		if h, err := skill.Hash(dir); err == nil {
			e.Hash = h
		}
	}
	SetLicense(&e, s.License)
	return e
}

// adopted completes e, a skill only the shared lockfile records, from its
// copies on disk f, if any.
func (sh *Shared) adopted(e lock.Entry, f Found, se skillslock.Entry, defaults []string) lock.Entry {
	e.InstalledAt = sh.in.now()
	if t, err := time.Parse(time.RFC3339, se.InstalledAt); err == nil {
		e.InstalledAt = t.UTC().Truncate(time.Second)
	}
	e.Tracking = lock.TrackHash
	if len(f.Dirs) == 0 {
		// Missing: record the agents to restore it for. The tracking mode
		// is chosen when it is restored (see RestoreTracking).
		e.Agents = slices.Clone(defaults)
		sh.addCanonical(&e)
		return e
	}
	e.Agents = sh.in.distinctAgents(f.Agents)
	sh.addCanonical(&e)
	if s, err := skill.LoadDir(f.Dirs[0], f.Dirs[0]); err == nil {
		e.Tracking = DefaultAdoptTracking(s)
		if e.Tracking == lock.TrackVersion {
			e.Version = s.Version
		}
		SetLicense(&e, s.License)
	}
	if h, err := skill.Hash(f.Dirs[0]); err == nil {
		e.Hash = h
	}
	return e
}

// distinctAgents keeps one agent per skill directory: agents sharing a
// directory (like .agents/skills) all see a copy there.
func (in *Installer) distinctAgents(ids []string) []string {
	var out, dirs []string
	for _, id := range ids {
		a, ok := in.Registry.Get(id)
		if !ok {
			continue
		}
		d, err := in.Target.dir(a)
		if err != nil || slices.Contains(dirs, d) {
			continue
		}
		dirs = append(dirs, d)
		out = append(out, id)
	}
	return out
}

// canonicalDir returns the directory holding the canonical copies of project
// skills, or "" outside projects.
func (sh *Shared) canonicalDir() string {
	if sh == nil || sh.Kind != skillslock.Project {
		return ""
	}
	a, ok := sh.in.Registry.Get(CanonicalAgent)
	if !ok {
		return ""
	}
	d, err := sh.in.Target.dir(a)
	if err != nil {
		return ""
	}
	return d
}

// addCanonical records the canonical agent for e when its directory is not
// covered by e's agents and, unless e is missing, holds a copy.
func (sh *Shared) addCanonical(e *lock.Entry) {
	d := sh.canonicalDir()
	if d == "" {
		return
	}
	dirs, _ := sh.in.entryDirs(*e)
	if slices.Contains(dirs, d) {
		return
	}
	if exists(filepath.Join(d, e.Name)) || !sh.in.anyCopy(*e) {
		e.Agents = append(e.Agents, CanonicalAgent)
	}
}

// withCanonical returns agents with the canonical agent added, unless one of
// them already installs into its directory.
func (sh *Shared) withCanonical(agents []agent.Agent) []agent.Agent {
	d := sh.canonicalDir()
	if d == "" {
		return agents
	}
	if dirs, err := sh.in.Target.Dirs(agents); err == nil && slices.Contains(dirs, d) {
		return agents
	}
	a, _ := sh.in.Registry.Get(CanonicalAgent)
	return append(slices.Clone(agents), a)
}

// IsShared reports whether the installer keeps a skills CLI lockfile in step.
func (in *Installer) IsShared() bool { return in.Shared != nil }

// recordTree remembers the tree hash of an installed skill for the next save
// of a global lockfile.
func (sh *Shared) recordTree(name string, co *source.Checkout, skillPath string) {
	if sh == nil || sh.Kind != skillslock.Global {
		return
	}
	h := ""
	if sh.TreeHash != nil {
		h = sh.TreeHash(co, skillPath)
	}
	sh.treeHashes[name] = h
}

// save writes the changed skills of lf to the shared lockfile and records
// their new fingerprints in lf.
func (sh *Shared) save(lf *lock.File, changed []string) error {
	if len(changed) == 0 {
		return nil
	}
	// Skills managed before the shared lockfile existed may lack the
	// canonical copy that the skills CLI checks.
	for _, name := range changed {
		if e, ok := lf.Get(name); ok && e.Source != "" {
			if err := sh.in.EnsureCanonical(e); err != nil {
				return err
			}
		}
	}
	written := map[string]string{}
	err := skillslock.Update(sh.Path, sh.Kind, func(f *skillslock.File) error {
		f.Upgrade(sh.in.Target.ProjectRoot)
		for _, name := range changed {
			if _, ok := lf.GetForeign(name); ok {
				continue
			}
			e, ok := lf.Get(name)
			if !ok {
				f.Delete(name)
				continue
			}
			if e.Source == "" {
				continue // managed without a source, which the skills CLI cannot record
			}
			prev, had := f.Skills[name]
			if !had && f.Has(name) {
				continue // an entry faehigkeiten cannot read; leave it alone
			}
			se := sh.sharedEntry(e, prev, had)
			f.Set(name, se)
			written[name] = se.Fingerprint(sh.Kind)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("update %s: %w", sh.Path, err)
	}
	for name, fp := range written {
		if e, ok := lf.Get(name); ok {
			e.SkillsLock = fp
			lf.Put(e)
		}
		delete(sh.treeHashes, name)
	}
	return nil
}

// sharedEntry returns e as an entry of the shared lockfile, based on prev,
// its current entry there if had.
func (sh *Shared) sharedEntry(e lock.Entry, prev skillslock.Entry, had bool) skillslock.Entry {
	se := prev
	oldSource, _ := prev.SourceOf(sh.base())
	sameSource := had && oldSource == e.Source
	se.SetSource(e.Source, sh.base(), sh.Kind)
	// Without a ref the skills CLI follows the default branch; keep that
	// rather than recording the branch faehigkeiten resolved it to.
	if !sameSource || prev.Ref != "" {
		se.Ref = e.Ref
	}
	se.Commit = e.Commit
	if !sameSource || prev.SkillDir() != e.Path {
		se.SkillPath = skillslock.SkillPathFor(e.Path)
		se.SkillName = ""
	}
	dir := sh.hashedDir(e)
	switch sh.Kind {
	case skillslock.Project:
		if dir == "" {
			break // missing: keep the recorded hash
		}
		hash := skillslock.Hash
		if se.ComputedHashScope == skillslock.ScopeSkillFile {
			hash = skillslock.HashSkillFile
		}
		if h, err := hash(dir); err == nil {
			se.ComputedHash = h
		}
	case skillslock.Global:
		h, recorded := sh.treeHashes[e.Name]
		switch {
		case recorded:
		case se.SourceType == skillslock.TypeLocal && dir != "":
			h, _ = skillslock.Hash(dir)
		case sameSource && prev.Commit == e.Commit:
			h = prev.SkillFolderHash
		case sh.TreeHash != nil:
			// Installed in an earlier run that could not share it.
			h = sh.TreeHash(&source.Checkout{URL: e.Source, Ref: e.Ref, Commit: e.Commit}, e.Path)
		}
		se.SkillFolderHash = h
		if se.InstalledAt == "" {
			se.InstalledAt = skillslock.Timestamp(e.InstalledAt)
		}
		se.UpdatedAt = skillslock.Timestamp(sh.in.now())
	}
	return se
}

// hashedDir returns the copy of e that the skills CLI hashes: the canonical
// copy of a project skill, else the first copy; "" when e is missing.
func (sh *Shared) hashedDir(e lock.Entry) string {
	if d := sh.canonicalDir(); d != "" && exists(filepath.Join(d, e.Name)) {
		return filepath.Join(d, e.Name)
	}
	dir, err := sh.in.InstalledDir(e)
	if err != nil {
		return ""
	}
	return dir
}

// anyCopy reports whether any agent directory of e holds a copy.
func (in *Installer) anyCopy(e lock.Entry) bool {
	_, err := in.InstalledDir(e)
	return err == nil
}

// Missing reports whether no agent directory holds a copy of e's skill, e.g.
// after cloning a project whose skill directories are not committed.
func (in *Installer) Missing(e lock.Entry) bool { return !in.anyCopy(e) }

// RestoreTracking returns the tracking mode to restore e with from s, the
// skill at its recorded commit: e's own, unless e was taken from a shared
// lockfile without a copy on disk and so has no tracking state yet.
func RestoreTracking(e lock.Entry, s skill.Skill) lock.Tracking {
	if e.Pinned {
		return lock.TrackVersion
	}
	if e.Tracking == lock.TrackHash && e.Hash == "" && e.Version == "" {
		return DefaultAdoptTracking(s)
	}
	if e.Tracking == lock.TrackVersion && !s.HasVersion() {
		return lock.TrackHash
	}
	return e.Tracking
}

// MatchesRecorded reports whether the skill folder dir has the content the
// shared lockfile records for name, as skillslock.File.Matches checks it.
// The file is read as it is on disk, not upgraded: upgrading verifies a
// version 1 hash against the canonical copy, which a restore lacks.
func (sh *Shared) MatchesRecorded(name, dir string) (matches, recorded bool) {
	if sh == nil {
		return false, false
	}
	f, err := skillslock.Load(sh.Path, sh.Kind)
	if err != nil {
		return false, false
	}
	return f.Matches(name, dir)
}

// EnsureCanonical gives a project skill a copy in .agents/skills, the copy
// the skills CLI hashes and links to, when a skills CLI lockfile is kept in
// step and the skill has copies elsewhere only. The lockfile is not saved.
func (in *Installer) EnsureCanonical(e lock.Entry) error {
	dir, err := in.InstalledDir(e)
	if err != nil {
		return nil // missing; restoring it installs the copy
	}
	before := len(e.Agents)
	if err := in.copyCanonical(&e, dir); err != nil {
		return err
	}
	if len(e.Agents) != before {
		in.Lock.Upsert(e)
	}
	return nil
}
