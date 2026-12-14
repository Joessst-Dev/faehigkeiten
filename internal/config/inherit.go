package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// BundleRef names a bundle another bundle extends: a saved bundle (in a bundle
// file, a bundle of the same file) by its name alone, or a bundle of a bundle
// repository by its source, the branch or tag Ref, and the name of one of its
// bundles when its bundle file defines several.
type BundleRef struct {
	Source string `yaml:"source,omitempty"`
	Ref    string `yaml:"ref,omitempty"`
	Bundle string `yaml:"bundle,omitempty"`
}

// ParseBundleRef reads a bundle ref as it is written in short form: a bundle
// name, or a source with an optional #bundle. The source is not normalized.
func ParseBundleRef(s string) (BundleRef, error) {
	s = strings.TrimSpace(s)
	switch {
	case s == "":
		return BundleRef{}, errors.New("empty bundle reference")
	case ValidateBundleName(s) == nil:
		return BundleRef{Bundle: s}, nil
	}
	if i := strings.LastIndex(s, "#"); i > 0 && ValidateBundleName(s[i+1:]) == nil {
		return BundleRef{Source: s[:i], Bundle: s[i+1:]}, nil
	}
	return BundleRef{Source: s}, nil
}

// Local reports whether r names a saved bundle, or a bundle of the same bundle
// file, rather than a bundle of a bundle repository.
func (r BundleRef) Local() bool { return r.Source == "" }

// String describes r as owner/repo@ref#bundle, or as the bundle name.
func (r BundleRef) String() string {
	if r.Local() {
		return r.Bundle
	}
	s := source.DisplayName(r.Source)
	if r.Ref != "" {
		s += "@" + r.Ref
	}
	if r.Bundle != "" {
		s += "#" + r.Bundle
	}
	return s
}

// key identifies r, ignoring case where names and sources do.
func (r BundleRef) key() string {
	return strings.ToLower(r.Source) + "\x00" + r.Ref + "\x00" + strings.ToLower(r.Bundle)
}

// Same reports whether r and o name the same bundle.
func (r BundleRef) Same(o BundleRef) bool { return r.key() == o.key() }

// UnmarshalYAML reads the short form (see ParseBundleRef) or a mapping.
func (r *BundleRef) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		ref, err := ParseBundleRef(n.Value)
		if err != nil {
			return fmt.Errorf("line %d: %w", n.Line, err)
		}
		*r = ref
		return nil
	}
	type plain BundleRef
	return n.Decode((*plain)(r))
}

// MarshalYAML writes the short form when it reads back the same.
func (r BundleRef) MarshalYAML() (any, error) {
	if s := r.short(); s != "" {
		return s, nil
	}
	type plain BundleRef
	return plain(r), nil
}

// short returns r in short form, or "" if it has none.
func (r BundleRef) short() string {
	if r.Ref != "" || strings.Contains(r.Source, "#") {
		return ""
	}
	s := r.Source
	if r.Bundle != "" {
		if s != "" {
			s += "#"
		}
		s += r.Bundle
	}
	if got, err := ParseBundleRef(s); err != nil || got != r {
		return ""
	}
	return s
}

// BundleExclude drops inherited skills from a bundle: those with its name, and
// its source and path where they are set.
type BundleExclude struct {
	Name string `yaml:"name,omitempty"`
	URL  string `yaml:"url,omitempty"`
	Path string `yaml:"path,omitempty"`
}

// UnmarshalYAML reads a skill name, or a mapping that may name the source as
// "source" in place of "url".
func (e *BundleExclude) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*e = BundleExclude{Name: n.Value}
		return nil
	}
	type plain BundleExclude
	var v struct {
		plain  `yaml:",inline"`
		Source string `yaml:"source"`
	}
	if err := n.Decode(&v); err != nil {
		return err
	}
	*e = BundleExclude(v.plain)
	switch {
	case v.Source == "":
	case e.URL != "":
		return fmt.Errorf("line %d: excluded skill %s has both url and source", n.Line, e.Name)
	default:
		e.URL = v.Source
	}
	return nil
}

// MarshalYAML writes an exclusion by name alone as the name.
func (e BundleExclude) MarshalYAML() (any, error) {
	if e.URL == "" && e.Path == "" {
		return e.Name, nil
	}
	type plain BundleExclude
	return plain(e), nil
}

// Matches reports whether s is excluded by e.
func (e BundleExclude) Matches(s BundleSkill) bool {
	return (e.Name == "" || strings.EqualFold(e.Name, s.Name)) &&
		(e.URL == "" || strings.EqualFold(e.URL, s.URL)) &&
		(e.Path == "" || cleanSkillPath(e.Path) == s.Path)
}

// String describes e for messages.
func (e BundleExclude) String() string {
	s := e.Name
	if e.Path != "" {
		if s != "" {
			s += " "
		}
		s += "at " + cleanSkillPath(e.Path)
	}
	if e.URL != "" {
		s += " from " + source.DisplayName(e.URL)
	}
	return s
}

// ExcludeFor returns an exclusion of the skill s: by its name, and by its
// source and path too when the bundle has other skills of that name.
func ExcludeFor(s BundleSkill, all []BundleSkill) BundleExclude {
	n := 0
	for _, x := range all {
		if strings.EqualFold(x.Name, s.Name) {
			n++
		}
	}
	if n > 1 {
		return BundleExclude{Name: s.Name, URL: s.URL, Path: s.Path}
	}
	return BundleExclude{Name: s.Name}
}

// Inherits reports whether b extends other bundles.
func (b Bundle) Inherits() bool { return len(b.Extends) > 0 }

// ErrBundleCycle reports bundles that extend each other.
var ErrBundleCycle = errors.New("bundles extend each other")

// CycleError reports that the bundles of chain, whose last one is also its
// first, extend each other.
func CycleError(chain []string) error {
	return fmt.Errorf("%w: %s", ErrBundleCycle, strings.Join(chain, " → "))
}

// checkExtends checks the parents and exclusions of b, and normalizes the
// paths of its exclusions.
func checkExtends(b *Bundle) error {
	for i, r := range b.Extends {
		switch {
		case r.Bundle == "" && r.Source == "":
			return fmt.Errorf("bundle %s: parent %d names no bundle", b.Name, i+1)
		case r.Local() && r.Ref != "":
			return fmt.Errorf("bundle %s: parent %s has a ref but no source", b.Name, r)
		case r.Local() && strings.EqualFold(r.Bundle, b.Name):
			return fmt.Errorf("bundle %s cannot extend itself", b.Name)
		case slices.ContainsFunc(b.Extends[:i], r.Same):
			return fmt.Errorf("bundle %s extends %s twice", b.Name, r)
		}
		if r.Bundle != "" {
			if err := ValidateBundleName(r.Bundle); err != nil {
				return fmt.Errorf("bundle %s: parent %s: %w", b.Name, r, err)
			}
		}
	}
	for i := range b.Exclude {
		e := &b.Exclude[i]
		if e.Path != "" {
			e.Path = cleanSkillPath(e.Path)
		}
		switch {
		case e.Name == "" && e.Path == "":
			return fmt.Errorf("bundle %s: excluded skill %d has neither a name nor a path", b.Name, i+1)
		case slices.Contains(b.Exclude[:i], *e):
			return fmt.Errorf("bundle %s excludes %s twice", b.Name, e)
		}
	}
	return nil
}

// findCycle follows the local parents of the bundle named start through the
// bundles find returns, and returns the chain of names back to a bundle it
// already passed, or nil. Parents that are not found end a branch.
func findCycle(start string, find func(name string) (Bundle, bool)) []string {
	var walk func(chain []string) []string
	walk = func(chain []string) []string {
		b, ok := find(chain[len(chain)-1])
		if !ok {
			return nil
		}
		for _, r := range b.Extends {
			if !r.Local() {
				continue
			}
			p, ok := find(r.Bundle)
			if !ok {
				continue
			}
			next := append(slices.Clone(chain), p.Name)
			if slices.ContainsFunc(chain, func(n string) bool { return strings.EqualFold(n, p.Name) }) {
				return next[slices.IndexFunc(chain, func(n string) bool { return strings.EqualFold(n, p.Name) }):]
			}
			if c := walk(next); c != nil {
				return c
			}
		}
		return nil
	}
	if b, ok := find(start); ok {
		return walk([]string{b.Name})
	}
	return nil
}

// checkCycle rejects b, as it would replace the saved bundle of its name, if
// it closes a cycle of local parents. The caller holds c.mu.
func (c *Config) checkCycle(b Bundle) error {
	find := func(name string) (Bundle, bool) {
		if strings.EqualFold(name, b.Name) {
			return b, true
		}
		if i := c.bundleIndex(name); i >= 0 {
			return c.bundles[i], true
		}
		return Bundle{}, false
	}
	if chain := findCycle(b.Name, find); chain != nil {
		return CycleError(chain)
	}
	return nil
}

// SetBundleExtends replaces the parents of the bundle named name. It rejects
// parents that extend the bundle in turn, as far as the saved bundles show.
func (c *Config) SetBundleExtends(name string, refs []BundleRef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	b := c.bundles[i].clone()
	if b.Linked() {
		return LinkedError(b)
	}
	b.Extends = slices.Clone(refs)
	if err := checkExtends(&b); err != nil {
		return err
	}
	if err := c.checkCycle(b); err != nil {
		return err
	}
	c.bundles[i] = b
	return nil
}

// SetBundleExclude replaces the exclusions of the bundle named name.
func (c *Config) SetBundleExclude(name string, ex []BundleExclude) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := c.bundleIndex(name)
	if i < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	b := c.bundles[i].clone()
	if b.Linked() {
		return LinkedError(b)
	}
	b.Exclude = slices.Clone(ex)
	if err := checkExtends(&b); err != nil {
		return err
	}
	c.bundles[i] = b
	return nil
}

// Extenders returns the names of the saved bundles that extend the saved
// bundle named name.
func (c *Config) Extenders(name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []string
	for _, b := range c.bundles {
		if slices.ContainsFunc(b.Extends, func(r BundleRef) bool { return r.Local() && strings.EqualFold(r.Bundle, name) }) {
			out = append(out, b.Name)
		}
	}
	return out
}

// renameRefs changes local parents named old to name in bs.
func renameRefs(bs []Bundle, old, name string) {
	for i := range bs {
		for j, r := range bs[i].Extends {
			if r.Local() && strings.EqualFold(r.Bundle, old) {
				bs[i].Extends[j].Bundle = name
			}
		}
	}
}

// checkFileExtends checks that the local parents of the bundles of f are
// bundles of f, and that none extend each other.
func checkFileExtends(f BundleFile) error {
	for _, b := range f.Bundles {
		for _, r := range b.Extends {
			if !r.Local() {
				continue
			}
			if _, ok := f.Find(r.Bundle); !ok {
				if !f.Multi {
					return fmt.Errorf("bundle %s extends %s, but the bundle file defines no other bundle: name a bundle repository, as <repository>#<bundle>", b.Name, r.Bundle)
				}
				return fmt.Errorf("bundle %s extends %s, which the bundle file does not define (it has %s)", b.Name, r.Bundle, strings.Join(f.Names(), ", "))
			}
		}
		if chain := findCycle(b.Name, f.Find); chain != nil {
			return CycleError(chain)
		}
	}
	return nil
}
