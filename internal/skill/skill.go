// Package skill discovers agent skills (directories containing a SKILL.md)
// and computes their metadata and content hashes.
package skill

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"
)

// FileName is the marker file that identifies a skill directory.
const FileName = "SKILL.md"

// HashPrefix is prepended to every content hash.
const HashPrefix = "sha256:"

// Skill describes a single skill found in a repository tree.
type Skill struct {
	Name        string
	Description string
	Version     string
	// Path is the skill directory relative to the scanned root, using forward slashes.
	Path string
	// Dir is the absolute directory on disk.
	Dir string
	// License is the license of the skill. Parse only records the license
	// field of the frontmatter; LoadDir and Discover complete it.
	License License
}

// ShortHash abbreviates a content hash to its first twelve hex digits,
// without the prefix.
func ShortHash(hash string) string {
	digits := strings.TrimPrefix(hash, HashPrefix)
	return digits[:min(12, len(digits))]
}

// HasVersion reports whether the skill declares a version in its frontmatter.
func (s Skill) HasVersion() bool { return s.Version != "" }

type frontmatter struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Version     any            `yaml:"version"`
	License     any            `yaml:"license"`
	Metadata    map[string]any `yaml:"metadata"`
}

// ErrNoFrontmatter is returned when a SKILL.md has no YAML frontmatter block.
var ErrNoFrontmatter = errors.New("no frontmatter")

// ParseFile reads a SKILL.md and returns its metadata. Name falls back to the
// directory name when the frontmatter omits it.
func ParseFile(file string) (Skill, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return Skill{}, err
	}
	parsed, err := Parse(data)
	if err != nil && !errors.Is(err, ErrNoFrontmatter) {
		return Skill{}, fmt.Errorf("parse %s: %w", file, err)
	}
	if parsed.Name == "" {
		parsed.Name = Clean(filepath.Base(filepath.Dir(file)))
	}
	return parsed, nil
}

// Clean makes text from untrusted repositories safe to print: control
// characters (including terminal escape sequences' ESC) become spaces and
// bidirectional overrides are dropped.
func Clean(text string) string {
	return strings.Map(func(char rune) rune {
		switch {
		case unicode.Is(unicode.Bidi_Control, char):
			return -1
		case unicode.IsControl(char):
			return ' '
		}
		return char
	}, text)
}

func hasControl(text string) bool {
	return Clean(text) != text
}

// Parse extracts metadata from SKILL.md content.
func Parse(data []byte) (Skill, error) {
	block, ok := extractFrontmatter(data)
	if !ok {
		return Skill{}, ErrNoFrontmatter
	}
	var fields frontmatter
	if err := yaml.Unmarshal(block, &fields); err != nil {
		return Skill{}, err
	}
	parsed := Skill{
		Name:        strings.TrimSpace(Clean(fields.Name)),
		Description: strings.TrimSpace(Clean(fields.Description)),
		Version:     scalar(fields.Version),
		License:     License{ID: scalar(fields.License)},
	}
	if parsed.Version == "" && fields.Metadata != nil {
		parsed.Version = scalar(fields.Metadata["version"])
	}
	return parsed, nil
}

func scalar(value any) string {
	switch value.(type) {
	case nil, map[string]any, []any:
		return ""
	}
	return strings.TrimSpace(Clean(fmt.Sprint(value)))
}

func extractFrontmatter(data []byte) ([]byte, bool) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if !scanner.Scan() || strings.TrimSpace(scanner.Text()) != "---" {
		return nil, false
	}
	var block bytes.Buffer
	for scanner.Scan() {
		line := scanner.Text()
		if strings.TrimSpace(line) == "---" {
			return block.Bytes(), true
		}
		block.WriteString(line)
		block.WriteByte('\n')
	}
	return nil, false
}

var skippedDirs = map[string]bool{".git": true, "node_modules": true}

// walkRegularFiles walks root and calls visit for every regular file, skipping
// the directories in skippedDirs below root. As with filepath.WalkDir,
// filepath.SkipDir from visit skips the rest of the file's directory.
func walkRegularFiles(root string, visit func(filePath string, entry fs.DirEntry) error) error {
	return filepath.WalkDir(root, func(walkedPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if walkedPath != root && skippedDirs[entry.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		return visit(walkedPath, entry)
	})
}

// Discover walks root and returns every skill directory below it, sorted by path.
// Skills nested inside another skill directory are not reported separately.
func Discover(root string) ([]Skill, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var skills []Skill
	licenses := licenseFinder{}
	// A symlinked SKILL.md in an untrusted repository could point anywhere
	// on disk, and symlinks are not copied on install anyway.
	err = walkRegularFiles(root, func(filePath string, entry fs.DirEntry) error {
		if entry.Name() != FileName {
			return nil
		}
		found, err := ParseFile(filePath)
		if err != nil {
			// A malformed skill should not break discovery of the others.
			return nil
		}
		dir := filepath.Dir(filePath)
		relativePath, err := filepath.Rel(root, dir)
		if err != nil {
			return err
		}
		if hasControl(relativePath) {
			// Such paths cannot be printed safely or recorded in a lockfile.
			return filepath.SkipDir
		}
		found.Dir = dir
		found.Path = filepath.ToSlash(relativePath)
		found.resolveLicense(root, licenses)
		skills = append(skills, found)
		if dir != root {
			return filepath.SkipDir
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(skills, func(i, j int) bool { return skills[i].Path < skills[j].Path })
	return skills, nil
}

// Hash returns a deterministic content hash of the skill directory: SHA-256
// over every file's slash-separated relative path and content, in sorted order.
func Hash(dir string) (string, error) {
	// WalkDir does not descend into a symlinked root, and installers commonly
	// link skill directories, so resolve it first.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	var files []string
	err = walkRegularFiles(dir, func(filePath string, _ fs.DirEntry) error {
		relativePath, err := filepath.Rel(dir, filePath)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(relativePath))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	hasher := sha256.New()
	for _, relativePath := range files {
		if err := hashFile(hasher, dir, relativePath); err != nil {
			return "", err
		}
	}
	return HashPrefix + hex.EncodeToString(hasher.Sum(nil)), nil
}

func hashFile(hasher io.Writer, dir, relativePath string) error {
	file, err := os.Open(filepath.Join(dir, filepath.FromSlash(relativePath)))
	if err != nil {
		return err
	}
	defer file.Close()
	fmt.Fprintf(hasher, "%s\x00", path.Clean(relativePath))
	_, err = io.Copy(hasher, file)
	fmt.Fprint(hasher, "\x00")
	return err
}
