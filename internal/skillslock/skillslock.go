// Package skillslock reads and writes the lockfiles of the skills CLI
// (https://github.com/vercel-labs/skills, "npx skills"), so faehigkeiten can
// share them with it: skills-lock.json in a project and .skill-lock.json for
// global installations.
//
// Fields this package does not know, entries it cannot manage and other
// top-level keys are written back unchanged, and files are written like the
// skills CLI writes them: JSON with keys sorted at every level, indented by two
// spaces, replaced atomically under the CLI's <file>.lock mutex.
package skillslock

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// ProjectFileName is the name of the project lockfile.
const ProjectFileName = "skills-lock.json"

// GlobalFileName is the name of the global lockfile.
const GlobalFileName = ".skill-lock.json"

// Kind tells the project lockfile from the global one; their entries differ.
type Kind int

const (
	// Project is skills-lock.json, with a content hash per skill.
	Project Kind = iota
	// Global is .skill-lock.json, with a folder hash and timestamps.
	Global
)

const (
	projectVersion = 2
	globalVersion  = 3
)

func (k Kind) version() int {
	if k == Global {
		return globalVersion
	}
	return projectVersion
}

func (k Kind) String() string {
	if k == Global {
		return GlobalFileName
	}
	return ProjectFileName
}

// GlobalPath returns where the skills CLI keeps its global lockfile:
// $XDG_STATE_HOME/skills/.skill-lock.json when XDG_STATE_HOME is set,
// otherwise ~/.agents/.skill-lock.json.
func GlobalPath(home string) string {
	if stateHome := os.Getenv("XDG_STATE_HOME"); stateHome != "" {
		return filepath.Join(stateHome, "skills", GlobalFileName)
	}
	return filepath.Join(home, ".agents", GlobalFileName)
}

// Source types written by the skills CLI.
const (
	TypeGitHub = "github"
	TypeGitLab = "gitlab"
	TypeGit    = "git"
	TypeLocal  = "local"
)

// Entry is one skill of a lockfile. Only the fields faehigkeiten uses are
// decoded; the rest is kept as it was read.
type Entry struct {
	Source     string
	SourceType string
	SourceURL  string
	Ref        string
	Commit     string
	// SkillPath is the path of the skill's SKILL.md inside the source.
	SkillPath string
	// SkillName is the skill's name in its source when it was installed
	// under another name.
	SkillName string

	// ComputedHash is the content hash of the installed skill (project
	// lockfiles), see Hash. ComputedHashScope "skill-file" narrows it to
	// the SKILL.md.
	ComputedHash      string
	ComputedHashScope string

	// SkillFolderHash is the git tree hash of the skill folder (global
	// lockfiles); installs that could not read a tree record a content hash.
	SkillFolderHash string
	InstalledAt     string
	UpdatedAt       string

	raw map[string]json.RawMessage
}

// field names of the entries.
const (
	fieldSource            = "source"
	fieldSourceType        = "sourceType"
	fieldSourceURL         = "sourceUrl"
	fieldRef               = "ref"
	fieldCommit            = "commit"
	fieldSkillPath         = "skillPath"
	fieldSkillName         = "skillName"
	fieldComputedHash      = "computedHash"
	fieldComputedHashScope = "computedHashScope"
	fieldSkillFolderHash   = "skillFolderHash"
	fieldInstalledAt       = "installedAt"
	fieldUpdatedAt         = "updatedAt"
)

// ScopeSkillFile is the ComputedHashScope of a hash over the SKILL.md only.
const ScopeSkillFile = "skill-file"

func decodeEntry(data json.RawMessage) (Entry, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return Entry{}, err
	}
	if raw == nil {
		return Entry{}, errors.New("entry is not an object")
	}
	entry := Entry{raw: raw}
	for name, target := range map[string]*string{
		fieldSource: &entry.Source, fieldSourceType: &entry.SourceType, fieldSourceURL: &entry.SourceURL,
		fieldRef: &entry.Ref, fieldCommit: &entry.Commit, fieldSkillPath: &entry.SkillPath, fieldSkillName: &entry.SkillName,
		fieldComputedHash: &entry.ComputedHash, fieldComputedHashScope: &entry.ComputedHashScope,
		fieldSkillFolderHash: &entry.SkillFolderHash, fieldInstalledAt: &entry.InstalledAt, fieldUpdatedAt: &entry.UpdatedAt,
	} {
		value, ok := raw[name]
		if !ok {
			continue
		}
		// Fields of another type are kept as they are but not used.
		_ = json.Unmarshal(value, target)
	}
	return entry, nil
}

// encode returns the entry's fields: those read, with the known ones set from
// e. Required fields are always written, optional ones only when set.
func (e Entry) encode(kind Kind) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(e.raw)+8)
	for name, value := range e.raw {
		out[name] = value
	}
	set := func(name, value string, required bool) {
		if value == "" && !required {
			delete(out, name)
			return
		}
		out[name] = mustString(value)
	}
	set(fieldSource, e.Source, true)
	set(fieldSourceType, e.SourceType, true)
	set(fieldSourceURL, e.SourceURL, kind == Global)
	set(fieldRef, e.Ref, false)
	set(fieldCommit, e.Commit, false)
	set(fieldSkillPath, e.SkillPath, false)
	set(fieldSkillName, e.SkillName, false)
	if kind == Project {
		set(fieldComputedHash, e.ComputedHash, true)
		set(fieldComputedHashScope, e.ComputedHashScope, false)
	} else {
		set(fieldSkillFolderHash, e.SkillFolderHash, true)
		set(fieldInstalledAt, e.InstalledAt, true)
		set(fieldUpdatedAt, e.UpdatedAt, true)
	}
	return out
}

func mustString(value string) json.RawMessage {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value) // strings always encode
	return bytes.TrimRight(encoded.Bytes(), "\n")
}

// Fingerprint identifies the content of the entry as it is written to a
// lockfile of the given kind, so a change by another tool can be noticed.
func (e Entry) Fingerprint(kind Kind) string {
	data, err := marshalCompact(e.encode(kind))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// Timestamp formats instant like JavaScript's Date.toISOString, as the global
// lockfile stores it.
func Timestamp(instant time.Time) string {
	return instant.UTC().Format("2006-01-02T15:04:05.000Z")
}

// File is the content of a lockfile.
type File struct {
	Kind    Kind
	Version int
	Skills  map[string]Entry

	// skills holds the entries as read, including those that could not be
	// decoded; top holds the other top-level keys.
	skills map[string]json.RawMessage
	top    map[string]json.RawMessage
	// dirty names the entries set since the file was read; the others are
	// written back byte for byte.
	dirty map[string]bool
}

// ErrUnsupportedVersion is returned for lockfiles written by a newer skills CLI.
var ErrUnsupportedVersion = errors.New("unsupported lockfile version")

// Parse decodes a lockfile. Entries that are not objects are kept but left
// out of Skills.
func Parse(data []byte, kind Kind) (*File, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, err
	}
	var version int
	if err := json.Unmarshal(top["version"], &version); err != nil || top["version"] == nil {
		return nil, errors.New(`expected an object with "version" and "skills"`)
	}
	var skills map[string]json.RawMessage
	if err := json.Unmarshal(top["skills"], &skills); err != nil || skills == nil {
		return nil, errors.New(`expected an object with "version" and "skills"`)
	}
	if version > kind.version() {
		return nil, fmt.Errorf("%w %d (expected %d)", ErrUnsupportedVersion, version, kind.version())
	}
	delete(top, "version")
	delete(top, "skills")
	file := &File{Kind: kind, Version: version, Skills: map[string]Entry{}, skills: skills, top: top, dirty: map[string]bool{}}
	for name, entryData := range skills {
		if entry, err := decodeEntry(entryData); err == nil {
			file.Skills[name] = entry
		}
	}
	return file, nil
}

// New returns an empty lockfile of the given kind.
func New(kind Kind) *File {
	file := &File{Kind: kind, Version: kind.version(), Skills: map[string]Entry{}, skills: map[string]json.RawMessage{}, dirty: map[string]bool{}}
	if kind == Global {
		file.top = map[string]json.RawMessage{"dismissed": json.RawMessage("{}")}
	}
	return file
}

// Load reads the lockfile at lockfilePath. It fails with an error wrapping
// fs.ErrNotExist when there is none.
func Load(lockfilePath string, kind Kind) (*File, error) {
	data, err := os.ReadFile(lockfilePath)
	if err != nil {
		return nil, err
	}
	file, err := Parse(data, kind)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", lockfilePath, err)
	}
	return file, nil
}

// Set replaces the entry of name.
func (f *File) Set(name string, entry Entry) {
	f.Skills[name] = entry
	f.skills[name] = nil // encoded from Skills
	f.dirty[name] = true
}

// Delete removes the entry of name and reports whether it existed.
func (f *File) Delete(name string) bool {
	_, ok := f.skills[name]
	delete(f.Skills, name)
	delete(f.skills, name)
	delete(f.dirty, name)
	return ok
}

// Names returns the names of all entries, also those that could not be
// decoded, sorted.
func (f *File) Names() []string {
	names := make([]string, 0, len(f.skills))
	for name := range f.skills {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Has reports whether the file holds an entry for name, also one that could
// not be decoded.
func (f *File) Has(name string) bool {
	_, ok := f.skills[name]
	return ok
}

// Marshal encodes the file like the skills CLI does.
func (f *File) Marshal() ([]byte, error) {
	skills := make(map[string]json.RawMessage, len(f.skills))
	for name, raw := range f.skills {
		if entry, ok := f.Skills[name]; ok && f.dirty[name] {
			data, err := marshalCompact(entry.encode(f.Kind))
			if err != nil {
				return nil, err
			}
			raw = data
		}
		skills[name] = raw
	}
	top := make(map[string]any, len(f.top)+2)
	for key, value := range f.top {
		top[key] = value
	}
	top["version"] = f.Kind.version()
	top["skills"] = skills
	data, err := marshalCompact(top)
	if err != nil {
		return nil, err
	}
	// Indenting a compact document sorts nothing, so sort keys of nested
	// objects that were kept as read first.
	data, err = sortKeys(data)
	if err != nil {
		return nil, err
	}
	var indented bytes.Buffer
	if err := json.Indent(&indented, data, "", "  "); err != nil {
		return nil, err
	}
	indented.WriteByte('\n')
	return indented.Bytes(), nil
}

func marshalCompact(value any) ([]byte, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(encoded.Bytes(), "\n"), nil
}

// sortKeys re-encodes data with the keys of every object sorted, keeping
// numbers as written.
func sortKeys(data []byte) ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var document any
	if err := decoder.Decode(&document); err != nil {
		return nil, err
	}
	var sorted bytes.Buffer
	if err := writeSorted(&sorted, document); err != nil {
		return nil, err
	}
	return sorted.Bytes(), nil
}

func writeSorted(out *bytes.Buffer, value any) error {
	switch typed := value.(type) {
	case map[string]any:
		return writeSortedObject(out, typed)
	case []any:
		return writeSortedArray(out, typed)
	default:
		data, err := marshalCompact(typed)
		if err != nil {
			return err
		}
		out.Write(data)
	}
	return nil
}

// writeSortedObject writes object with its keys sorted.
func writeSortedObject(out *bytes.Buffer, object map[string]any) error {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	// JavaScript compares UTF-16 code units, Go bytes; they agree
	// outside the supplementary planes, which keys do not use.
	sort.Strings(keys)
	out.WriteByte('{')
	for i, key := range keys {
		if i > 0 {
			out.WriteByte(',')
		}
		out.Write(mustString(key))
		out.WriteByte(':')
		if err := writeSorted(out, object[key]); err != nil {
			return err
		}
	}
	out.WriteByte('}')
	return nil
}

// writeSortedArray writes array with the keys of its objects sorted.
func writeSortedArray(out *bytes.Buffer, array []any) error {
	out.WriteByte('[')
	for i, element := range array {
		if i > 0 {
			out.WriteByte(',')
		}
		if err := writeSorted(out, element); err != nil {
			return err
		}
	}
	out.WriteByte(']')
	return nil
}

// Create writes an empty lockfile of the given kind at lockfilePath. It
// fails with fs.ErrExist when the file exists.
func Create(lockfilePath string, kind Kind) error {
	data, err := New(kind).Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(lockfilePath), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(lockfilePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(lockfilePath)
	}
	return err
}

// Update reads the lockfile at lockfilePath, applies change and writes it
// back, holding the skills CLI's mutex so that neither tool loses the other's
// changes. A missing file is created empty.
func Update(lockfilePath string, kind Kind, change func(*File) error) error {
	if err := os.MkdirAll(filepath.Dir(lockfilePath), 0o755); err != nil {
		return err
	}
	return withFileLock(lockfilePath, func() error {
		file, err := Load(lockfilePath, kind)
		if errors.Is(err, fs.ErrNotExist) {
			file, err = New(kind), nil
		}
		if err != nil {
			return err
		}
		if err := change(file); err != nil {
			return err
		}
		data, err := file.Marshal()
		if err != nil {
			return err
		}
		return writeAtomic(lockfilePath, data)
	})
}

// writeAtomic replaces lockfilePath with data through a temporary sibling. A
// symlinked lockfile has its target replaced, not the link.
func writeAtomic(lockfilePath string, data []byte) error {
	target := lockfilePath
	if resolved, err := filepath.EvalSymlinks(lockfilePath); err == nil {
		target = resolved
	}
	mode := fs.FileMode(0o644)
	if fileInfo, err := os.Stat(target); err == nil {
		mode = fileInfo.Mode().Perm()
	}
	tempFile, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tempFile.Name())
	_, err = tempFile.Write(data)
	if closeErr := tempFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tempFile.Name(), mode); err != nil {
		return err
	}
	return rename(tempFile.Name(), target)
}
