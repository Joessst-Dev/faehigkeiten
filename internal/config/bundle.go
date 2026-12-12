package config

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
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

// Is reports whether s is the skill at path in the source url. URLs are
// compared ignoring case, since GitHub owner and repository names are.
func (s BundleSkill) Is(url, path string) bool {
	return strings.EqualFold(s.URL, url) && s.Path == path
}

// Bundle is a named collection of skills from any number of sources,
// installed together.
type Bundle struct {
	Name        string        `yaml:"name"`
	Description string        `yaml:"description,omitempty"`
	Skills      []BundleSkill `yaml:"skills"`
}

// clone returns a copy of b that shares no slices with it.
func (b Bundle) clone() Bundle {
	b.Skills = slices.Clone(b.Skills)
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
)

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
	if err := ValidateBundleName(b.Name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.bundleIndex(b.Name) >= 0 {
		return fmt.Errorf("%w: %s", ErrBundleExists, b.Name)
	}
	c.bundles = append(c.bundles, b.clone())
	return nil
}

// PutBundle adds b, replacing a bundle with the same name.
func (c *Config) PutBundle(b Bundle) error {
	if err := ValidateBundleName(b.Name); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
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

// RenameBundle renames the bundle old to name. Changing only the case of the
// name is allowed.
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
// and version can be changed.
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
func MarshalBundle(b Bundle) ([]byte, error) {
	b = b.clone()
	if b.Skills == nil {
		b.Skills = []BundleSkill{}
	}
	return marshal(b)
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
	if err := ValidateBundleName(b.Name); err != nil {
		return Bundle{}, err
	}
	var skills []BundleSkill
	for i, s := range b.Skills {
		s.Path = strings.Trim(s.Path, "/")
		if s.Path == "" {
			s.Path = "."
		}
		switch {
		case s.URL == "":
			return Bundle{}, fmt.Errorf("parse bundle: skill %d (%s) has no url", i+1, s.Name)
		case s.Name == "":
			return Bundle{}, fmt.Errorf("parse bundle: skill %d has no name", i+1)
		case slices.ContainsFunc(skills, func(x BundleSkill) bool { return x.Is(s.URL, s.Path) }):
			return Bundle{}, fmt.Errorf("parse bundle: %s at %s is listed twice", s.Name, s.Path)
		}
		skills = append(skills, s)
	}
	b.Skills = skills
	return b, nil
}
