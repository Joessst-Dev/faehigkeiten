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
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "skills", GlobalFileName)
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
	fSource            = "source"
	fSourceType        = "sourceType"
	fSourceURL         = "sourceUrl"
	fRef               = "ref"
	fCommit            = "commit"
	fSkillPath         = "skillPath"
	fSkillName         = "skillName"
	fComputedHash      = "computedHash"
	fComputedHashScope = "computedHashScope"
	fSkillFolderHash   = "skillFolderHash"
	fInstalledAt       = "installedAt"
	fUpdatedAt         = "updatedAt"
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
	e := Entry{raw: raw}
	for name, dst := range map[string]*string{
		fSource: &e.Source, fSourceType: &e.SourceType, fSourceURL: &e.SourceURL,
		fRef: &e.Ref, fCommit: &e.Commit, fSkillPath: &e.SkillPath, fSkillName: &e.SkillName,
		fComputedHash: &e.ComputedHash, fComputedHashScope: &e.ComputedHashScope,
		fSkillFolderHash: &e.SkillFolderHash, fInstalledAt: &e.InstalledAt, fUpdatedAt: &e.UpdatedAt,
	} {
		v, ok := raw[name]
		if !ok {
			continue
		}
		// Fields of another type are kept as they are but not used.
		_ = json.Unmarshal(v, dst)
	}
	return e, nil
}

// encode returns the entry's fields: those read, with the known ones set from
// e. Required fields are always written, optional ones only when set.
func (e Entry) encode(k Kind) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(e.raw)+8)
	for name, v := range e.raw {
		out[name] = v
	}
	set := func(name, v string, required bool) {
		if v == "" && !required {
			delete(out, name)
			return
		}
		out[name] = mustString(v)
	}
	set(fSource, e.Source, true)
	set(fSourceType, e.SourceType, true)
	set(fSourceURL, e.SourceURL, k == Global)
	set(fRef, e.Ref, false)
	set(fCommit, e.Commit, false)
	set(fSkillPath, e.SkillPath, false)
	set(fSkillName, e.SkillName, false)
	if k == Project {
		set(fComputedHash, e.ComputedHash, true)
		set(fComputedHashScope, e.ComputedHashScope, false)
	} else {
		set(fSkillFolderHash, e.SkillFolderHash, true)
		set(fInstalledAt, e.InstalledAt, true)
		set(fUpdatedAt, e.UpdatedAt, true)
	}
	return out
}

func mustString(s string) json.RawMessage {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s) // strings always encode
	return bytes.TrimRight(buf.Bytes(), "\n")
}

// Fingerprint identifies the content of the entry as it is written to a
// lockfile of kind k, so a change by another tool can be noticed.
func (e Entry) Fingerprint(k Kind) string {
	data, err := marshalCompact(e.encode(k))
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}

// Timestamp formats t like JavaScript's Date.toISOString, as the global
// lockfile stores it.
func Timestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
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
func Parse(data []byte, k Kind) (*File, error) {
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
	if version > k.version() {
		return nil, fmt.Errorf("%w %d (expected %d)", ErrUnsupportedVersion, version, k.version())
	}
	delete(top, "version")
	delete(top, "skills")
	f := &File{Kind: k, Version: version, Skills: map[string]Entry{}, skills: skills, top: top, dirty: map[string]bool{}}
	for name, data := range skills {
		if e, err := decodeEntry(data); err == nil {
			f.Skills[name] = e
		}
	}
	return f, nil
}

// New returns an empty lockfile of kind k.
func New(k Kind) *File {
	f := &File{Kind: k, Version: k.version(), Skills: map[string]Entry{}, skills: map[string]json.RawMessage{}, dirty: map[string]bool{}}
	if k == Global {
		f.top = map[string]json.RawMessage{"dismissed": json.RawMessage("{}")}
	}
	return f
}

// Load reads the lockfile at p. It fails with an error wrapping
// fs.ErrNotExist when there is none.
func Load(p string, k Kind) (*File, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	f, err := Parse(data, k)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	return f, nil
}

// Set replaces the entry of name.
func (f *File) Set(name string, e Entry) {
	f.Skills[name] = e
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
	for n := range f.skills {
		names = append(names, n)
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
		if e, ok := f.Skills[name]; ok && f.dirty[name] {
			data, err := marshalCompact(e.encode(f.Kind))
			if err != nil {
				return nil, err
			}
			raw = data
		}
		skills[name] = raw
	}
	top := make(map[string]any, len(f.top)+2)
	for k, v := range f.top {
		top[k] = v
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
	var buf bytes.Buffer
	if err := json.Indent(&buf, data, "", "  "); err != nil {
		return nil, err
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func marshalCompact(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// sortKeys re-encodes data with the keys of every object sorted, keeping
// numbers as written.
func sortKeys(data []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeSorted(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeSorted(buf *bytes.Buffer, v any) error {
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		// JavaScript compares UTF-16 code units, Go bytes; they agree
		// outside the supplementary planes, which keys do not use.
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			buf.Write(mustString(k))
			buf.WriteByte(':')
			if err := writeSorted(buf, v[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, x := range v {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeSorted(buf, x); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		data, err := marshalCompact(v)
		if err != nil {
			return err
		}
		buf.Write(data)
	}
	return nil
}

// Create writes an empty lockfile of kind k at p. It fails with fs.ErrExist
// when the file exists.
func Create(p string, k Kind) error {
	data, err := New(k).Marshal()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = out.Write(data)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
	}
	return err
}

// Update reads the lockfile at p, applies change and writes it back, holding
// the skills CLI's mutex so that neither tool loses the other's changes. A
// missing file is created empty.
func Update(p string, k Kind, change func(*File) error) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return withFileLock(p, func() error {
		f, err := Load(p, k)
		if errors.Is(err, fs.ErrNotExist) {
			f, err = New(k), nil
		}
		if err != nil {
			return err
		}
		if err := change(f); err != nil {
			return err
		}
		data, err := f.Marshal()
		if err != nil {
			return err
		}
		return writeAtomic(p, data)
	})
}

// writeAtomic replaces p with data through a temporary sibling. A symlinked
// lockfile has its target replaced, not the link.
func writeAtomic(p string, data []byte) error {
	target := p
	if t, err := filepath.EvalSymlinks(p); err == nil {
		target = t
	}
	perm := fs.FileMode(0o644)
	if fi, err := os.Stat(target); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), filepath.Base(target)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return rename(tmp.Name(), target)
}
