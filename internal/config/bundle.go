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
func (s *BundleSkill) UnmarshalYAML(n *yaml.Node) error {
	type plain BundleSkill
	var v struct {
		plain  `yaml:",inline"`
		Source string `yaml:"source"`
	}
	if err := n.Decode(&v); err != nil {
		return err
	}
	*s = BundleSkill(v.plain)
	switch {
	case v.Source == "":
	case s.URL != "":
		return fmt.Errorf("line %d: skill %s has both url and source", n.Line, s.Name)
	default:
		s.URL = v.Source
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

// LinkedError is the error for changing the skills of the linked bundle b.
func LinkedError(b Bundle) error {
	return fmt.Errorf("%w %s comes from %s: change its skills in the bundle file there", ErrBundleLinked, b.Name, source.DisplayName(b.Source))
}

// clone returns a copy of b that shares no slices with it.
func (b Bundle) clone() Bundle {
	b.Skills = slices.Clone(b.Skills)
	b.Extends = slices.Clone(b.Extends)
	b.Exclude = slices.Clone(b.Exclude)
	return b
}

func cloneBundles(bs []Bundle) []Bundle {
	if bs == nil {
		return nil
	}
	out := make([]Bundle, len(bs))
	for i, b := range bs {
		out[i] = b.clone()
	}
	return out
}

// Errors returned by the bundle methods.
var (
	ErrBundleNotFound = errors.New("bundle not found")
	ErrBundleExists   = errors.New("bundle already exists")
	ErrBundleLinked   = errors.New("linked bundle")
)

// checkLinked rejects a linked bundle that also lists skills, parents or
// exclusions.
func checkLinked(b Bundle) error {
	switch {
	case b.Linked() && len(b.Skills) > 0:
		return fmt.Errorf("bundle %s has a source and skills: the skills of a linked bundle come from its bundle file", b.Name)
	case b.Linked() && (len(b.Extends) > 0 || len(b.Exclude) > 0):
		return fmt.Errorf("bundle %s has a source and extends other bundles: what a linked bundle extends comes from its bundle file", b.Name)
	case b.RepoBundle == "":
	case !b.Linked():
		return fmt.Errorf("bundle %s names a bundle of a bundle file but has no source", b.Name)
	default:
		return ValidateBundleName(b.RepoBundle)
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
func SortBundles(bs []Bundle) {
	slices.SortFunc(bs, func(a, b Bundle) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}

// SortBundleSkills sorts the skills of a bundle by name, then by source and path.
func SortBundleSkills(ss []BundleSkill) {
	slices.SortFunc(ss, func(a, b BundleSkill) int {
		return cmp.Or(
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			strings.Compare(strings.ToLower(a.URL), strings.ToLower(b.URL)),
			strings.Compare(a.Path, b.Path),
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
	return slices.IndexFunc(c.bundles, func(b Bundle) bool { return strings.EqualFold(b.Name, name) })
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
	if i := c.bundleIndex(name); i >= 0 {
		return c.bundles[i].clone(), true
	}
	return Bundle{}, false
}

// CreateBundle adds b. It fails with ErrBundleExists when a bundle with the
// same name exists.
func (c *Config) CreateBundle(b Bundle) error {
	b = b.clone()
	if err := cmp.Or(ValidateBundleName(b.Name), checkLinked(b), checkExtends(&b)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bundleIndex(b.Name) >= 0 {
		return fmt.Errorf("%w: %s", ErrBundleExists, b.Name)
	}
	if err := c.checkCycle(b); err != nil {
		return err
	}
	c.bundles = append(c.bundles, b.clone())
	return nil
}

// PutBundle adds b, replacing a bundle with the same name.
func (c *Config) PutBundle(b Bundle) error {
	b = b.clone()
	if err := cmp.Or(ValidateBundleName(b.Name), checkLinked(b), checkExtends(&b)); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.checkCycle(b); err != nil {
		return err
	}
	if i := c.bundleIndex(b.Name); i >= 0 {
		c.bundles[i] = b.clone()
		return nil
	}
	c.bundles = append(c.bundles, b.clone())
	return nil
}

// DeleteBundle removes the bundle named name and reports whether it existed.
func (c *Config) DeleteBundle(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		return false
	}
	c.bundles = slices.Delete(c.bundles, i, i+1)
	if len(c.bundles) == 0 {
		c.bundles = nil
	}
	return true
}

// RenameBundle renames the bundle old to name, also where other bundles
// extend it. Changing only the case of the name is allowed.
func (c *Config) RenameBundle(old, name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(old)
	if i < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, old)
	}
	if j := c.bundleIndex(name); j >= 0 && j != i {
		return fmt.Errorf("%w: %s", ErrBundleExists, name)
	}
	renameRefs(c.bundles, c.bundles[i].Name, name)
	c.bundles[i].Name = name
	return nil
}

// SetBundleDescription changes the description of the bundle named name.
func (c *Config) SetBundleDescription(name, desc string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	c.bundles[i].Description = desc
	return nil
}

// AddToBundle adds s to the bundle named name, creating the bundle when it
// does not exist. A skill with the same URL and path is replaced, so its ref
// and version can be changed. Linked bundles cannot be changed.
func (c *Config) AddToBundle(name string, s BundleSkill) (BundleChange, error) {
	if err := ValidateBundleName(name); err != nil {
		return BundleUnchanged, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		c.bundles = append(c.bundles, Bundle{Name: name})
		i = len(c.bundles) - 1
	}
	b := &c.bundles[i]
	if b.Linked() {
		return BundleUnchanged, LinkedError(*b)
	}
	j := slices.IndexFunc(b.Skills, func(x BundleSkill) bool { return x.Is(s.URL, s.Path) })
	switch {
	case j < 0:
		b.Skills = append(b.Skills, s)
		return BundleAdded, nil
	case b.Skills[j] == s:
		return BundleUnchanged, nil
	}
	b.Skills[j] = s
	return BundleUpdated, nil
}

// RemoveFromBundle removes the skill at path in the source url from the
// bundle named name and reports whether it was there.
func (c *Config) RemoveFromBundle(name, url, path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		return false
	}
	b := &c.bundles[i]
	n := len(b.Skills)
	b.Skills = slices.DeleteFunc(b.Skills, func(x BundleSkill) bool { return x.Is(url, path) })
	return len(b.Skills) != n
}

// MarshalBundle encodes b as a YAML document, the format ParseBundle reads.
// A linked bundle is written with its source instead of skills.
func MarshalBundle(b Bundle) ([]byte, error) {
	if b.Linked() {
		b.Skills = nil
		return marshal(b)
	}
	// Unlike in the config file, an empty list of skills is written.
	type exported struct {
		Name        string          `yaml:"name"`
		Description string          `yaml:"description,omitempty"`
		Extends     []BundleRef     `yaml:"extends,omitempty"`
		Exclude     []BundleExclude `yaml:"exclude,omitempty"`
		Skills      []BundleSkill   `yaml:"skills"`
	}
	skills := slices.Clone(b.Skills)
	if skills == nil {
		skills = []BundleSkill{}
	}
	return marshal(exported{Name: b.Name, Description: b.Description, Extends: b.Extends, Exclude: b.Exclude, Skills: skills})
}

// ParseBundle decodes and checks a bundle exported with MarshalBundle.
func ParseBundle(data []byte) (Bundle, error) {
	var b Bundle
	if err := yaml.Unmarshal(data, &b); err != nil {
		return Bundle{}, fmt.Errorf("parse bundle: %w", err)
	}
	if b.Name == "" {
		return Bundle{}, errors.New("parse bundle: no name")
	}
	if err := cmp.Or(ValidateBundleName(b.Name), checkLinked(b), checkExtends(&b)); err != nil {
		return Bundle{}, err
	}
	for i, r := range b.Extends {
		if r.Local() {
			continue
		}
		src, err := source.Normalize(r.Source)
		if err != nil {
			return Bundle{}, fmt.Errorf("parse bundle: parent %s: %w", r, err)
		}
		b.Extends[i].Source = src
	}
	for i, e := range b.Exclude {
		if e.URL == "" {
			continue
		}
		src, err := source.Normalize(e.URL)
		if err != nil {
			return Bundle{}, fmt.Errorf("parse bundle: exclusion %s: %w", e, err)
		}
		b.Exclude[i].URL = src
	}
	if b.Linked() {
		src, err := source.Normalize(b.Source)
		if err != nil {
			return Bundle{}, fmt.Errorf("parse bundle: %w", err)
		}
		b.Source = src
		return b, nil
	}
	skills, err := checkBundleSkills(b.Skills, false)
	if err != nil {
		return Bundle{}, fmt.Errorf("parse bundle: %w", err)
	}
	b.Skills = skills
	return b, nil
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
	i := slices.IndexFunc(f.Bundles, func(b Bundle) bool { return strings.EqualFold(b.Name, name) })
	if i < 0 {
		return Bundle{}, false
	}
	return f.Bundles[i], true
}

// Names returns the names of the bundles of f.
func (f BundleFile) Names() []string {
	names := make([]string, len(f.Bundles))
	for i, b := range f.Bundles {
		names[i] = b.Name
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
	var f struct {
		Bundle  `yaml:",inline"`
		Bundles []Bundle `yaml:"bundles"`
	}
	if err := yaml.Unmarshal(data, &f); err != nil {
		return BundleFile{}, err
	}
	if f.Bundles == nil {
		named := f.Name != ""
		b, err := checkFileBundle(f.Bundle, named)
		if err != nil {
			return BundleFile{}, err
		}
		if !named {
			// Only a name written in the file is checked: the name a bundle
			// is saved or installed under can still be chosen.
			b.Name = BundleNameFrom(repoName)
		}
		out := BundleFile{Bundles: []Bundle{b}}
		return out, checkFileExtends(out)
	}
	top := f.Bundle
	if top.Name != "" || top.Description != "" || top.Skills != nil || top.Linked() || top.Ref != "" || top.RepoBundle != "" || top.Extends != nil || top.Exclude != nil {
		return BundleFile{}, errors.New("a bundle file lists either the skills of one bundle or several bundles, not both: move the other fields into its bundles")
	}
	if len(f.Bundles) == 0 {
		return BundleFile{}, errors.New("the bundles list is empty: add a bundle, or list the skills of a single one")
	}
	out := BundleFile{Multi: true}
	for i, b := range f.Bundles {
		if b.Name == "" {
			return BundleFile{}, fmt.Errorf("bundle %d has no name", i+1)
		}
		checked, err := checkFileBundle(b, true)
		if err != nil {
			return BundleFile{}, fmt.Errorf("bundle %s: %w", b.Name, err)
		}
		if _, dup := out.Find(b.Name); dup {
			return BundleFile{}, fmt.Errorf("bundle %s is defined twice", b.Name)
		}
		out.Bundles = append(out.Bundles, checked)
	}
	return out, checkFileExtends(out)
}

// checkFileBundle checks a bundle of a bundle file, and its name if named.
func checkFileBundle(b Bundle, named bool) (Bundle, error) {
	if b.Linked() || b.Ref != "" || b.RepoBundle != "" {
		return Bundle{}, errors.New("a bundle file cannot link to a source of its own: list the skills of its bundles")
	}
	if named {
		if err := ValidateBundleName(b.Name); err != nil {
			return Bundle{}, err
		}
	}
	b = b.clone()
	if err := checkExtends(&b); err != nil {
		return Bundle{}, err
	}
	skills, err := checkBundleSkills(b.Skills, true)
	if err != nil {
		return Bundle{}, err
	}
	b.Skills = skills
	return b, nil
}

var notInBundleName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// BundleNameFrom makes a valid bundle name of s, such as the name of a
// repository: characters a name cannot have become "-", and characters it
// cannot start or end with are dropped. It returns "bundle" if nothing is
// left.
func BundleNameFrom(s string) string {
	s = notInBundleName.ReplaceAllString(s, "-")
	s = strings.TrimLeft(s, "._-")
	s = strings.TrimRight(s, "-")
	if s == "" {
		return "bundle"
	}
	return s
}

// checkBundleSkills normalises the paths of skills and checks that each has
// a name and, unless local is set, a url, and that none is listed twice.
func checkBundleSkills(in []BundleSkill, local bool) ([]BundleSkill, error) {
	var skills []BundleSkill
	for i, s := range in {
		s.Path = strings.Trim(s.Path, "/")
		if s.Path == "" {
			s.Path = "."
		}
		switch {
		case s.URL == "" && !local:
			return nil, fmt.Errorf("skill %d (%s) has no url", i+1, s.Name)
		case s.URL == "" && s.Ref != "":
			return nil, fmt.Errorf("skill %d (%s) has a ref but no url: skills of the bundle repository come from the bundle's own ref", i+1, s.Name)
		case s.Name == "":
			return nil, fmt.Errorf("skill %d has no name", i+1)
		case slices.ContainsFunc(skills, func(x BundleSkill) bool { return x.Is(s.URL, s.Path) }):
			return nil, fmt.Errorf("%s at %s is listed twice", s.Name, s.Path)
		}
		skills = append(skills, s)
	}
	return skills, nil
}
