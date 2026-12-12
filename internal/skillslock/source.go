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
		p := filepath.FromSlash(e.Source)
		if !filepath.IsAbs(p) {
			if base == "" {
				return "", fmt.Errorf("relative local source %q", e.Source)
			}
			p = filepath.Join(base, p)
		}
		return filepath.Clean(p), nil
	}
	return "", fmt.Errorf("%w: %q", ErrUnsupportedSource, e.SourceType)
}

// normalizeGit turns a git source of the skills CLI into faehigkeiten's form:
// GitHub URLs without ".git", other URLs as they are.
func normalizeGit(src string) (string, error) {
	src = strings.TrimSpace(src)
	if strings.HasPrefix(src, "git@") || strings.Contains(src, "://") {
		if u, err := url.Parse(src); err == nil && strings.EqualFold(u.Host, "github.com") && u.Scheme == "https" {
			return "https://github.com/" + strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git"), nil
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
func (e *Entry) SetSource(src, base string, k Kind) {
	if source.IsLocal(src) {
		e.SourceType = TypeLocal
		e.SourceURL = ""
		e.Source = src
		if k == Global {
			e.SourceURL = src
		} else if base != "" {
			e.Source = portablePath(src, base)
		}
		return
	}
	u, err := url.Parse(src)
	if err == nil && u.Scheme == "https" && strings.EqualFold(u.Host, "github.com") {
		e.SourceType = TypeGitHub
		e.Source = strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		e.SourceURL = ""
		if k == Global {
			e.SourceURL = "https://github.com/" + e.Source + ".git"
		}
		return
	}
	e.SourceType = TypeGit
	if err == nil && strings.EqualFold(u.Host, "gitlab.com") {
		e.SourceType = TypeGitLab
	}
	e.Source = src
	e.SourceURL = src
}

// portablePath writes p relative to base with slashes, like "./skills" or
// "../shared", or absolute when that is not possible.
func portablePath(p, base string) string {
	rel, err := filepath.Rel(base, p)
	if err != nil || filepath.IsAbs(rel) {
		return filepath.ToSlash(p)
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
	p := strings.Trim(strings.ReplaceAll(e.SkillPath, `\`, "/"), "/")
	if base := path.Base(p); strings.EqualFold(base, "SKILL.md") {
		p = path.Dir(p)
	}
	if p == "." {
		return ""
	}
	return p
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
	for _, de := range entries {
		if strings.EqualFold(de.Name(), "SKILL.md") && !de.IsDir() {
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
	for name, e := range f.Skills {
		switch f.Kind {
		case Project:
			dir := filepath.Join(projectDir, ".agents", "skills", name)
			old := e.ComputedHash
			e.ComputedHash = ""
			if old != "" && projectDir != "" && HasSkillFile(dir) && legacyHashMatches(dir, old) {
				if h, err := Hash(dir); err == nil {
					e.ComputedHash = h
				}
			}
		case Global:
			delete(e.raw, "contentHash")
		}
		f.Set(name, e)
	}
	f.Version = f.Kind.version()
}
