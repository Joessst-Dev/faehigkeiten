package skillslock

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// hashedFile is a file of a skill: its slash-separated path relative to the
// skill folder and its content.
type hashedFile struct {
	path    string
	content []byte
}

var (
	excludedFiles = map[string]bool{"metadata.json": true}
	excludedDirs  = map[string]bool{".git": true, "__pycache__": true, "__pypackages__": true}
)

// Hash returns the computedHash of the skill folder dir, as recorded in
// skills-lock.json version 2: the files the skills CLI installs (no
// metadata.json, no .git, __pycache__ or __pypackages__ folders), with
// symlinks counted as their targets inside dir, sorted by the bytes of their
// paths, each fed into SHA-256 as "path NUL length NUL content" with CRLF
// turned into LF in text files.
func Hash(dir string) (string, error) {
	files, err := collect(dir)
	if err != nil {
		return "", err
	}
	return hashFiles(files), nil
}

// HashSkillFile returns the computedHash of the "skill-file" scope: the hash
// of dir's SKILL.md alone.
func HashSkillFile(dir string) (string, error) {
	content, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		return "", err
	}
	return hashFiles([]hashedFile{{"SKILL.md", content}}), nil
}

func hashFiles(files []hashedFile) string {
	slices.SortFunc(files, func(a, b hashedFile) int { return strings.Compare(a.path, b.path) })
	h := sha256.New()
	for _, f := range files {
		content := normalizeLineEndings(f.content)
		h.Write([]byte(f.path))
		h.Write([]byte{0})
		h.Write([]byte(strconv.Itoa(len(content))))
		h.Write([]byte{0})
		h.Write(content)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// normalizeLineEndings turns CRLF into LF in text files, those without NUL.
func normalizeLineEndings(b []byte) []byte {
	if bytes.IndexByte(b, 0) >= 0 || !bytes.Contains(b, []byte("\r\n")) {
		return b
	}
	return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
}

func collect(dir string) ([]hashedFile, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	root, err = filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var files []hashedFile
	err = collectDir(dir, root, "", root, map[string]bool{}, &files)
	return files, err
}

// collectDir adds the files below dir, whose resolved path is realDir, with
// paths prefixed by prefix. Symlinks are followed when they resolve inside
// root and outside any .git folder; ancestors breaks cycles.
func collectDir(dir, realDir, prefix, root string, ancestors map[string]bool, files *[]hashedFile) error {
	if ancestors[realDir] {
		return nil
	}
	ancestors[realDir] = true
	defer delete(ancestors, realDir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, de := range entries {
		name := de.Name()
		isDir := de.IsDir()
		if excludedFiles[name] && !isDir || isDir && excludedDirs[name] {
			continue
		}
		full := filepath.Join(dir, name)
		childReal := filepath.Join(realDir, name)
		switch {
		case de.Type()&fs.ModeSymlink != 0:
			target, err := filepath.EvalSymlinks(full)
			if err != nil || !allowedTarget(root, target) {
				continue
			}
			fi, err := os.Stat(target)
			if err != nil {
				continue
			}
			isDir = fi.IsDir()
			if isDir && excludedDirs[name] || !isDir && !fi.Mode().IsRegular() {
				continue
			}
			childReal = target
		case !isDir && !de.Type().IsRegular():
			continue
		}
		if isDir {
			if err := collectDir(full, childReal, prefix+name+"/", root, ancestors, files); err != nil {
				return err
			}
			continue
		}
		content, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		*files = append(*files, hashedFile{prefix + name, content})
	}
	return nil
}

// allowedTarget reports whether the resolved path target is root or inside
// it, and not inside a .git folder.
func allowedTarget(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil || rel != "." && !filepath.IsLocal(rel) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
		if strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// legacyHashMatches reports whether dir hashes to want with the hash of
// skills-lock.json version 1: regular files outside .git and node_modules,
// fed into SHA-256 as path and content without framing, in the order of
// JavaScript's locale-dependent localeCompare. That order cannot be
// reproduced exactly, so the likely orders are tried; a match is proof
// enough, as the hash is cryptographic.
func legacyHashMatches(dir, want string) bool {
	var files []hashedFile
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != dir && (d.Name() == ".git" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files = append(files, hashedFile{filepath.ToSlash(rel), content})
		return nil
	})
	if err != nil {
		return false
	}
	orders := []func(a, b hashedFile) int{
		func(a, b hashedFile) int { return strings.Compare(a.path, b.path) },
		func(a, b hashedFile) int {
			if c := strings.Compare(strings.ToLower(a.path), strings.ToLower(b.path)); c != 0 {
				return c
			}
			return strings.Compare(a.path, b.path)
		},
		func(a, b hashedFile) int {
			if c := strings.Compare(collationKey(a.path), collationKey(b.path)); c != 0 {
				return c
			}
			return strings.Compare(a.path, b.path)
		},
	}
	for _, order := range orders {
		slices.SortFunc(files, order)
		h := sha256.New()
		for _, f := range files {
			h.Write([]byte(f.path))
			h.Write(f.content)
		}
		if hex.EncodeToString(h.Sum(nil)) == want {
			return true
		}
	}
	return false
}

// collationKey approximates the primary strength of the Unicode collation
// algorithm for ASCII paths: punctuation sorts before digits, digits before
// letters, and case is ignored.
func collationKey(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r + 0x100)
		case r >= '0' && r <= '9':
			b.WriteRune(r + 0x80)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Matches reports whether the skill folder dir has the content f records for
// name, hashed the way it was recorded: with the version 1 hash in a project
// lockfile not yet upgraded, else the whole folder or, for the "skill-file"
// scope, its SKILL.md alone. recorded is false when f has no content hash
// for name, as in a global lockfile.
func (f *File) Matches(name, dir string) (matches, recorded bool) {
	e, ok := f.Skills[name]
	if f.Kind != Project || !ok || e.ComputedHash == "" {
		return false, false
	}
	if f.Version < f.Kind.version() {
		return legacyHashMatches(dir, e.ComputedHash), true
	}
	hash := Hash
	if e.ComputedHashScope == ScopeSkillFile {
		hash = HashSkillFile
	}
	got, err := hash(dir)
	return err == nil && got == e.ComputedHash, true
}
