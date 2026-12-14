// Package lock reads and writes the lockfile that records installed skills
// and how they are tracked for updates.
package lock

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
)

// FileName is the lockfile name used for project installations.
const FileName = ".faehigkeiten.lock.yaml"

// GlobalFileName is the lockfile name used for global installations.
const GlobalFileName = "global.lock.yaml"

const currentVersion = 1

// Tracking controls how a skill is checked for updates.
type Tracking string

const (
	// TrackVersion compares the version declared in the skill's frontmatter.
	TrackVersion Tracking = "version"
	// TrackHash compares a content hash of the skill directory.
	TrackHash Tracking = "hash"
	// TrackNone disables update checks.
	TrackNone Tracking = "none"
)

// ParseTracking validates a tracking mode string.
func ParseTracking(mode string) (Tracking, error) {
	switch tracking := Tracking(strings.ToLower(mode)); tracking {
	case TrackVersion, TrackHash, TrackNone:
		return tracking, nil
	}
	return "", fmt.Errorf("invalid tracking mode %q (want version, hash or none)", mode)
}

// Entry describes one installed skill.
type Entry struct {
	Name     string   `yaml:"name"`
	Source   string   `yaml:"source"`
	Path     string   `yaml:"path"`
	Ref      string   `yaml:"ref,omitempty"`
	Commit   string   `yaml:"commit,omitempty"`
	Agents   []string `yaml:"agents"`
	Tracking Tracking `yaml:"tracking"`
	// Version is the installed version. It is recorded for version tracking
	// and kept when a skill is switched to hash tracking.
	Version string `yaml:"version,omitempty"`
	Hash    string `yaml:"hash,omitempty"`
	// Pinned entries were installed at a chosen version and are not updated.
	Pinned bool `yaml:"pinned,omitempty"`
	// Bundles lists the bundles the skill was installed from.
	Bundles []string `yaml:"bundles,omitempty"`
	// License is the ID of the skill's license and LicenseFile its license
	// file relative to the source root (see skill.License).
	License     string `yaml:"license,omitempty"`
	LicenseFile string `yaml:"license_file,omitempty"`
	// NoLicense records that the skill has no license, unlike entries
	// written before licenses were recorded.
	NoLicense   bool      `yaml:"no_license,omitempty"`
	InstalledAt time.Time `yaml:"installed_at"`
	// SkillsLock fingerprints the skill's entry in the lockfile of the
	// skills CLI (see package skillslock) as it was last synced, so a change
	// by that tool can be told from an entry it never had.
	SkillsLock string `yaml:"skills_lock,omitempty"`
}

// Foreign is a skill recorded in a shared lockfile (see package skillslock)
// that faehigkeiten cannot manage, e.g. one from an unsupported source type.
type Foreign struct {
	Name   string
	Source string
	// Reason says why the skill cannot be managed.
	Reason string
}

// File is the lockfile content.
type File struct {
	Version int     `yaml:"version"`
	Skills  []Entry `yaml:"skills"`
	// Unshared lists the skills whose last change OnSave could not
	// record, so that a later run records them.
	Unshared []string `yaml:"unshared,omitempty"`

	path string
	// exists records that the file is on disk, so saving keeps it even
	// when it holds no skills.
	exists bool

	// Foreign lists the skills of a shared lockfile that are not managed.
	Foreign []Foreign `yaml:"-"`
	// OnSave, if set, is called by Save before the lockfile is written,
	// with the names of the skills upserted or removed since the last
	// successful call. It may change entries, e.g. to record fingerprints.
	OnSave  func(lockfile *File, changed []string) error `yaml:"-"`
	changed map[string]bool
}

// ErrNotShared marks a Save whose OnSave failed: the lockfile was written,
// and the changed names are kept in it for the next Save.
var ErrNotShared = errors.New("the change is saved and will be shared with the next one")

// PathFor returns the lockfile location for a scope.
func PathFor(scope agent.Scope, projectRoot, configDir string) (string, error) {
	switch scope {
	case agent.ScopeProject:
		if projectRoot == "" {
			return "", errors.New("project root required")
		}
		return filepath.Join(projectRoot, FileName), nil
	case agent.ScopeGlobal:
		return filepath.Join(configDir, GlobalFileName), nil
	}
	return "", fmt.Errorf("unknown scope %q", scope)
}

// Load reads the lockfile at lockPath; a missing file yields an empty lockfile.
func Load(lockPath string) (*File, error) {
	lockfile := &File{Version: currentVersion, path: lockPath}
	data, err := os.ReadFile(lockPath)
	if errors.Is(err, fs.ErrNotExist) {
		return lockfile, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, lockfile); err != nil {
		return nil, fmt.Errorf("parse %s: %w", lockPath, err)
	}
	lockfile.exists = true
	if lockfile.Version > currentVersion {
		return nil, fmt.Errorf("%s has lockfile version %d; please upgrade faehigkeiten", lockPath, lockfile.Version)
	}
	lockfile.Version = currentVersion
	for _, entry := range lockfile.Skills {
		if err := entry.validate(); err != nil {
			return nil, fmt.Errorf("%s: %w", lockPath, err)
		}
	}
	for _, name := range lockfile.Unshared {
		if err := ValidateName(name); err != nil {
			return nil, fmt.Errorf("%s: unshared: %w", lockPath, err)
		}
		lockfile.MarkChanged(name)
	}
	return lockfile, nil
}

// ValidateName rejects skill directory names that could escape or hide in an
// agent's skill directory: path separators, drive or stream separators,
// control characters and leading dots (which also covers "." and "..").
func ValidateName(name string) error {
	if name == "" || strings.HasPrefix(name, ".") || strings.ContainsAny(name, `/\:`) ||
		hasControl(name) || !filepath.IsLocal(name) {
		return fmt.Errorf("invalid skill name %q", name)
	}
	return nil
}

// Validate reports whether the entry is safe to use, as Load checks for
// every entry it reads.
func (e Entry) Validate() error { return e.validate() }

// validate rejects entries that could make file operations escape the skill
// directories or garble terminal output, e.g. from a tampered lockfile
// committed to a project.
func (e Entry) validate() error {
	if err := ValidateName(e.Name); err != nil {
		return err
	}
	if e.Path != "" && e.Path != "." && !filepath.IsLocal(filepath.FromSlash(e.Path)) {
		return fmt.Errorf("skill %s: invalid path %q", e.Name, e.Path)
	}
	// License files are read below the skill or source directory, so their
	// path must be canonical: "skills/pdf/../../x" would pass a prefix check.
	if licenseFile := e.LicenseFile; licenseFile != "" && (path.Clean(licenseFile) != licenseFile || !filepath.IsLocal(filepath.FromSlash(licenseFile))) {
		return fmt.Errorf("skill %s: invalid license file %q", e.Name, licenseFile)
	}
	for _, value := range append([]string{e.Source, e.Path, e.Ref, e.Commit, e.Version, e.Hash, string(e.Tracking), e.License, e.LicenseFile, e.SkillsLock}, e.Agents...) {
		if hasControl(value) {
			return fmt.Errorf("skill %s: invalid value %q", e.Name, value)
		}
	}
	return nil
}

func hasControl(value string) bool {
	return skill.Clean(value) != value
}

// Path returns where the lockfile is stored.
func (f *File) Path() string { return f.path }

// Exists reports whether the lockfile is on disk.
func (f *File) Exists() bool { return f.exists }

// Init writes the lockfile even though it holds no skills, so it can be
// committed before anything is installed. It fails with fs.ErrExist when the
// file is on disk, also when it was created after the lockfile was loaded.
func (f *File) Init() error {
	if f.exists {
		return fmt.Errorf("%s: %w", f.path, fs.ErrExist)
	}
	data, err := f.encode()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(f.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		// Do not leave a partial file that later runs would refuse to
		// initialize and fail to load.
		os.Remove(f.path)
		return err
	}
	f.exists = true
	return nil
}

// Save writes the lockfile, sorted by skill name. An empty lockfile is only
// written when it is already on disk; once created, the file is kept.
//
// OnSave is called first. The lockfile is written even when it fails, as it
// records what is on disk, but the changed names are then kept in it as
// Unshared, so that the next Save, in this run or a later one, passes them
// to OnSave again. The error then wraps ErrNotShared.
func (f *File) Save() error {
	var shareErr error
	if f.OnSave != nil {
		if shareErr = f.OnSave(f, f.Changed()); shareErr == nil {
			f.changed = nil
		}
	}
	f.Unshared = nil
	if shareErr != nil {
		f.Unshared = f.Changed()
	}
	if err := f.save(); err != nil {
		return errors.Join(err, shareErr)
	}
	if shareErr != nil {
		return fmt.Errorf("%w (%w)", shareErr, ErrNotShared)
	}
	return nil
}

func (f *File) save() error {
	if len(f.Skills) == 0 && len(f.Unshared) == 0 && !f.exists {
		return nil
	}
	data, err := f.encode()
	if err != nil {
		return err
	}
	if err := os.WriteFile(f.path, data, 0o644); err != nil {
		return err
	}
	f.exists = true
	return nil
}

// encode sorts the skills by name and returns the file content. It also
// creates the directory of the lockfile.
func (f *File) encode() ([]byte, error) {
	if f.Skills == nil {
		f.Skills = []Entry{} // "skills: []" rather than "skills: null"
	}
	slices.SortFunc(f.Skills, func(left, right Entry) int { return strings.Compare(left.Name, right.Name) })
	data, err := marshal(f)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return nil, err
	}
	header := []byte("# Managed by faehigkeiten (https://github.com/Joessst-Dev/faehigkeiten). Do not edit by hand.\n")
	return append(header, data...), nil
}

// Get returns the entry for the named skill.
func (f *File) Get(name string) (Entry, bool) {
	for _, entry := range f.Skills {
		if entry.Name == name {
			return entry, true
		}
	}
	return Entry{}, false
}

// Changed returns the names of the skills upserted or removed since OnSave
// last succeeded, sorted.
func (f *File) Changed() []string {
	names := make([]string, 0, len(f.changed))
	for name := range f.changed {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// MarkChanged records name as changed for the next OnSave.
func (f *File) MarkChanged(name string) {
	if f.changed == nil {
		f.changed = map[string]bool{}
	}
	f.changed[name] = true
}

// GetForeign returns the foreign skill of that name.
func (f *File) GetForeign(name string) (Foreign, bool) {
	for _, foreign := range f.Foreign {
		if foreign.Name == name {
			return foreign, true
		}
	}
	return Foreign{}, false
}

// Upsert inserts or replaces the entry with the same name.
func (f *File) Upsert(entry Entry) {
	f.MarkChanged(entry.Name)
	for i := range f.Skills {
		if f.Skills[i].Name == entry.Name {
			f.Skills[i] = entry
			return
		}
	}
	f.Skills = append(f.Skills, entry)
}

// Put inserts or replaces an entry without recording it as changed, for
// entries taken from a shared lockfile that already records them.
func (f *File) Put(entry Entry) {
	changed := f.changed[entry.Name]
	f.Upsert(entry)
	if !changed {
		delete(f.changed, entry.Name)
	}
}

// Forget deletes the named entry without recording it as changed, for
// skills another tool removed from a shared lockfile.
func (f *File) Forget(name string) {
	changed := f.changed[name]
	f.Remove(name)
	if !changed {
		delete(f.changed, name)
	}
}

// Remove deletes the named entry and reports whether it existed.
func (f *File) Remove(name string) bool {
	countBefore := len(f.Skills)
	f.MarkChanged(name)
	f.Skills = slices.DeleteFunc(f.Skills, func(entry Entry) bool { return entry.Name == name })
	return len(f.Skills) != countBefore
}

func marshal(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
