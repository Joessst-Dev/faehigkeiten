package skillslock

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ErrUnsupportedSource is returned for entries whose source faehigkeiten
// cannot fetch, e.g. well-known endpoints, downloads and npm packages.
var ErrUnsupportedSource = errors.New("source type not supported by faehigkeiten")

// Supported reports whether faehigkeiten can fetch skills of the source type.
func Supported(sourceType string) bool {
	switch sourceType {
	case TypeGitHub, TypeGitLab, TypeGit, TypeLocal:
		return true
	}
	return false
}

// SourceOf returns the faehigkeiten source location of e. Relative local
// sources are resolved against base, the directory of the lockfile's project.
func (e Entry) SourceOf(base string) (string, error) {
	switch e.SourceType {
	case TypeGitHub:
		src := e.Source
		if e.SourceURL != "" {
			src = e.SourceURL
		}
		return normalizeGit(src)
	case TypeGitLab, TypeGit:
		src := e.SourceURL
		if src == "" {
			src = e.Source
		}
		return normalizeGit(src)
	case TypeLocal:
		return resolveLocalSource(e.Source, base)
	}
	return "", fmt.Errorf("%w: %q", ErrUnsupportedSource, e.SourceType)
}

// resolveLocalSource returns the local source localSource of an entry as a
// clean path, resolved against base when it is relative.
func resolveLocalSource(localSource, base string) (string, error) {
	dir := filepath.FromSlash(localSource)
	if filepath.IsAbs(dir) {
		return filepath.Clean(dir), nil
	}
	if base == "" {
		return "", fmt.Errorf("relative local source %q", localSource)
	}
	return filepath.Clean(filepath.Join(base, dir)), nil
}

// normalizeGit turns a git source of the skills CLI into faehigkeiten's form:
// GitHub URLs without ".git", other URLs as they are.
func normalizeGit(src string) (string, error) {
	src = strings.TrimSpace(src)
	if strings.HasPrefix(src, "git@") || strings.Contains(src, "://") {
		if parsed, err := url.Parse(src); err == nil && strings.EqualFold(parsed.Host, "github.com") && parsed.Scheme == "https" {
			return "https://github.com/" + strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git"), nil
		}
		return strings.TrimSuffix(src, "/"), nil
	}
	// owner/repo, without looking at the disk like source.Normalize does.
	if strings.Count(src, "/") == 1 && !strings.HasPrefix(src, ".") {
		return "https://github.com/" + strings.TrimSuffix(src, ".git"), nil
	}
	return "", fmt.Errorf("unrecognized source %q", src)
}

// SetSource records the faehigkeiten source src in e: owner/repo for GitHub,
// the URL for other git hosts, and the path for local directories, relative
// to base in a project lockfile.
func (e *Entry) SetSource(src, base string, kind Kind) {
	if source.IsLocal(src) {
		e.SourceType = TypeLocal
		e.SourceURL = ""
		e.Source = src
		switch {
		case kind == Global:
			e.SourceURL = src
		case base != "":
			e.Source = portablePath(src, base)
		}
		return
	}
	parsed, err := url.Parse(src)
	if err == nil && parsed.Scheme == "https" && strings.EqualFold(parsed.Host, "github.com") {
		e.SourceType = TypeGitHub
		e.Source = strings.TrimSuffix(strings.Trim(parsed.Path, "/"), ".git")
		e.SourceURL = ""
		if kind == Global {
			e.SourceURL = "https://github.com/" + e.Source + ".git"
		}
		return
	}
	e.SourceType = TypeGit
	if err == nil && strings.EqualFold(parsed.Host, "gitlab.com") {
		e.SourceType = TypeGitLab
	}
	e.Source = src
	e.SourceURL = src
}

// portablePath writes target relative to base with slashes, like "./skills"
// or "../shared", or absolute when that is not possible.
func portablePath(target, base string) string {
	rel, err := filepath.Rel(base, target)
	if err != nil || filepath.IsAbs(rel) {
		return filepath.ToSlash(target)
	}
	rel = filepath.ToSlash(rel)
	switch {
	case rel == ".":
		return "."
	case rel == ".." || strings.HasPrefix(rel, "../"):
		return rel
	}
	return "./" + rel
}

// SkillDir returns the slash-separated directory of the skill inside its
// source, from SkillPath, which names the SKILL.md. It is "" for the source
// root and when the entry records no path.
func (e Entry) SkillDir() string {
	dir := strings.Trim(strings.ReplaceAll(e.SkillPath, `\`, "/"), "/")
	if base := path.Base(dir); strings.EqualFold(base, "SKILL.md") {
		dir = path.Dir(dir)
	}
	if dir == "." {
		return ""
	}
	return dir
}

// SkillPathFor returns the SkillPath of the skill directory dir.
func SkillPathFor(dir string) string {
	dir = strings.Trim(dir, "/")
	if dir == "" || dir == "." {
		return "SKILL.md"
	}
	return dir + "/SKILL.md"
}

// HasSkillFile reports whether dir holds a SKILL.md, in any case.
func HasSkillFile(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, dirEntry := range entries {
		if strings.EqualFold(dirEntry.Name(), "SKILL.md") && !dirEntry.IsDir() {
			return true
		}
	}
	return false
}

// Upgrade migrates entries of an older lockfile version in memory, like the
// skills CLI does when it reads one. A version 1 project hash is replaced by
// the current hash of the skill installed below projectDir when the
// installed files still match it, otherwise it is cleared.
func (f *File) Upgrade(projectDir string) {
	if f.Version >= f.Kind.version() {
		return
	}
	for name, entry := range f.Skills {
		switch f.Kind {
		case Project:
			entry.ComputedHash = upgradedProjectHash(projectDir, name, entry.ComputedHash)
		case Global:
			delete(entry.raw, "contentHash")
		}
		f.Set(name, entry)
	}
	f.Version = f.Kind.version()
}

// upgradedProjectHash returns the current hash of the skill name installed
// below projectDir when its files still match the version 1 hash old, and ""
// otherwise.
func upgradedProjectHash(projectDir, name, old string) string {
	dir := filepath.Join(projectDir, ".agents", "skills", name)
	if old == "" || projectDir == "" || !HasSkillFile(dir) || !legacyHashMatches(dir, old) {
		return ""
	}
	hash, err := Hash(dir)
	if err != nil {
		return ""
	}
	return hash
}
