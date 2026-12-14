package skill

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// License describes the license of a skill.
type License struct {
	// ID is an SPDX identifier, or the text of the license field of the
	// frontmatter when it is not one and no license file could be identified.
	ID string
	// File is the license file, slash-separated and relative to the root the
	// license was resolved against ("" when there is none).
	File string
}

// Label returns a short description of the license: its ID (only the first
// sentence of a descriptive license field), "custom" for an unidentified
// license file, or "" when no license is known.
func (l License) Label() string {
	switch {
	case l.ID != "":
		if first, _, ok := strings.Cut(l.ID, ". "); ok {
			return first
		}
		return l.ID
	case l.File != "":
		return "custom"
	}
	return ""
}

// maxLicenseSize caps how much of a license file is read.
const maxLicenseSize = 256 << 10

// licenseFiles are the recognised license file names (lower case), in order of
// preference.
var licenseFiles = []string{
	"license", "license.txt", "license.md",
	"licence", "licence.txt", "licence.md",
	"copying", "copying.txt", "copying.md",
}

// IsLicenseFile reports whether name is a recognised license file name.
func IsLicenseFile(name string) bool {
	for _, candidate := range licenseFiles {
		if strings.EqualFold(name, candidate) {
			return true
		}
	}
	return false
}

// LoadDir reads the skill in dir and resolves its license against root.
func LoadDir(dir, root string) (Skill, error) {
	loaded, err := ParseFile(filepath.Join(dir, FileName))
	if err != nil {
		return Skill{}, err
	}
	loaded.Dir = dir
	loaded.resolveLicense(root, licenseFinder{})
	return loaded, nil
}

// resolveLicense determines the license of the skill in s.Dir: the license
// field of its frontmatter, a license file in the skill directory, or one in
// root (the repository the skill was found in).
func (s *Skill) resolveLicense(root string, finder licenseFinder) {
	s.License = finder.detect(s.Dir, root, s.License.ID)
}

// foundLicense is a license file and the license identified in it.
type foundLicense struct {
	file, id string
}

// licenseFinder caches the license file of each directory it looked at, so
// the license of a repository is read once for all of its skills.
type licenseFinder map[string]foundLicense

func (lf licenseFinder) find(dir string) foundLicense {
	if cached, ok := lf[dir]; ok {
		return cached
	}
	found := identifyFile(findLicenseFile(dir))
	lf[dir] = found
	return found
}

func identifyFile(file string) foundLicense {
	found := foundLicense{file: file}
	if file == "" {
		return found
	}
	if data, err := readLimited(file, maxLicenseSize); err == nil {
		found.id = Identify(string(data))
	}
	return found
}

// detect determines a license from the frontmatter license field
// and the license files in dir and root. A field naming a license wins, with
// the first license file that does not contradict it; otherwise the first
// license file found is identified, so fields like "Complete terms in
// LICENSE.txt" resolve to the license of that file.
func (lf licenseFinder) detect(dir, root, field string) License {
	field = strings.TrimSpace(Clean(field))
	if root == "" {
		root = dir
	}
	candidates, named := lf.candidates(dir, root, field)
	if declared, ok := spdxID(field); ok && named == "" && !IsLicenseFile(field) {
		return License{ID: declared, File: declaredLicenseFile(candidates, root, declared)}
	}
	detected := License{ID: field}
	for _, candidate := range candidates {
		if candidate.file == "" {
			continue
		}
		detected.File = relativeLicenseFile(root, candidate.file)
		if candidate.id != "" {
			detected.ID = candidate.id
		}
		break
	}
	return detected
}

// candidates returns the license files that may hold the license of the
// skill in dir, most specific first: the file the license field names, then
// the license files of dir and root. named is the file the field names, or "".
func (lf licenseFinder) candidates(dir, root, field string) (candidates []foundLicense, named string) {
	separateRoot := filepath.Clean(root) != filepath.Clean(dir)
	named = namedFile(dir, field)
	if named == "" && separateRoot {
		named = namedFile(root, field)
	}
	if named != "" {
		candidates = append(candidates, identifyFile(named))
	}
	candidates = append(candidates, lf.find(dir))
	if separateRoot {
		candidates = append(candidates, lf.find(root))
	}
	return candidates, named
}

// declaredLicenseFile returns the first candidate file, relative to root,
// that does not contradict the declared license, or "" when there is none.
func declaredLicenseFile(candidates []foundLicense, root, declared string) string {
	for _, candidate := range candidates {
		// A file with another well-known license is not the declared one.
		if candidate.file != "" && (candidate.id == "" || mentions(declared, candidate.id)) {
			return relativeLicenseFile(root, candidate.file)
		}
	}
	return ""
}

// relativeLicenseFile returns file slash-separated and relative to root, or ""
// when it is not below root.
func relativeLicenseFile(root, file string) string {
	relativePath, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(relativePath) {
		return ""
	}
	return filepath.ToSlash(relativePath)
}

// namedFile returns the file in dir that the license field names, as in
// "license: LICENSE-MIT", or "" when there is none.
func namedFile(dir, field string) string {
	if dir == "" || field == "" || !filepath.IsLocal(field) || strings.ContainsAny(field, `/\ `) {
		return ""
	}
	filePath := filepath.Join(dir, field)
	if fileInfo, err := os.Lstat(filePath); err != nil || !fileInfo.Mode().IsRegular() {
		return ""
	}
	return filePath
}

// mentions reports whether the SPDX expression includes the license
// licenseID, ignoring suffixes such as "-only" and "-or-later".
func mentions(expression, licenseID string) bool {
	for _, term := range strings.Fields(strings.NewReplacer("(", " ", ")", " ").Replace(expression)) {
		if strings.HasPrefix(strings.ToLower(term), strings.ToLower(licenseID)) {
			return true
		}
	}
	return false
}

func findLicenseFile(dir string) string {
	if dir == "" {
		return ""
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, want := range licenseFiles {
		if name := regularFileNamed(entries, want); name != "" {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// regularFileNamed returns the name of the regular file among entries whose
// name is want, ignoring case, or "" when there is none.
func regularFileNamed(entries []os.DirEntry, want string) string {
	for _, entry := range entries {
		// Symlinks in untrusted repositories could point anywhere on disk.
		if entry.Type().IsRegular() && strings.EqualFold(entry.Name(), want) {
			return entry.Name()
		}
	}
	return ""
}

// ReadLicenseText reads a license file and makes it safe to print: control
// characters other than newlines are replaced, as by Clean.
func ReadLicenseText(file string) (string, error) {
	data, err := readLimited(file, maxLicenseSize)
	if err != nil {
		return "", err
	}
	return cleanText(data), nil
}

// cleanText makes text read from an untrusted file safe to print, line by
// line: carriage returns are dropped, tabs expanded and other control
// characters replaced as by Clean.
func cleanText(data []byte) string {
	var cleaned strings.Builder
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.ReplaceAll(strings.TrimRight(line, "\r"), "\t", "    ")
		cleaned.WriteString(strings.TrimRight(Clean(line), " "))
		cleaned.WriteByte('\n')
	}
	return strings.TrimRight(cleaned.String(), "\n") + "\n"
}

// readLimited reads at most limit bytes of file, refusing anything but a
// regular file.
func readLimited(file string, limit int64) ([]byte, error) {
	fileInfo, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if !fileInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	opened, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer opened.Close()
	return io.ReadAll(io.LimitReader(opened, limit))
}

// knownIDs are the SPDX identifiers Identify can recognise, keyed by their
// lower-case form and common aliases.
var knownIDs = map[string]string{}

func init() {
	for _, identifier := range []string{
		"MIT", "Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "ISC", "MPL-2.0",
		"GPL-2.0", "GPL-3.0", "LGPL-2.1", "LGPL-3.0", "AGPL-3.0",
		"GPL-2.0-only", "GPL-2.0-or-later", "GPL-3.0-only", "GPL-3.0-or-later",
		"LGPL-2.1-only", "LGPL-2.1-or-later", "LGPL-3.0-only", "LGPL-3.0-or-later",
		"AGPL-3.0-only", "AGPL-3.0-or-later",
		"Unlicense", "CC0-1.0", "CC-BY-4.0", "CC-BY-SA-4.0", "0BSD",
	} {
		knownIDs[strings.ToLower(identifier)] = identifier
	}
	for alias, identifier := range map[string]string{
		"apache-2": "Apache-2.0", "apache2": "Apache-2.0", "apache-2.0-license": "Apache-2.0",
		"apache-license-2.0": "Apache-2.0", "mit-license": "MIT",
		"gplv2": "GPL-2.0", "gplv3": "GPL-3.0", "agplv3": "AGPL-3.0",
	} {
		knownIDs[alias] = identifier
	}
}

var spdxLike = regexp.MustCompile(`^[A-Za-z0-9.+-]+$`)

// spdxID reports whether field names a license instead of describing one, and
// returns it with known identifiers in their canonical spelling.
func spdxID(field string) (string, bool) {
	if field == "" || len(field) > 64 {
		return "", false
	}
	if known, ok := knownIDs[strings.ToLower(strings.Join(strings.Fields(field), "-"))]; ok {
		return known, true
	}
	// Single identifiers or SPDX expressions such as "MIT OR Apache-2.0":
	// identifiers alternating with operators, starting and ending with an
	// identifier.
	words := strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(field))
	var tokens []string
	termCount := 0 // identifiers and operators, without parentheses
	for _, word := range words {
		if word == "(" || word == ")" {
			tokens = append(tokens, word)
			continue
		}
		operator := strings.ToUpper(word)
		isOperator := isSPDXOperator(operator)
		if termCount%2 == 1 != isOperator {
			return "", false
		}
		termCount++
		switch {
		case isOperator:
			tokens = append(tokens, operator)
		case !spdxLike.MatchString(word):
			return "", false
		default:
			tokens = append(tokens, canonicalID(word))
		}
	}
	if termCount%2 == 0 {
		return "", false
	}
	// Words such as "MIT or later" are not an expression: every operand
	// must look like a license identifier.
	if termCount > 1 && !operandsIDLike(tokens) {
		return "", false
	}
	return strings.NewReplacer("( ", "(", " )", ")").Replace(strings.Join(tokens, " ")), true
}

// operandsIDLike reports whether every token of an SPDX expression that is
// neither a parenthesis nor an operator looks like a license identifier.
func operandsIDLike(tokens []string) bool {
	for _, token := range tokens {
		if token != "(" && token != ")" && !isSPDXOperator(token) && !idLike(token) {
			return false
		}
	}
	return true
}

// isSPDXOperator reports whether token is an upper-case SPDX expression operator.
func isSPDXOperator(token string) bool {
	return token == "OR" || token == "AND" || token == "WITH"
}

func canonicalID(identifier string) string {
	if known, ok := knownIDs[strings.ToLower(identifier)]; ok {
		return known
	}
	return identifier
}

// idLike reports whether identifier looks like an SPDX identifier: a known one, a
// LicenseRef or exception, or a name with a version.
func idLike(identifier string) bool {
	_, known := knownIDs[strings.ToLower(identifier)]
	return known || strings.HasPrefix(identifier, "LicenseRef-") || strings.ContainsAny(identifier, "0123456789")
}

type licenseRule struct {
	id  string
	all []string
	not []string
}

// licenseRules identify license texts by phrases they contain. The first
// phrase locates a license in the text; among rules locating one at the same
// place, the more specific comes first. Texts are compared lower case with
// collapsed whitespace.
var licenseRules = []licenseRule{
	{id: "Unlicense", all: []string{"this is free and unencumbered software released into the public domain"}},
	{id: "Apache-2.0", all: []string{"apache license", "version 2.0"}},
	{id: "MPL-2.0", all: []string{"mozilla public license", "2.0"}},
	{id: "CC0-1.0", all: []string{"cc0 1.0"}},
	{id: "CC-BY-SA-4.0", all: []string{"attribution-sharealike 4.0 international"}},
	{id: "CC-BY-4.0", all: []string{"attribution 4.0 international"}},
	{id: "MIT", all: []string{"permission is hereby granted, free of charge", "the above copyright notice and this permission notice shall be included"}},
	{id: "ISC", all: []string{"permission to use, copy, modify, and", "distribute this software for any purpose with or without fee is hereby granted", "the above copyright notice and this permission notice appear in all copies"}},
	{id: "0BSD", all: []string{"permission to use, copy, modify, and", "distribute this software for any purpose with or without fee is hereby granted"}},
	{id: "BSD-3-Clause", all: []string{"redistribution and use in source and binary forms", "neither the name"}},
	{id: "BSD-2-Clause", all: []string{"redistribution and use in source and binary forms"}, not: []string{"neither the name"}},
}

// Identify returns the SPDX identifier of a license text, or "" when it is
// not one of the well-known licenses.
func Identify(text string) string {
	text = strings.ToLower(strings.Join(strings.Fields(text), " "))
	// The license that starts first is the file's own; later ones are
	// usually notices of bundled third-party code.
	identified, start := identifyGNU(text)
	for _, rule := range licenseRules {
		position := strings.Index(text, rule.all[0])
		if position >= 0 && (identified == "" || position < start) && containsAll(text, rule.all) && !containsAny(text, rule.not) {
			identified, start = rule.id, position
		}
	}
	return identified
}

func containsAll(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if !strings.Contains(text, phrase) {
			return false
		}
	}
	return true
}

func containsAny(text string, phrases []string) bool {
	for _, phrase := range phrases {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

// gnuLicenses are the titles of the GNU licenses and the SPDX identifier of
// each version.
var gnuLicenses = []struct {
	title    string
	versions map[string]string
}{
	{"gnu affero general public license", map[string]string{"3": "AGPL-3.0"}},
	{"gnu lesser general public license", map[string]string{"3": "LGPL-3.0", "2.1": "LGPL-2.1"}},
	{"gnu general public license", map[string]string{"3": "GPL-3.0", "2": "GPL-2.0"}},
}

var gnuVersion = regexp.MustCompile(`version (\d(?:\.\d)?)`)

// identifyGNU identifies a GNU license by the title that comes first, and
// returns where it starts: each of them mentions the others further down, as
// the GPL does the AGPL.
func identifyGNU(text string) (string, int) {
	best, start := -1, len(text)
	for i, license := range gnuLicenses {
		if position := strings.Index(text, license.title); position >= 0 && position < start {
			best, start = i, position
		}
	}
	if best < 0 {
		return "", -1
	}
	// The version follows the title, also in notices such as "the GNU
	// General Public License as published by the Free Software Foundation,
	// either version 3".
	window := text[start:min(len(text), start+160)]
	if match := gnuVersion.FindStringSubmatch(window); match != nil {
		if identified := gnuLicenses[best].versions[match[1]]; identified != "" {
			return identified, start
		}
	}
	return "", -1
}
