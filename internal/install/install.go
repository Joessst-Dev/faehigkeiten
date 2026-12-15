// Package install copies skills into agent skill directories and keeps the
// lockfile in sync.
package install

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ErrConflict is returned when the target directory exists but is not managed
// by faehigkeiten for the same source.
var ErrConflict = errors.New("skill directory already exists")

// Target describes where skills get installed.
type Target struct {
	Scope       agent.Scope
	ProjectRoot string
	Home        string
}

// Dirs returns the distinct skill directories of agents for this target.
func (t Target) Dirs(agents []agent.Agent) ([]string, error) {
	var dirs []string
	for _, knownAgent := range agents {
		dir, err := t.dir(knownAgent)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// dir returns the skill directory of knownAgent for this target. In a
// project, the directory must not be reached through a symlink: a cloned
// repository could otherwise commit e.g. .claude/skills -> ../.. and redirect
// installs and removals to anywhere on disk.
func (t Target) dir(knownAgent agent.Agent) (string, error) {
	dir, err := knownAgent.Dir(t.Scope, t.ProjectRoot, t.Home)
	if err != nil {
		return "", err
	}
	if t.Scope != agent.ScopeProject {
		return dir, nil
	}
	if err := noSymlinks(t.ProjectRoot, dir); err != nil {
		return "", fmt.Errorf("agent %s: %w", knownAgent.ID, err)
	}
	return dir, nil
}

// noSymlinks fails if any existing path component of dir below root is a
// symlink. Directories configured outside root are left to the user.
func noSymlinks(root, dir string) error {
	relativePath, err := filepath.Rel(root, dir)
	if err != nil || !filepath.IsLocal(relativePath) {
		return nil
	}
	path := root
	for part := range strings.SplitSeq(relativePath, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		fileInfo, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fileInfo.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("refusing to use %s: it is a symlink", path)
		}
	}
	return nil
}

// Request describes a single skill installation.
type Request struct {
	Skill    skill.Skill
	Checkout *source.Checkout
	Agents   []agent.Agent
	Tracking lock.Tracking
	// Name overrides the directory name derived from the skill's name. Updates
	// use it to keep the name recorded in the lockfile.
	Name string
	// Force overwrites existing directories that are not managed by this lockfile.
	Force bool
	// Pinned records the installation as pinned to the skill's version. It
	// implies version tracking.
	Pinned bool
	// Bundle names the bundle the skill is installed from, if any. It is added
	// to the bundles recorded for the skill.
	Bundle string
}

// PinLabel describes a skill pinned at version.
func PinLabel(version string) string { return "pinned at " + version }

// Describe summarizes how an installed skill is tracked, e.g. "version 1.2.0",
// "pinned at 1.0.0", "hash 6a01b6dc757b" or "untracked".
func Describe(entry lock.Entry) string {
	switch entry.Tracking {
	case lock.TrackVersion:
		if entry.Pinned {
			return PinLabel(entry.Version)
		}
		return "version " + entry.Version
	case lock.TrackHash:
		return "hash " + skill.ShortHash(entry.Hash)
	}
	return "untracked"
}

// DefaultTracking is version tracking for versioned skills and no tracking
// otherwise; hash tracking is an explicit opt-in.
func DefaultTracking(candidate skill.Skill) lock.Tracking {
	if candidate.HasVersion() {
		return lock.TrackVersion
	}
	return lock.TrackNone
}

// Trackings lists the tracking modes in the order they are offered.
var Trackings = []lock.Tracking{lock.TrackVersion, lock.TrackHash, lock.TrackNone}

// AvailableTracking lists the tracking modes a skill supports: all of
// Trackings, without version tracking for skills without a version.
func AvailableTracking(candidate skill.Skill) []lock.Tracking {
	modes := slices.Clone(Trackings)
	if !candidate.HasVersion() {
		modes = slices.DeleteFunc(modes, func(tracking lock.Tracking) bool { return tracking == lock.TrackVersion })
	}
	return modes
}

var invalidName = regexp.MustCompile(`[^a-z0-9._-]+`)

// DirName turns a skill name into a safe directory name.
func DirName(name string) string {
	dirName := invalidName.ReplaceAllString(strings.ToLower(strings.TrimSpace(name)), "-")
	dirName = strings.Trim(dirName, "-.")
	if dirName == "" {
		return "skill"
	}
	return dirName
}

// Installer installs skills for one target and lockfile.
type Installer struct {
	Target   Target
	Lock     *lock.File
	Registry *agent.Registry
	Now      func() time.Time
	// Shared is the skills CLI lockfile kept in step, if any (see
	// AttachShared).
	Shared *Shared
}

// foreignErr returns an error when name belongs to a skill of the shared
// lockfile that faehigkeiten cannot manage.
func (in *Installer) foreignErr(name string) error {
	if foreign, ok := in.Lock.GetForeign(name); ok {
		return fmt.Errorf("%w: %s is managed by the skills CLI (%s)", ErrConflict, name, foreign.Reason)
	}
	return nil
}

// Install copies the skill to every agent directory and records it in the
// lockfile. The lockfile is not saved.
func (in *Installer) Install(request Request) (lock.Entry, error) {
	request, err := withInstallDefaults(request)
	if err != nil {
		return lock.Entry{}, err
	}
	name, err := in.installName(request)
	if err != nil {
		return lock.Entry{}, err
	}
	if in.Shared != nil {
		// The skills CLI hashes and links the copy in .agents/skills.
		request.Agents = in.Shared.withCanonical(request.Agents)
	}
	dirs, err := in.Target.Dirs(request.Agents)
	if err != nil {
		return lock.Entry{}, err
	}
	previous, managed := in.Lock.Get(name)
	previousDirs, err := in.replacedDirs(request, previous, managed)
	if err != nil {
		return lock.Entry{}, err
	}
	if err := copyIntoDirs(request, name, dirs, previousDirs); err != nil {
		return lock.Entry{}, err
	}
	entry, err := in.installedEntry(request, name, previous, managed)
	if err != nil {
		return lock.Entry{}, err
	}
	in.Shared.recordTree(name, request.Checkout, request.Skill.Path)
	in.Lock.Upsert(entry)
	return entry, nil
}

// withInstallDefaults checks that request selects agents and fills in its
// tracking mode: version tracking when pinned, else the skill's default.
func withInstallDefaults(request Request) (Request, error) {
	if len(request.Agents) == 0 {
		return request, errors.New("no agents selected")
	}
	if request.Pinned {
		request.Tracking = lock.TrackVersion
	}
	if request.Tracking == "" {
		request.Tracking = DefaultTracking(request.Skill)
	}
	if request.Tracking == lock.TrackVersion && !request.Skill.HasVersion() {
		return request, fmt.Errorf("skill %s has no version; use hash tracking instead", request.Skill.Name)
	}
	return request, nil
}

// installName returns the directory name request installs the skill under: the
// requested name, else one derived from the skill's name.
func (in *Installer) installName(request Request) (string, error) {
	name := DirName(request.Skill.Name)
	if request.Name != "" {
		if err := lock.ValidateName(request.Name); err != nil {
			return "", err
		}
		name = request.Name
	}
	if err := in.foreignErr(name); err != nil {
		return "", err
	}
	return name, nil
}

// replacedDirs returns the agent directories of previous, the entry request
// replaces if managed, after checking that request may replace it.
func (in *Installer) replacedDirs(request Request, previous lock.Entry, managed bool) ([]string, error) {
	if !managed {
		return nil, nil
	}
	// Local-only entries (adopted without a source) may be replaced by any source.
	if previous.Source != "" && previous.Source != request.Checkout.URL && !request.Force {
		return nil, fmt.Errorf("%w: %s is installed from %s", ErrConflict, previous.Name, previous.Source)
	}
	return in.entryDirs(previous)
}

// copyIntoDirs copies the skill of request as name into every directory of dirs
// and removes the copies in previousDirs that are no longer selected.
func copyIntoDirs(request Request, name string, dirs, previousDirs []string) error {
	targets := make([]string, len(dirs))
	for i, dir := range dirs {
		targets[i] = filepath.Join(dir, name)
	}
	if !request.Force {
		if err := checkUnmanagedTargets(dirs, targets, previousDirs); err != nil {
			return err
		}
	}
	if err := replaceDirs(request.Skill.Dir, targets); err != nil {
		return err
	}
	// Remove copies for agents that are no longer selected.
	for _, previousDir := range previousDirs {
		if slices.Contains(dirs, previousDir) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(previousDir, name)); err != nil {
			return err
		}
	}
	return nil
}

// checkUnmanagedTargets fails for the first of targets, the copies to write
// into dirs, that exists in a directory not in previousDirs.
func checkUnmanagedTargets(dirs, targets, previousDirs []string) error {
	for i, dir := range dirs {
		if exists(targets[i]) && !slices.Contains(previousDirs, dir) {
			return fmt.Errorf("%w: %s", ErrConflict, targets[i])
		}
	}
	return nil
}

// installedEntry returns the lockfile entry of the skill request installed as
// name, replacing previous if managed.
func (in *Installer) installedEntry(request Request, name string, previous lock.Entry, managed bool) (lock.Entry, error) {
	entry := lock.Entry{
		Name:        name,
		Source:      request.Checkout.URL,
		Path:        request.Skill.Path,
		Ref:         request.Checkout.Ref,
		Commit:      request.Checkout.Commit,
		Tracking:    request.Tracking,
		Pinned:      request.Pinned,
		InstalledAt: in.now(),
	}
	if managed && previous.Source == request.Checkout.URL {
		// The same skill installed again, e.g. updated: it stays in its bundles.
		entry.Bundles = slices.Clone(previous.Bundles)
	}
	if request.Bundle != "" && !hasBundle(entry.Bundles, request.Bundle) {
		entry.Bundles = append(entry.Bundles, request.Bundle)
	}
	SetLicense(&entry, request.Skill.License)
	for _, selected := range request.Agents {
		entry.Agents = append(entry.Agents, selected.ID)
	}
	if request.Tracking == lock.TrackVersion {
		entry.Version = request.Skill.Version
	}
	if request.Tracking == lock.TrackNone {
		return entry, nil
	}
	// The hash describes the installed content. Hash tracking compares it
	// with upstream; all tracked skills use it to detect local edits.
	hash, err := skill.Hash(request.Skill.Dir)
	if err != nil {
		return lock.Entry{}, err
	}
	entry.Hash = hash
	return entry, nil
}

// hasBundle reports whether bundles contains bundle, ignoring case.
func hasBundle(bundles []string, bundle string) bool {
	return slices.ContainsFunc(bundles, func(recorded string) bool { return strings.EqualFold(recorded, bundle) })
}

// Modified reports whether an installed copy of the skill differs from the
// content recorded in the lockfile, i.e. it was edited locally. Entries
// without a recorded hash (untracked skills) are never reported.
func (in *Installer) Modified(entry lock.Entry) (bool, error) {
	if entry.Hash == "" {
		return false, nil
	}
	dirs, err := in.entryDirs(entry)
	if err != nil {
		return false, err
	}
	for _, dir := range dirs {
		copyDir := filepath.Join(dir, entry.Name)
		if !exists(copyDir) {
			continue // a missing copy is restored by the next install
		}
		hash, err := skill.Hash(copyDir)
		if err != nil {
			return false, err
		}
		if hash != entry.Hash {
			return true, nil
		}
	}
	return false, nil
}

// Uninstall removes the named skill from every agent directory and from the
// lockfile. The lockfile is not saved.
func (in *Installer) Uninstall(name string) error {
	entry, ok := in.Lock.Get(name)
	if !ok {
		return fmt.Errorf("skill %s is not installed", name)
	}
	dirs, err := in.entryDirs(entry)
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if err := os.RemoveAll(filepath.Join(dir, entry.Name)); err != nil {
			return err
		}
	}
	in.Lock.Remove(name)
	return nil
}

// entryDirs returns the agent directories recorded for an entry, skipping
// agents that are no longer known or no longer support the target's scope.
// Unsafe directories are still an error.
func (in *Installer) entryDirs(entry lock.Entry) ([]string, error) {
	var dirs []string
	for _, agentID := range entry.Agents {
		knownAgent, ok := in.Registry.Get(agentID)
		if !ok {
			continue
		}
		if _, err := knownAgent.Dir(in.Target.Scope, in.Target.ProjectRoot, in.Target.Home); err != nil {
			continue
		}
		dir, err := in.Target.dir(knownAgent)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// InstalledSkill loads the first installed copy of entry.
func (in *Installer) InstalledSkill(entry lock.Entry) (skill.Skill, error) {
	dir, err := in.InstalledDir(entry)
	if err != nil {
		return skill.Skill{}, err
	}
	return skill.LoadDir(dir, dir)
}

// UnknownVersion is recorded for a version-tracked skill whose installed copy
// declares no version, so any upstream version counts as an update.
const UnknownVersion = "0.0.0"

// Choice is the outcome of switching an entry to one tracking mode: the
// entry as it would be recorded, or why it cannot switch.
type Choice struct {
	Tracking lock.Tracking
	Entry    lock.Entry
	// NeedsUpstream is set for version tracking of a skill whose installed
	// copy declares no version. Entry then records UnknownVersion, and is
	// only valid when upstream declares a version.
	NeedsUpstream bool
	Err           error
}

// Choices returns the outcome of switching entry to each of Trackings,
// reading and hashing the installed copy at most once.
func (in *Installer) Choices(entry lock.Entry) []Choice {
	installed := in.installedCopy(entry)
	choices := make([]Choice, 0, len(Trackings))
	for _, tracking := range Trackings {
		choices = append(choices, installed.retracked(tracking))
	}
	return choices
}

// Retracked returns the outcome of switching entry to tracking mode tracking.
// Nothing is reinstalled: the recorded content hash is kept, so local edits
// are still detected, and only computed from the installed copy when the
// skill was untracked. Switching to hash tracking keeps the recorded version,
// so version tracking can be restored; without one, the version comes from
// the installed copy (see Choice.NeedsUpstream). The lockfile is not changed.
func (in *Installer) Retracked(entry lock.Entry, tracking lock.Tracking) Choice {
	return in.installedCopy(entry).retracked(tracking)
}

// installedCopy switches one entry to other tracking modes, loading and
// hashing its installed copy only when needed and at most once.
type installedCopy struct {
	entry lock.Entry
	load  func() (skill.Skill, error)
	hash  func() (string, error)
}

func (in *Installer) installedCopy(entry lock.Entry) installedCopy {
	load := sync.OnceValues(func() (skill.Skill, error) { return in.InstalledSkill(entry) })
	return installedCopy{
		entry: entry,
		load:  load,
		hash: sync.OnceValues(func() (string, error) {
			installedSkill, err := load()
			if err != nil {
				return "", err
			}
			return skill.Hash(installedSkill.Dir)
		}),
	}
}

func (c installedCopy) retracked(tracking lock.Tracking) Choice {
	choice, err := c.switched(tracking)
	if err != nil {
		return Choice{Tracking: tracking, Err: err}
	}
	return choice
}

// switched returns the choice of switching the entry to tracking, with its
// entry and NeedsUpstream set; failures are returned as the error.
func (c installedCopy) switched(tracking lock.Tracking) (Choice, error) {
	choice := Choice{Tracking: tracking, Entry: c.entry}
	entry := &choice.Entry
	if _, err := lock.ParseTracking(string(tracking)); err != nil {
		return choice, err
	}
	switch {
	case entry.Tracking == tracking:
		return choice, nil
	case entry.Pinned:
		return choice, fmt.Errorf("%s is %s; unpin it first (faehigkeiten update %s --unpin)", entry.Name, PinLabel(entry.Version), entry.Name)
	case tracking == lock.TrackNone:
		entry.Tracking, entry.Version, entry.Hash = tracking, "", ""
		return choice, nil
	case entry.Source == "":
		return choice, fmt.Errorf("%s is managed without a source and cannot be tracked for updates", entry.Name)
	}
	if tracking == lock.TrackVersion && entry.Version == "" {
		installedSkill, err := c.load()
		if err != nil {
			return choice, err
		}
		entry.Version = installedSkill.Version
		if !installedSkill.HasVersion() {
			entry.Version, choice.NeedsUpstream = UnknownVersion, true
		}
	}
	if entry.Hash == "" {
		var err error
		if entry.Hash, err = c.hash(); err != nil {
			return choice, err
		}
	}
	entry.Tracking = tracking
	return choice, nil
}

// License returns the license recorded for an entry.
func License(entry lock.Entry) skill.License {
	return skill.License{ID: entry.License, File: entry.LicenseFile}
}

// SetLicense records license in an entry.
func SetLicense(entry *lock.Entry, license skill.License) {
	entry.License, entry.LicenseFile, entry.NoLicense = license.ID, license.File, license == (skill.License{})
}

// InstalledDir returns the first installed copy of an entry's skill.
func (in *Installer) InstalledDir(entry lock.Entry) (string, error) {
	dirs, err := in.entryDirs(entry)
	if err != nil {
		return "", err
	}
	for _, dir := range dirs {
		if copyDir := filepath.Join(dir, entry.Name); exists(copyDir) {
			return copyDir, nil
		}
	}
	return "", fmt.Errorf("skill %s is not installed for any known agent", entry.Name)
}

func (in *Installer) now() time.Time {
	if in.Now != nil {
		return in.Now()
	}
	return time.Now().UTC().Truncate(time.Second)
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// replaceDirs copies sourceDir to every directory of targetDirs. All copies are
// first written to temporary siblings and only swapped in once every copy
// succeeded, so a failed copy leaves all of them untouched.
func replaceDirs(sourceDir string, targetDirs []string) error {
	tempDirs := make([]string, 0, len(targetDirs))
	defer func() {
		for _, tempDir := range tempDirs {
			os.RemoveAll(tempDir)
		}
	}()
	for _, targetDir := range targetDirs {
		if err := os.MkdirAll(filepath.Dir(targetDir), 0o755); err != nil {
			return err
		}
		tempDir, err := os.MkdirTemp(filepath.Dir(targetDir), "."+filepath.Base(targetDir)+".tmp-")
		if err != nil {
			return err
		}
		tempDirs = append(tempDirs, tempDir)
		if err := copyTree(sourceDir, tempDir); err != nil {
			return err
		}
	}
	for i, targetDir := range targetDirs {
		if err := os.RemoveAll(targetDir); err != nil {
			return err
		}
		if err := os.Rename(tempDirs[i], targetDir); err != nil {
			return err
		}
	}
	return nil
}

func copyTree(sourceDir, targetDir string) error {
	return filepath.WalkDir(sourceDir, func(path string, dirEntry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relativePath, err := filepath.Rel(sourceDir, path)
		if err != nil {
			return err
		}
		target := filepath.Join(targetDir, relativePath)
		if dirEntry.IsDir() {
			if path != sourceDir && dirEntry.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		if !dirEntry.Type().IsRegular() {
			return nil
		}
		info, err := dirEntry.Info()
		if err != nil {
			return err
		}
		return copyFile(path, target, info.Mode().Perm())
	})
}

func copyFile(sourcePath, targetPath string, mode fs.FileMode) error {
	input, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(targetPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode|0o200)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		output.Close()
		return err
	}
	return output.Close()
}

// Found is a skill present in agent directories but not managed by the lockfile,
// e.g. one copied by hand or installed with another tool.
type Found struct {
	Name        string
	Description string
	Version     string
	// Agents lists the IDs of agents whose directory contains the skill.
	Agents []string
	// Dirs are the skill directories on disk.
	Dirs []string
}

// CheckDirs returns an error if the skill has no directories.
func (f Found) CheckDirs() error {
	if len(f.Dirs) == 0 {
		return fmt.Errorf("skill %s has no directories", f.Name)
	}
	return nil
}

// License resolves the license of an unmanaged skill from its first
// directory alone; the repository it came from is unknown. It reads the
// directory each time, so callers only ask for skills they show.
func (f Found) License() skill.License {
	if len(f.Dirs) == 0 {
		return skill.License{}
	}
	loaded, err := skill.LoadDir(f.Dirs[0], f.Dirs[0])
	if err != nil {
		return skill.License{}
	}
	return loaded.License
}

// Unmanaged scans the skill directories of all known agents for the target and
// returns skills that are not recorded in the lockfile, sorted by name.
func (in *Installer) Unmanaged() []Found {
	scan := unmanagedScan{
		managed: in.managedDirs(),
		byName:  map[string]*Found{},
		scanned: map[string]bool{},
	}
	for _, knownAgent := range in.Registry.All() {
		in.scanUnmanaged(&scan, knownAgent)
	}
	slices.Sort(scan.names)
	unmanaged := make([]Found, 0, len(scan.names))
	for _, name := range scan.names {
		unmanaged = append(unmanaged, *scan.byName[name])
	}
	return unmanaged
}

// unmanagedScan collects the unmanaged skills Unmanaged finds.
type unmanagedScan struct {
	// managed holds the directories of the copies of managed skills.
	managed map[string]bool
	byName  map[string]*Found
	// names lists the keys of byName in the order they were found.
	names []string
	// scanned holds the skill directories already recorded, which agents
	// sharing a skill directory would otherwise record twice.
	scanned map[string]bool
}

// add records the skill parsed from dir, named name, for the agent agentID.
func (scan *unmanagedScan) add(agentID, name, dir string, parsed skill.Skill) {
	found, ok := scan.byName[name]
	if !ok {
		found = &Found{Name: name, Description: parsed.Description, Version: parsed.Version}
		scan.byName[name] = found
		scan.names = append(scan.names, name)
	}
	found.Agents = append(found.Agents, agentID)
	if !scan.scanned[dir] {
		scan.scanned[dir] = true
		found.Dirs = append(found.Dirs, dir)
	}
}

// managedDirs returns the directories of all installed copies of the skills
// in the lockfile.
func (in *Installer) managedDirs() map[string]bool {
	managed := map[string]bool{}
	for _, entry := range in.Lock.Skills {
		dirs, _ := in.entryDirs(entry)
		for _, dir := range dirs {
			managed[filepath.Join(dir, entry.Name)] = true
		}
	}
	return managed
}

// scanUnmanaged adds the unmanaged skills in the skill directory of
// knownAgent to scan.
func (in *Installer) scanUnmanaged(scan *unmanagedScan, knownAgent agent.Agent) {
	root, err := in.Target.dir(knownAgent)
	if err != nil {
		return
	}
	dirEntries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, dirEntry := range dirEntries {
		dir := filepath.Join(root, dirEntry.Name())
		parsed, ok := in.unmanagedSkill(scan.managed, dirEntry.Name(), dir)
		if !ok {
			continue
		}
		scan.add(knownAgent.ID, dirEntry.Name(), dir, parsed)
	}
}

// unmanagedSkill parses the skill in dir, named name, unless it is managed
// or cannot be managed.
func (in *Installer) unmanagedSkill(managed map[string]bool, name, dir string) (skill.Skill, bool) {
	// Names a lockfile cannot hold (e.g. hidden ones) cannot be managed,
	// and skills of the shared lockfile that faehigkeiten cannot manage
	// are listed as such.
	if managed[dir] || lock.ValidateName(name) != nil {
		return skill.Skill{}, false
	}
	if _, foreign := in.Lock.GetForeign(name); foreign {
		return skill.Skill{}, false
	}
	// Stat follows symlinks, which other installers commonly use.
	if fileInfo, err := os.Stat(dir); err != nil || !fileInfo.IsDir() {
		return skill.Skill{}, false
	}
	parsed, err := skill.ParseFile(filepath.Join(dir, skill.FileName))
	if err != nil {
		return skill.Skill{}, false
	}
	return parsed, true
}

// Adoption is the outcome of adopting several skills.
type Adoption struct {
	// Entries are the adopted skills.
	Entries []lock.Entry
	// Errors are the requests that failed, each naming its skill.
	Errors []error
}

// AdoptAll adopts each request and saves the lockfile once. A request that
// fails is reported in Errors and does not stop the others. If saving fails,
// the adopted entries are removed again so that a later save does not record
// them unnoticed, and the error is returned.
func (in *Installer) AdoptAll(requests []AdoptRequest) (Adoption, error) {
	var adoption Adoption
	for _, request := range requests {
		entry, err := in.Adopt(request)
		if err != nil {
			adoption.Errors = append(adoption.Errors, fmt.Errorf("%s: %w", request.Found.Name, err))
			continue
		}
		adoption.Entries = append(adoption.Entries, entry)
	}
	if len(adoption.Entries) == 0 {
		return Adoption{Errors: adoption.Errors}, nil
	}
	if err := in.Lock.Save(); err != nil {
		if errors.Is(err, lock.ErrNotShared) {
			return adoption, err // adopted, only not shared yet
		}
		for _, entry := range adoption.Entries {
			in.Lock.Remove(entry.Name)
		}
		return Adoption{Errors: adoption.Errors}, err
	}
	return adoption, nil
}

// Adoptable returns the unmanaged skills that can be adopted. Copies of a
// managed skill in another agent's directory are left out: their name is
// already taken in the lockfile.
func (in *Installer) Adoptable() []Found {
	var adoptable []Found
	for _, found := range in.Unmanaged() {
		if _, ok := in.Lock.Get(found.Name); !ok {
			adoptable = append(adoptable, found)
		}
	}
	return adoptable
}

// RemoveFound deletes the directories of an unmanaged skill.
func RemoveFound(found Found) error {
	for _, dir := range found.Dirs {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

// AdoptRequest turns an unmanaged skill into a managed one without touching
// its files.
type AdoptRequest struct {
	Found Found
	// Checkout and Upstream identify the source to track. Both nil adopts the
	// skill as local-only, which records it without update tracking.
	Checkout *source.Checkout
	Upstream *skill.Skill
	// Tracking defaults to DefaultAdoptTracking.
	Tracking lock.Tracking
}

// DefaultAdoptTracking is version tracking for versioned skills and hash
// tracking otherwise. Unlike installs, an adopted skill was chosen for its
// source, so it is checked for updates unless the caller opts out.
func DefaultAdoptTracking(candidate skill.Skill) lock.Tracking {
	return AvailableTracking(candidate)[0]
}

// Adopt records an unmanaged skill in the lockfile. The installed files are
// kept as they are; the recorded version or hash describes the local copy, so
// an update check reports a difference to upstream right away. The lockfile
// is not saved.
func (in *Installer) Adopt(request AdoptRequest) (lock.Entry, error) {
	found := request.Found
	if err := in.checkAdoptable(found); err != nil {
		return lock.Entry{}, err
	}
	entry := lock.Entry{Name: found.Name, Agents: found.Agents, Tracking: lock.TrackNone, InstalledAt: in.now()}
	// Local-only skills have no path; their directory is their root.
	SetLicense(&entry, found.License())
	if request.Checkout == nil || request.Upstream == nil {
		if request.Tracking != "" && request.Tracking != lock.TrackNone {
			return lock.Entry{}, fmt.Errorf("local-only skill %s cannot be tracked for updates", found.Name)
		}
		in.Lock.Upsert(entry)
		return entry, nil
	}

	local, err := skill.Hash(found.Dirs[0])
	if err != nil {
		return lock.Entry{}, err
	}
	upstream, err := skill.Hash(request.Upstream.Dir)
	if err != nil {
		return lock.Entry{}, err
	}
	entry.Source = request.Checkout.URL
	entry.Path = request.Upstream.Path
	SetLicense(&entry, request.Upstream.License)
	entry.Ref = request.Checkout.Ref
	if local == upstream {
		// Only claim a commit when the local copy matches it exactly.
		entry.Commit = request.Checkout.Commit
		in.Shared.recordTree(found.Name, request.Checkout, request.Upstream.Path)
	}
	if err := setAdoptTracking(&entry, request, local); err != nil {
		return lock.Entry{}, err
	}
	if err := in.copyCanonical(&entry, found.Dirs[0]); err != nil {
		return lock.Entry{}, err
	}
	in.Lock.Upsert(entry)
	return entry, nil
}

// checkAdoptable fails when found cannot be adopted: its name is invalid,
// taken in the lockfile or by the shared lockfile, or it has no directories.
func (in *Installer) checkAdoptable(found Found) error {
	if err := lock.ValidateName(found.Name); err != nil {
		return err
	}
	if err := found.CheckDirs(); err != nil {
		return err
	}
	if _, ok := in.Lock.Get(found.Name); ok {
		return fmt.Errorf("%w: %s is already managed", ErrConflict, found.Name)
	}
	return in.foreignErr(found.Name)
}

// setAdoptTracking records the tracking mode of request in entry, with the
// version of the local copy and its hash local.
func setAdoptTracking(entry *lock.Entry, request AdoptRequest, local string) error {
	entry.Tracking = request.Tracking
	if entry.Tracking == "" {
		entry.Tracking = DefaultAdoptTracking(*request.Upstream)
	}
	switch entry.Tracking {
	case lock.TrackVersion:
		if !request.Upstream.HasVersion() {
			return fmt.Errorf("upstream skill %s has no version; use hash tracking instead", request.Upstream.Name)
		}
		entry.Version = request.Found.Version
		if entry.Version == "" {
			// Unknown local version: any upstream version counts as an update.
			entry.Version = UnknownVersion
		}
	case lock.TrackHash, lock.TrackNone:
	default:
		return fmt.Errorf("invalid tracking mode %q", entry.Tracking)
	}
	if entry.Tracking != lock.TrackNone {
		entry.Hash = local
	}
	return nil
}

// copyCanonical copies an adopted project skill from dir into .agents/skills
// when a skills CLI lockfile is kept in step and it has no copy there yet,
// since that is the copy the skills CLI hashes and links to.
func (in *Installer) copyCanonical(entry *lock.Entry, dir string) error {
	canonical := in.Shared.canonicalDir()
	if canonical == "" {
		return nil
	}
	if dirs, err := in.entryDirs(*entry); err != nil || slices.Contains(dirs, canonical) {
		return err
	}
	if err := replaceDirs(dir, []string{filepath.Join(canonical, entry.Name)}); err != nil {
		return err
	}
	entry.Agents = append(entry.Agents, CanonicalAgent)
	return nil
}
