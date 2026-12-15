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
	slices.SortFunc(files, comparePaths)
	hasher := sha256.New()
	for _, file := range files {
		content := normalizeLineEndings(file.content)
		hasher.Write([]byte(file.path))
		hasher.Write([]byte{0})
		hasher.Write([]byte(strconv.Itoa(len(content))))
		hasher.Write([]byte{0})
		hasher.Write(content)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// comparePaths orders files by the bytes of their paths.
func comparePaths(left, right hashedFile) int {
	return strings.Compare(left.path, right.path)
}

// normalizeLineEndings turns CRLF into LF in text files, those without NUL.
func normalizeLineEndings(content []byte) []byte {
	if bytes.IndexByte(content, 0) >= 0 || !bytes.Contains(content, []byte("\r\n")) {
		return content
	}
	return bytes.ReplaceAll(content, []byte("\r\n"), []byte("\n"))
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
	for _, dirEntry := range entries {
		name := dirEntry.Name()
		full := filepath.Join(dir, name)
		child, include := resolveCollectedEntry(dirEntry, full, filepath.Join(realDir, name), root)
		if !include {
			continue
		}
		if child.isDir {
			if err := collectDir(full, child.realPath, prefix+name+"/", root, ancestors, files); err != nil {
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

// collectedEntry is a directory entry that is hashed: its resolved path and
// whether it is a directory.
type collectedEntry struct {
	realPath string
	isDir    bool
}

// resolveCollectedEntry decides whether the directory entry at full is hashed
// and returns its resolved path and whether it is a directory. Excluded names,
// non-regular files and symlinks pointing outside root are left out.
func resolveCollectedEntry(dirEntry fs.DirEntry, full, childReal, root string) (collectedEntry, bool) {
	name := dirEntry.Name()
	isDir := dirEntry.IsDir()
	if excludedFiles[name] && !isDir || isDir && excludedDirs[name] {
		return collectedEntry{}, false
	}
	if dirEntry.Type()&fs.ModeSymlink != 0 {
		return resolveCollectedSymlink(name, full, root)
	}
	if !isDir && !dirEntry.Type().IsRegular() {
		return collectedEntry{}, false
	}
	return collectedEntry{realPath: childReal, isDir: isDir}, true
}

// resolveCollectedSymlink follows the symlink full when its target is allowed
// and is a directory or a regular file.
func resolveCollectedSymlink(name, full, root string) (collectedEntry, bool) {
	target, err := filepath.EvalSymlinks(full)
	if err != nil || !allowedTarget(root, target) {
		return collectedEntry{}, false
	}
	fileInfo, err := os.Stat(target)
	if err != nil {
		return collectedEntry{}, false
	}
	isDir := fileInfo.IsDir()
	if isDir && excludedDirs[name] || !isDir && !fileInfo.Mode().IsRegular() {
		return collectedEntry{}, false
	}
	return collectedEntry{realPath: target, isDir: isDir}, true
}

// allowedTarget reports whether the resolved path target is root or inside
// it, and not inside a .git folder.
func allowedTarget(root, target string) bool {
	relativePath, err := filepath.Rel(root, target)
	if err != nil || relativePath != "." && !filepath.IsLocal(relativePath) {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(relativePath), "/") {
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
	files, err := collectLegacy(dir)
	if err != nil {
		return false
	}
	orders := []func(left, right hashedFile) int{
		comparePaths,
		compareLowercasePaths,
		compareCollationKeys,
	}
	for _, order := range orders {
		slices.SortFunc(files, order)
		if legacyHash(files) == want {
			return true
		}
	}
	return false
}

// collectLegacy reads the files hashed by the version 1 hash: regular files
// below dir, outside .git and node_modules folders.
func collectLegacy(dir string) ([]hashedFile, error) {
	var files []hashedFile
	err := filepath.WalkDir(dir, func(walkedPath string, dirEntry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if dirEntry.IsDir() {
			return skipLegacyDir(dir, walkedPath, dirEntry)
		}
		if !dirEntry.Type().IsRegular() {
			return nil
		}
		relativePath, err := filepath.Rel(dir, walkedPath)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(walkedPath)
		if err != nil {
			return err
		}
		files = append(files, hashedFile{filepath.ToSlash(relativePath), content})
		return nil
	})
	return files, err
}

// skipLegacyDir returns filepath.SkipDir for the .git and node_modules
// folders below dir.
func skipLegacyDir(dir, walkedPath string, dirEntry fs.DirEntry) error {
	if walkedPath != dir && (dirEntry.Name() == ".git" || dirEntry.Name() == "node_modules") {
		return filepath.SkipDir
	}
	return nil
}

// legacyHash returns the version 1 hash of files in their current order.
func legacyHash(files []hashedFile) string {
	hasher := sha256.New()
	for _, file := range files {
		hasher.Write([]byte(file.path))
		hasher.Write(file.content)
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

// compareLowercasePaths orders files by their lowercased paths, then by
// their paths.
func compareLowercasePaths(left, right hashedFile) int {
	if order := strings.Compare(strings.ToLower(left.path), strings.ToLower(right.path)); order != 0 {
		return order
	}
	return strings.Compare(left.path, right.path)
}

// compareCollationKeys orders files by the collation keys of their paths,
// then by their paths.
func compareCollationKeys(left, right hashedFile) int {
	if order := strings.Compare(collationKey(left.path), collationKey(right.path)); order != 0 {
		return order
	}
	return strings.Compare(left.path, right.path)
}

// collationKey approximates the primary strength of the Unicode collation
// algorithm for ASCII paths: punctuation sorts before digits, digits before
// letters, and case is ignored.
func collationKey(filePath string) string {
	var key strings.Builder
	for _, char := range strings.ToLower(filePath) {
		switch {
		case char >= 'a' && char <= 'z':
			key.WriteRune(char + 0x100)
		case char >= '0' && char <= '9':
			key.WriteRune(char + 0x80)
		default:
			key.WriteRune(char)
		}
	}
	return key.String()
}

// Matches reports whether the skill folder dir has the content f records for
// name, hashed the way it was recorded: with the version 1 hash in a project
// lockfile not yet upgraded, else the whole folder or, for the "skill-file"
// scope, its SKILL.md alone. recorded is false when f has no content hash
// for name, as in a global lockfile.
func (f *File) Matches(name, dir string) (matches, recorded bool) {
	entry, ok := f.Skills[name]
	if f.Kind != Project || !ok || entry.ComputedHash == "" {
		return false, false
	}
	if f.Version < f.Kind.version() {
		return legacyHashMatches(dir, entry.ComputedHash), true
	}
	hash := Hash
	if entry.ComputedHashScope == ScopeSkillFile {
		hash = HashSkillFile
	}
	got, err := hash(dir)
	return err == nil && got == entry.ComputedHash, true
}
