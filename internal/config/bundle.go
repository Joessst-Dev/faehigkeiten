package config

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// BundleSkill is a skill of a bundle, identified by its source URL and its
// path in the source.
type BundleSkill struct {
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
	Ref  string `yaml:"ref,omitempty"`
	Path string `yaml:"path"`
	// Version is the version to install pinned; empty installs the newest
	// version of Ref.
	Version string `yaml:"version,omitempty"`
}

// UnmarshalYAML reads a bundle skill, accepting "source" (as in lockfiles)
// in place of "url".
func (s *BundleSkill) UnmarshalYAML(node *yaml.Node) error {
	type plain BundleSkill
	var decoded struct {
		plain  `yaml:",inline"`
		Source string `yaml:"source"`
	}
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*s = BundleSkill(decoded.plain)
	switch {
	case decoded.Source == "":
	case s.URL != "":
		return fmt.Errorf("line %d: skill %s has both url and source", node.Line, s.Name)
	default:
		s.URL = decoded.Source
	}
	return nil
}

// Is reports whether s is the skill at path in the source url. URLs are
// compared ignoring case, since GitHub owner and repository names are.
func (s BundleSkill) Is(url, path string) bool {
	return strings.EqualFold(s.URL, url) && s.Path == path
}

// Bundle is a named collection of skills from any number of sources,
// installed together.
type Bundle struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description,omitempty"`
	// Source and Ref link the bundle to a bundle repository: its skills are
	// read from the bundle file (see BundleFileNames) of the branch or tag
	// Ref of Source whenever the bundle is loaded, and Skills is empty.
	Source string `yaml:"source,omitempty"`
	Ref    string `yaml:"ref,omitempty"`
	// RepoBundle names the bundle of the bundle file that a linked bundle
	// uses, when the file lists several (see BundleFile.Multi).
	RepoBundle string `yaml:"bundle,omitempty"`
	// Extends are the bundles whose skills b inherits, merged in order; its
	// own skills replace inherited ones with the same source and path.
	Extends []BundleRef `yaml:"extends,omitempty"`
	// Exclude drops inherited skills.
	Exclude []BundleExclude `yaml:"exclude,omitempty"`
	Skills  []BundleSkill   `yaml:"skills,omitempty"`
}

// BundleFileNames are the names of the file that defines the bundles of a
// bundle repository, in its root directory.
var BundleFileNames = []string{".bundle.yaml", ".bundle.yml", ".bundle.json"}

// Linked reports whether b comes from a bundle repository.
func (b Bundle) Linked() bool { return b.Source != "" }

// LinkedError is the error for changing the skills of the linked bundle.
func LinkedError(bundle Bundle) error {
	return fmt.Errorf("%w %s comes from %s: change its skills in the bundle file there", ErrBundleLinked, bundle.Name, source.DisplayName(bundle.Source))
}

// clone returns a copy of b that shares no slices with it.
func (b Bundle) clone() Bundle {
	b.Skills = slices.Clone(b.Skills)
	b.Extends = slices.Clone(b.Extends)
	b.Exclude = slices.Clone(b.Exclude)
	return b
}

func cloneBundles(bundles []Bundle) []Bundle {
	if bundles == nil {
		return nil
	}
	clones := make([]Bundle, len(bundles))
	for i, bundle := range bundles {
		clones[i] = bundle.clone()
	}
	return clones
}

// Errors returned by the bundle methods.
var (
	ErrBundleNotFound = errors.New("bundle not found")
	ErrBundleExists   = errors.New("bundle already exists")
	ErrBundleLinked   = errors.New("linked bundle")
)

// checkLinked rejects a linked bundle that also lists skills, parents or
// exclusions.
func checkLinked(bundle Bundle) error {
	switch {
	case bundle.Linked() && len(bundle.Skills) > 0:
		return fmt.Errorf("bundle %s has a source and skills: the skills of a linked bundle come from its bundle file", bundle.Name)
	case bundle.Linked() && (len(bundle.Extends) > 0 || len(bundle.Exclude) > 0):
		return fmt.Errorf("bundle %s has a source and extends other bundles: what a linked bundle extends comes from its bundle file", bundle.Name)
	case bundle.RepoBundle == "":
	case !bundle.Linked():
		return fmt.Errorf("bundle %s names a bundle of a bundle file but has no source", bundle.Name)
	default:
		return ValidateBundleName(bundle.RepoBundle)
	}
	return nil
}

var bundleName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// ValidateBundleName checks that name can be used as a bundle name: it is
// written to lockfiles and given as a command line argument.
func ValidateBundleName(name string) error {
	if !bundleName.MatchString(name) {
		return fmt.Errorf("invalid bundle name %q: use letters, digits, '.', '_' and '-', starting with a letter or digit", name)
	}
	return nil
}

// SortBundles sorts bundles by name.
func SortBundles(bundles []Bundle) {
	slices.SortFunc(bundles, func(first, second Bundle) int {
		return strings.Compare(strings.ToLower(first.Name), strings.ToLower(second.Name))
	})
}

// SortBundleSkills sorts the skills of a bundle by name, then by source and path.
func SortBundleSkills(skills []BundleSkill) {
	slices.SortFunc(skills, func(first, second BundleSkill) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(first.Name), strings.ToLower(second.Name)),
			strings.Compare(strings.ToLower(first.URL), strings.ToLower(second.URL)),
			strings.Compare(first.Path, second.Path),
		)
	})
}

// BundleChange is what AddToBundle did with a skill.
type BundleChange int

const (
	// BundleUnchanged means the skill was in the bundle already, as given.
	BundleUnchanged BundleChange = iota
	// BundleAdded means the skill was added.
	BundleAdded
	// BundleUpdated means the skill was in the bundle with another ref or version.
	BundleUpdated
)

// bundleIndex returns the index of the bundle named name, ignoring case, or -1.
// The caller holds c.mu.
func (c *Config) bundleIndex(name string) int {
	return slices.IndexFunc(c.bundles, func(bundle Bundle) bool { return strings.EqualFold(bundle.Name, name) })
}

// BundleList returns a copy of the user's bundles.
func (c *Config) BundleList() []Bundle {
	c.mu.Lock()
	defer c.mu.Unlock()
	return cloneBundles(c.bundles)
}

// Bundle returns the bundle named name, ignoring case.
func (c *Config) Bundle(name string) (Bundle, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if index := c.bundleIndex(name); index >= 0 {
		return c.bundles[index].clone(), true
	}
	return Bundle{}, false
}

// CreateBundle adds bundle. It fails with ErrBundleExists when a bundle with
// the same name exists.
func (c *Config) CreateBundle(bundle Bundle) error {
	bundle = bundle.clone()
	if err := cmp.Or(ValidateBundleName(bundle.Name), checkLinked(bundle), checkExtends(&bundle)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bundleIndex(bundle.Name) >= 0 {
		return fmt.Errorf("%w: %s", ErrBundleExists, bundle.Name)
	}
	if err := c.checkCycle(bundle); err != nil {
		return err
	}
	c.bundles = append(c.bundles, bundle.clone())
	return nil
}

// PutBundle adds bundle, replacing a bundle with the same name.
func (c *Config) PutBundle(bundle Bundle) error {
	bundle = bundle.clone()
	if err := cmp.Or(ValidateBundleName(bundle.Name), checkLinked(bundle), checkExtends(&bundle)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkCycle(bundle); err != nil {
		return err
	}
	if index := c.bundleIndex(bundle.Name); index >= 0 {
		c.bundles[index] = bundle.clone()
		return nil
	}
	c.bundles = append(c.bundles, bundle.clone())
	return nil
}

// DeleteBundle removes the bundle named name and reports whether it existed.
func (c *Config) DeleteBundle(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		return false
	}
	c.bundles = slices.Delete(c.bundles, index, index+1)
	if len(c.bundles) == 0 {
		c.bundles = nil
	}
	return true
}

// RenameBundle renames the bundle oldName to name, also where other bundles
// extend it. Changing only the case of the name is allowed.
func (c *Config) RenameBundle(oldName, name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(oldName)
	if index < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, oldName)
	}
	if existing := c.bundleIndex(name); existing >= 0 && existing != index {
		return fmt.Errorf("%w: %s", ErrBundleExists, name)
	}
	renameRefs(c.bundles, c.bundles[index].Name, name)
	c.bundles[index].Name = name
	return nil
}

// SetBundleDescription changes the description of the bundle named name.
func (c *Config) SetBundleDescription(name, description string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	c.bundles[index].Description = description
	return nil
}

// AddToBundle adds skill to the bundle named name, creating the bundle when it
// does not exist. A skill with the same URL and path is replaced, so its ref
// and version can be changed. Linked bundles cannot be changed.
func (c *Config) AddToBundle(name string, skill BundleSkill) (BundleChange, error) {
	if err := ValidateBundleName(name); err != nil {
		return BundleUnchanged, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		c.bundles = append(c.bundles, Bundle{Name: name})
		index = len(c.bundles) - 1
	}
	bundle := &c.bundles[index]
	if bundle.Linked() {
		return BundleUnchanged, LinkedError(*bundle)
	}
	skillIndex := slices.IndexFunc(bundle.Skills, func(existing BundleSkill) bool { return existing.Is(skill.URL, skill.Path) })
	switch {
	case skillIndex < 0:
		bundle.Skills = append(bundle.Skills, skill)
		return BundleAdded, nil
	case bundle.Skills[skillIndex] == skill:
		return BundleUnchanged, nil
	}
	bundle.Skills[skillIndex] = skill
	return BundleUpdated, nil
}

// RemoveFromBundle removes the skill at path in the source url from the
// bundle named name and reports whether it was there.
func (c *Config) RemoveFromBundle(name, url, path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		return false
	}
	bundle := &c.bundles[index]
	countBefore := len(bundle.Skills)
	bundle.Skills = slices.DeleteFunc(bundle.Skills, func(skill BundleSkill) bool { return skill.Is(url, path) })
	return len(bundle.Skills) != countBefore
}

// MarshalBundle encodes bundle as a YAML document, the format ParseBundle
// reads. A linked bundle is written with its source instead of skills.
func MarshalBundle(bundle Bundle) ([]byte, error) {
	if bundle.Linked() {
		bundle.Skills = nil
		return marshal(bundle)
	}
	// Unlike in the config file, an empty list of skills is written.
	type exported struct {
		Name        string          `yaml:"name"`
		Description string          `yaml:"description,omitempty"`
		Extends     []BundleRef     `yaml:"extends,omitempty"`
		Exclude     []BundleExclude `yaml:"exclude,omitempty"`
		Skills      []BundleSkill   `yaml:"skills"`
	}
	skills := slices.Clone(bundle.Skills)
	if skills == nil {
		skills = []BundleSkill{}
	}
	return marshal(exported{Name: bundle.Name, Description: bundle.Description, Extends: bundle.Extends, Exclude: bundle.Exclude, Skills: skills})
}

// ParseBundle decodes and checks a bundle exported with MarshalBundle.
func ParseBundle(data []byte) (Bundle, error) {
	var bundle Bundle
	if err := yaml.Unmarshal(data, &bundle); err != nil {
		return Bundle{}, fmt.Errorf("parse bundle: %w", err)
	}
	if bundle.Name == "" {
		return Bundle{}, errors.New("parse bundle: no name")
	}
	if err := cmp.Or(ValidateBundleName(bundle.Name), checkLinked(bundle), checkExtends(&bundle)); err != nil {
		return Bundle{}, err
	}
	if err := normalizeParsedSources(&bundle); err != nil {
		return Bundle{}, err
	}
	if bundle.Linked() {
		return bundle, nil
	}
	skills, err := checkBundleSkills(bundle.Skills, false)
	if err != nil {
		return Bundle{}, fmt.Errorf("parse bundle: %w", err)
	}
	bundle.Skills = skills
	return bundle, nil
}

// normalizeParsedSources normalises the sources of the parents, exclusions
// and, for a linked bundle, the link of a parsed bundle.
func normalizeParsedSources(bundle *Bundle) error {
	for i, parent := range bundle.Extends {
		if parent.Local() {
			continue
		}
		normalized, err := source.Normalize(parent.Source)
		if err != nil {
			return fmt.Errorf("parse bundle: parent %s: %w", parent, err)
		}
		bundle.Extends[i].Source = normalized
	}
	for i, exclusion := range bundle.Exclude {
		if exclusion.URL == "" {
			continue
		}
		normalized, err := source.Normalize(exclusion.URL)
		if err != nil {
			return fmt.Errorf("parse bundle: exclusion %s: %w", exclusion, err)
		}
		bundle.Exclude[i].URL = normalized
	}
	if !bundle.Linked() {
		return nil
	}
	normalized, err := source.Normalize(bundle.Source)
	if err != nil {
		return fmt.Errorf("parse bundle: %w", err)
	}
	bundle.Source = normalized
	return nil
}

// BundleFile is the content of the bundle file of a bundle repository.
type BundleFile struct {
	// Bundles are the bundles the file defines, in its order.
	Bundles []Bundle
	// Multi records that the file has a list of bundles rather than the
	// skills of a single one, so a bundle linked to it names the one it uses.
	Multi bool
}

// Find returns the bundle of f named name, ignoring case.
func (f BundleFile) Find(name string) (Bundle, bool) {
	index := slices.IndexFunc(f.Bundles, func(bundle Bundle) bool { return strings.EqualFold(bundle.Name, name) })
	if index < 0 {
		return Bundle{}, false
	}
	return f.Bundles[index], true
}

// Names returns the names of the bundles of f.
func (f BundleFile) Names() []string {
	names := make([]string, len(f.Bundles))
	for i, bundle := range f.Bundles {
		names[i] = bundle.Name
	}
	return names
}

// ParseBundleFile decodes and checks the bundle file of a bundle repository
// (see BundleFileNames; JSON is read as YAML). It defines one bundle, with
// the fields of an exported one, or several in a list under "bundles". The
// name of a single bundle is optional: without one it is named after
// repoName, made a valid bundle name (see BundleNameFrom). Skills without a
// url are skills of the bundle repository itself and come from the same
// checkout, so they have no ref; the caller resolves them and the other urls.
func ParseBundleFile(data []byte, repoName string) (BundleFile, error) {
	var content struct {
		Bundle  `yaml:",inline"`
		Bundles []Bundle `yaml:"bundles"`
	}
	if err := yaml.Unmarshal(data, &content); err != nil {
		return BundleFile{}, err
	}
	if content.Bundles == nil {
		return parseSingleBundleFile(content.Bundle, repoName)
	}
	top := content.Bundle
	if top.Name != "" || top.Description != "" || top.Skills != nil || top.Linked() || top.Ref != "" || top.RepoBundle != "" || top.Extends != nil || top.Exclude != nil {
		return BundleFile{}, errors.New("a bundle file lists either the skills of one bundle or several bundles, not both: move the other fields into its bundles")
	}
	if len(content.Bundles) == 0 {
		return BundleFile{}, errors.New("the bundles list is empty: add a bundle, or list the skills of a single one")
	}
	file := BundleFile{Multi: true}
	for i, bundle := range content.Bundles {
		if bundle.Name == "" {
			return BundleFile{}, fmt.Errorf("bundle %d has no name", i+1)
		}
		checked, err := checkFileBundle(bundle, true)
		if err != nil {
			return BundleFile{}, fmt.Errorf("bundle %s: %w", bundle.Name, err)
		}
		if _, duplicate := file.Find(bundle.Name); duplicate {
			return BundleFile{}, fmt.Errorf("bundle %s is defined twice", bundle.Name)
		}
		file.Bundles = append(file.Bundles, checked)
	}
	return file, checkFileExtends(file)
}

// parseSingleBundleFile checks the one bundle of a bundle file without a list
// of bundles, naming it after repoName when the file gives no name.
func parseSingleBundleFile(bundle Bundle, repoName string) (BundleFile, error) {
	named := bundle.Name != ""
	checked, err := checkFileBundle(bundle, named)
	if err != nil {
		return BundleFile{}, err
	}
	if !named {
		// Only a name written in the file is checked: the name a bundle
		// is saved or installed under can still be chosen.
		checked.Name = BundleNameFrom(repoName)
	}
	file := BundleFile{Bundles: []Bundle{checked}}
	return file, checkFileExtends(file)
}

// checkFileBundle checks a bundle of a bundle file, and its name if named.
func checkFileBundle(bundle Bundle, named bool) (Bundle, error) {
	if bundle.Linked() || bundle.Ref != "" || bundle.RepoBundle != "" {
		return Bundle{}, errors.New("a bundle file cannot link to a source of its own: list the skills of its bundles")
	}
	if named {
		if err := ValidateBundleName(bundle.Name); err != nil {
			return Bundle{}, err
		}
	}
	bundle = bundle.clone()
	if err := checkExtends(&bundle); err != nil {
		return Bundle{}, err
	}
	skills, err := checkBundleSkills(bundle.Skills, true)
	if err != nil {
		return Bundle{}, err
	}
	bundle.Skills = skills
	return bundle, nil
}

var notInBundleName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// BundleNameFrom makes a valid bundle name of text, such as the name of a
// repository: characters a name cannot have become "-", and characters it
// cannot start or end with are dropped. It returns "bundle" if nothing is
// left.
func BundleNameFrom(text string) string {
	name := notInBundleName.ReplaceAllString(text, "-")
	name = strings.TrimLeft(name, "._-")
	name = strings.TrimRight(name, "-")
	if name == "" {
		return "bundle"
	}
	return name
}

// checkBundleSkills normalises the paths of skills and checks that each has
// a name and, unless local is set, a url, and that none is listed twice.
func checkBundleSkills(listed []BundleSkill, local bool) ([]BundleSkill, error) {
	var skills []BundleSkill
	for i, skill := range listed {
		skill.Path = strings.Trim(skill.Path, "/")
		if skill.Path == "" {
			skill.Path = "."
		}
		switch {
		case skill.URL == "" && !local:
			return nil, fmt.Errorf("skill %d (%s) has no url", i+1, skill.Name)
		case skill.URL == "" && skill.Ref != "":
			return nil, fmt.Errorf("skill %d (%s) has a ref but no url: skills of the bundle repository come from the bundle's own ref", i+1, skill.Name)
		case skill.Name == "":
			return nil, fmt.Errorf("skill %d has no name", i+1)
		case slices.ContainsFunc(skills, func(checked BundleSkill) bool { return checked.Is(skill.URL, skill.Path) }):
			return nil, fmt.Errorf("%s at %s is listed twice", skill.Name, skill.Path)
		}
		skills = append(skills, skill)
	}
	return skills, nil
}
