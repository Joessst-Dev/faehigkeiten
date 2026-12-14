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
func ParseBundleRef(text string) (BundleRef, error) {
	text = strings.TrimSpace(text)
	switch {
	case text == "":
		return BundleRef{}, errors.New("empty bundle reference")
	case ValidateBundleName(text) == nil:
		return BundleRef{Bundle: text}, nil
	}
	if hashIndex := strings.LastIndex(text, "#"); hashIndex > 0 && ValidateBundleName(text[hashIndex+1:]) == nil {
		return BundleRef{Source: text[:hashIndex], Bundle: text[hashIndex+1:]}, nil
	}
	return BundleRef{Source: text}, nil
}

// Local reports whether r names a saved bundle, or a bundle of the same bundle
// file, rather than a bundle of a bundle repository.
func (r BundleRef) Local() bool { return r.Source == "" }

// String describes r as owner/repo@ref#bundle, or as the bundle name.
func (r BundleRef) String() string {
	if r.Local() {
		return r.Bundle
	}
	description := source.DisplayName(r.Source)
	if r.Ref != "" {
		description += "@" + r.Ref
	}
	if r.Bundle != "" {
		description += "#" + r.Bundle
	}
	return description
}

// key identifies r, ignoring case where names and sources do.
func (r BundleRef) key() string {
	return strings.ToLower(r.Source) + "\x00" + r.Ref + "\x00" + strings.ToLower(r.Bundle)
}

// Same reports whether r and other name the same bundle.
func (r BundleRef) Same(other BundleRef) bool { return r.key() == other.key() }

// UnmarshalYAML reads the short form (see ParseBundleRef) or a mapping.
func (r *BundleRef) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		ref, err := ParseBundleRef(node.Value)
		if err != nil {
			return fmt.Errorf("line %d: %w", node.Line, err)
		}
		*r = ref
		return nil
	}
	type plain BundleRef
	return node.Decode((*plain)(r))
}

// MarshalYAML writes the short form when it reads back the same.
func (r BundleRef) MarshalYAML() (any, error) {
	if short := r.short(); short != "" {
		return short, nil
	}
	type plain BundleRef
	return plain(r), nil
}

// short returns r in short form, or "" if it has none.
func (r BundleRef) short() string {
	if r.Ref != "" || strings.Contains(r.Source, "#") {
		return ""
	}
	short := r.Source
	if r.Bundle != "" {
		if short != "" {
			short += "#"
		}
		short += r.Bundle
	}
	if parsed, err := ParseBundleRef(short); err != nil || parsed != r {
		return ""
	}
	return short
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
func (e *BundleExclude) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		*e = BundleExclude{Name: node.Value}
		return nil
	}
	type plain BundleExclude
	var decoded struct {
		plain  `yaml:",inline"`
		Source string `yaml:"source"`
	}
	if err := node.Decode(&decoded); err != nil {
		return err
	}
	*e = BundleExclude(decoded.plain)
	switch {
	case decoded.Source == "":
	case e.URL != "":
		return fmt.Errorf("line %d: excluded skill %s has both url and source", node.Line, e.Name)
	default:
		e.URL = decoded.Source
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

// Matches reports whether skill is excluded by e.
func (e BundleExclude) Matches(skill BundleSkill) bool {
	return (e.Name == "" || strings.EqualFold(e.Name, skill.Name)) &&
		(e.URL == "" || strings.EqualFold(e.URL, skill.URL)) &&
		(e.Path == "" || cleanSkillPath(e.Path) == skill.Path)
}

// String describes e for messages.
func (e BundleExclude) String() string {
	description := e.Name
	if e.Path != "" {
		if description != "" {
			description += " "
		}
		description += "at " + cleanSkillPath(e.Path)
	}
	if e.URL != "" {
		description += " from " + source.DisplayName(e.URL)
	}
	return description
}

// ExcludeFor returns an exclusion of skill: by its name, and by its source
// and path too when the bundle has other skills of that name.
func ExcludeFor(skill BundleSkill, all []BundleSkill) BundleExclude {
	sameNameCount := 0
	for _, other := range all {
		if strings.EqualFold(other.Name, skill.Name) {
			sameNameCount++
		}
	}
	if sameNameCount > 1 {
		return BundleExclude{Name: skill.Name, URL: skill.URL, Path: skill.Path}
	}
	return BundleExclude{Name: skill.Name}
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

// checkExtends checks the parents and exclusions of bundle, and normalizes the
// paths of its exclusions.
func checkExtends(bundle *Bundle) error {
	for i, parent := range bundle.Extends {
		switch {
		case parent.Bundle == "" && parent.Source == "":
			return fmt.Errorf("bundle %s: parent %d names no bundle", bundle.Name, i+1)
		case parent.Local() && parent.Ref != "":
			return fmt.Errorf("bundle %s: parent %s has a ref but no source", bundle.Name, parent)
		case parent.Local() && strings.EqualFold(parent.Bundle, bundle.Name):
			return fmt.Errorf("bundle %s cannot extend itself", bundle.Name)
		case slices.ContainsFunc(bundle.Extends[:i], parent.Same):
			return fmt.Errorf("bundle %s extends %s twice", bundle.Name, parent)
		}
		if parent.Bundle == "" {
			continue
		}
		if err := ValidateBundleName(parent.Bundle); err != nil {
			return fmt.Errorf("bundle %s: parent %s: %w", bundle.Name, parent, err)
		}
	}
	for i := range bundle.Exclude {
		exclusion := &bundle.Exclude[i]
		if exclusion.Path != "" {
			exclusion.Path = cleanSkillPath(exclusion.Path)
		}
		switch {
		case exclusion.Name == "" && exclusion.Path == "":
			return fmt.Errorf("bundle %s: excluded skill %d has neither a name nor a path", bundle.Name, i+1)
		case slices.Contains(bundle.Exclude[:i], *exclusion):
			return fmt.Errorf("bundle %s excludes %s twice", bundle.Name, exclusion)
		}
	}
	return nil
}

// findCycle follows the local parents of the bundle named start through the
// bundles find returns, and returns the chain of names back to a bundle it
// already passed, or nil. Parents that are not found end a branch.
func findCycle(start string, find func(name string) (Bundle, bool)) []string {
	first, ok := find(start)
	if !ok {
		return nil
	}
	return walkCycleChain([]string{first.Name}, find)
}

// walkCycleChain follows the local parents of the last bundle of chain, the
// names findCycle passed so far, and returns the part of the chain that leads
// back to a bundle it already passed, or nil.
func walkCycleChain(chain []string, find func(name string) (Bundle, bool)) []string {
	bundle, ok := find(chain[len(chain)-1])
	if !ok {
		return nil
	}
	for _, parentRef := range bundle.Extends {
		if !parentRef.Local() {
			continue
		}
		parent, ok := find(parentRef.Bundle)
		if !ok {
			continue
		}
		next := append(slices.Clone(chain), parent.Name)
		if seen := slices.IndexFunc(chain, func(name string) bool { return strings.EqualFold(name, parent.Name) }); seen >= 0 {
			return next[seen:]
		}
		if cycle := walkCycleChain(next, find); cycle != nil {
			return cycle
		}
	}
	return nil
}

// checkCycle rejects bundle, as it would replace the saved bundle of its name,
// if it closes a cycle of local parents. The caller holds c.mu.
func (c *Config) checkCycle(bundle Bundle) error {
	find := func(name string) (Bundle, bool) {
		if strings.EqualFold(name, bundle.Name) {
			return bundle, true
		}
		if index := c.bundleIndex(name); index >= 0 {
			return c.bundles[index], true
		}
		return Bundle{}, false
	}
	if chain := findCycle(bundle.Name, find); chain != nil {
		return CycleError(chain)
	}
	return nil
}

// SetBundleExtends replaces the parents of the bundle named name. It rejects
// parents that extend the bundle in turn, as far as the saved bundles show.
func (c *Config) SetBundleExtends(name string, refs []BundleRef) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	bundle := c.bundles[index].clone()
	if bundle.Linked() {
		return LinkedError(bundle)
	}
	bundle.Extends = slices.Clone(refs)
	if err := checkExtends(&bundle); err != nil {
		return err
	}
	if err := c.checkCycle(bundle); err != nil {
		return err
	}
	c.bundles[index] = bundle
	return nil
}

// SetBundleExclude replaces the exclusions of the bundle named name.
func (c *Config) SetBundleExclude(name string, exclusions []BundleExclude) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	index := c.bundleIndex(name)
	if index < 0 {
		return fmt.Errorf("%w: %s", ErrBundleNotFound, name)
	}
	bundle := c.bundles[index].clone()
	if bundle.Linked() {
		return LinkedError(bundle)
	}
	bundle.Exclude = slices.Clone(exclusions)
	if err := checkExtends(&bundle); err != nil {
		return err
	}
	c.bundles[index] = bundle
	return nil
}

// Extenders returns the names of the saved bundles that extend the saved
// bundle named name.
func (c *Config) Extenders(name string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var extenders []string
	for _, bundle := range c.bundles {
		if slices.ContainsFunc(bundle.Extends, func(parent BundleRef) bool { return parent.Local() && strings.EqualFold(parent.Bundle, name) }) {
			extenders = append(extenders, bundle.Name)
		}
	}
	return extenders
}

// renameRefs changes local parents named oldName to newName in bundles.
func renameRefs(bundles []Bundle, oldName, newName string) {
	for i := range bundles {
		renameLocalParents(bundles[i].Extends, oldName, newName)
	}
}

// renameLocalParents changes the local parents named oldName to newName in
// parents, in place.
func renameLocalParents(parents []BundleRef, oldName, newName string) {
	for i, parent := range parents {
		if parent.Local() && strings.EqualFold(parent.Bundle, oldName) {
			parents[i].Bundle = newName
		}
	}
}

// checkFileExtends checks that the local parents of the bundles of file are
// bundles of file, and that none extend each other.
func checkFileExtends(file BundleFile) error {
	for _, bundle := range file.Bundles {
		if err := checkFileParents(file, bundle); err != nil {
			return err
		}
		if chain := findCycle(bundle.Name, file.Find); chain != nil {
			return CycleError(chain)
		}
	}
	return nil
}

// checkFileParents checks that the local parents of bundle are bundles of
// file.
func checkFileParents(file BundleFile, bundle Bundle) error {
	for _, parent := range bundle.Extends {
		if !parent.Local() {
			continue
		}
		if _, ok := file.Find(parent.Bundle); ok {
			continue
		}
		if !file.Multi {
			return fmt.Errorf("bundle %s extends %s, but the bundle file defines no other bundle: name a bundle repository, as <repository>#<bundle>", bundle.Name, parent.Bundle)
		}
		return fmt.Errorf("bundle %s extends %s, which the bundle file does not define (it has %s)", bundle.Name, parent.Bundle, strings.Join(file.Names(), ", "))
	}
	return nil
}
