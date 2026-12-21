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
	"regexp"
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
	// Lenient is the YAML parser's message when the frontmatter is not valid
	// YAML and was read with its values quoted, as Claude Code reads it; ""
	// for valid frontmatter.
	Lenient string
}

// ShortHash abbreviates a content hash to its first twelve hex digits,
// without the prefix.
func ShortHash(hash string) string {
	digits := strings.TrimPrefix(hash, HashPrefix)
	return digits[:min(12, len(digits))]
}

// HasVersion reports whether the skill declares a version in its frontmatter.
func (s Skill) HasVersion() bool { return s.Version != "" }

// LenientWarning tells that the frontmatter of s, the SKILL.md named by
// subject, is not valid YAML and was read leniently; "" when it is valid.
func (s Skill) LenientWarning(subject string) string {
	if s.Lenient == "" {
		return ""
	}
	return fmt.Sprintf("%s is not valid YAML (%s): it was read with its values quoted, as Claude Code reads it, but other agents may skip the skill", subject, s.Lenient)
}

type frontmatter struct {
	Name        string         `yaml:"name"`
	Description string         `yaml:"description"`
	Version     any            `yaml:"version"`
	License     any            `yaml:"license"`
	Metadata    map[string]any `yaml:"metadata"`
}

// ErrNoFrontmatter is returned when a SKILL.md has no YAML frontmatter block.
var ErrNoFrontmatter = errors.New("no frontmatter")

// FrontmatterError reports frontmatter that is not valid YAML, even when
// read with its values quoted.
type FrontmatterError struct {
	// Reason is the YAML parser's message, safe to print.
	Reason string
}

func (e *FrontmatterError) Error() string { return "invalid frontmatter: " + e.Reason }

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

// Parse extracts metadata from SKILL.md content. Frontmatter that is not
// valid YAML is read again with its values quoted, as Claude Code reads it,
// and the skill is marked Lenient; when that fails too, Parse returns a
// *FrontmatterError.
func Parse(data []byte) (Skill, error) {
	block, ok := extractFrontmatter(data)
	if !ok {
		return Skill{}, ErrNoFrontmatter
	}
	var fields frontmatter
	strictErr := yaml.Unmarshal(block, &fields)
	if strictErr == nil {
		return fields.skill(), nil
	}
	reason := strings.TrimSpace(Clean(strictErr.Error()))
	var quoted frontmatter
	if err := yaml.Unmarshal(quoteValues(block), &quoted); err != nil {
		return Skill{}, &FrontmatterError{Reason: reason}
	}
	parsed := quoted.skill()
	parsed.Lenient = reason
	return parsed, nil
}

// skill returns the metadata of the frontmatter fields.
func (fields frontmatter) skill() Skill {
	parsed := Skill{
		Name:        strings.TrimSpace(Clean(fields.Name)),
		Description: strings.TrimSpace(Clean(fields.Description)),
		Version:     scalar(fields.Version),
		License:     License{ID: scalar(fields.License)},
	}
	if parsed.Version == "" && fields.Metadata != nil {
		parsed.Version = scalar(fields.Metadata["version"])
	}
	return parsed
}

// topLevelValue matches a "key: value" line at the top level of the frontmatter.
var topLevelValue = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):[ \t]+(\S.*?)[ \t]*$`)

// keptValueStarts are the first characters of values quoteValues leaves as
// they are: quoted scalars, flow collections, block scalars, anchors, tags
// and comments.
const keptValueStarts = "\"'[{|>&!#"

// reservedValueStarts are the first characters of values quoteValues always
// quotes: indicators a plain scalar cannot start with that mean nothing in
// frontmatter.
const reservedValueStarts = "@`%*,]}"

// doubleQuoted escapes text for a double-quoted YAML scalar.
var doubleQuoted = strings.NewReplacer(`\`, `\\`, `"`, `\"`)

// quoteValues returns block with the values of top-level keys that YAML
// cannot read as plain scalars written as double-quoted strings, much as
// Claude Code does before it gives up on a SKILL.md. Other values, and their
// comments, stay as they are.
func quoteValues(block []byte) []byte {
	lines := strings.Split(string(block), "\n")
	for i, line := range lines {
		match := topLevelValue.FindStringSubmatch(line)
		if match == nil || !needsQuotes(match[2]) {
			continue
		}
		lines[i] = match[1] + `: "` + doubleQuoted.Replace(match[2]) + `"`
	}
	return []byte(strings.Join(lines, "\n"))
}

// needsQuotes reports whether value, the rest of a "key: value" line, is
// a plain scalar YAML rejects: one that starts with a reserved indicator, or
// that has a ": " or ends with ":" before any comment.
func needsQuotes(value string) bool {
	if strings.ContainsRune(reservedValueStarts, rune(value[0])) {
		return true
	}
	if strings.ContainsRune(keptValueStarts, rune(value[0])) {
		return false
	}
	beforeComment, _, _ := strings.Cut(strings.ReplaceAll(value, "\t", " "), " #")
	return strings.Contains(beforeComment, ": ") || strings.HasSuffix(beforeComment, ":")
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

// Discovery is what Discover found below a root.
type Discovery struct {
	// Skills are the skills it could read, sorted by path.
	Skills []Skill
	// Invalid are the skill directories whose SKILL.md frontmatter it could
	// not parse, sorted by path.
	Invalid []Invalid
}

// Invalid is a skill directory whose SKILL.md frontmatter is not valid YAML,
// even read with its values quoted.
type Invalid struct {
	// Path is the directory relative to the scanned root, using forward slashes.
	Path string
	// Dir is the absolute directory on disk.
	Dir string
	// Err is why its frontmatter could not be parsed.
	Err *FrontmatterError
}

// File is the SKILL.md of i relative to the scanned root, using forward
// slashes: "SKILL.md" for the root itself.
func (i Invalid) File() string { return path.Join(i.Path, FileName) }

// String describes i and why it could not be parsed.
func (i Invalid) String() string { return i.File() + ": " + i.Err.Error() }

// Discover walks root and returns every skill directory below it, and those
// whose SKILL.md it could not parse. Skills nested inside another valid skill
// directory, other than root itself, are not reported separately; a SKILL.md
// that cannot be parsed hides nothing below it.
func Discover(root string) (Discovery, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return Discovery{}, err
	}
	walker := &discoverer{root: root, licenses: licenseFinder{}}
	// A symlinked SKILL.md in an untrusted repository could point anywhere
	// on disk, and symlinks are not copied on install anyway.
	if err := walkRegularFiles(root, walker.visit); err != nil {
		return Discovery{}, err
	}
	found := walker.found
	sort.Slice(found.Skills, func(i, j int) bool { return found.Skills[i].Path < found.Skills[j].Path })
	sort.Slice(found.Invalid, func(i, j int) bool { return found.Invalid[i].Path < found.Invalid[j].Path })
	return found, nil
}

// discoverer collects the skills below root for Discover.
type discoverer struct {
	root     string
	licenses licenseFinder
	found    Discovery
}

// visit records the skill whose SKILL.md is filePath and skips the rest of
// its directory, unless that is the root or the SKILL.md could not be
// parsed: such a file defines no skill to nest others under.
func (d *discoverer) visit(filePath string, entry fs.DirEntry) error {
	if entry.Name() != FileName {
		return nil
	}
	found, parseErr := ParseFile(filePath)
	var invalid *FrontmatterError
	if parseErr != nil && !errors.As(parseErr, &invalid) {
		// A SKILL.md that cannot be read should not break discovery of the others.
		return nil
	}
	dir := filepath.Dir(filePath)
	relativePath, err := filepath.Rel(d.root, dir)
	if err != nil {
		return err
	}
	if hasControl(relativePath) {
		// Such paths cannot be printed safely or recorded in a lockfile.
		return filepath.SkipDir
	}
	d.record(found, invalid, dir, filepath.ToSlash(relativePath))
	if invalid != nil || dir == d.root {
		return nil
	}
	return filepath.SkipDir
}

// record adds the skill in dir, at relativePath below the root: found, or
// an invalid one when its frontmatter could not be parsed.
func (d *discoverer) record(found Skill, invalid *FrontmatterError, dir, relativePath string) {
	if invalid != nil {
		d.found.Invalid = append(d.found.Invalid, Invalid{Path: relativePath, Dir: dir, Err: invalid})
		return
	}
	found.Dir, found.Path = dir, relativePath
	found.resolveLicense(d.root, d.licenses)
	d.found.Skills = append(d.found.Skills, found)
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
