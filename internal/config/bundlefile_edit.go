package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// BundleFilesIn returns the names of the regular bundle files (see
// BundleFileNames) in the directory dir. A bundle repository has exactly one.
// Like SKILL.md files, a bundle file must not be a symlink, which could point
// anywhere on disk.
func BundleFilesIn(dir string) []string {
	var found []string
	for _, n := range BundleFileNames {
		if fi, err := os.Lstat(filepath.Join(dir, n)); err == nil && fi.Mode().IsRegular() {
			found = append(found, n)
		}
	}
	return found
}

// Errors returned when editing a bundle file.
var (
	// ErrNoBundleFile means a directory has no bundle file.
	ErrNoBundleFile = errors.New("no bundle file")
	// ErrBundleAmbiguous means a bundle file defines several bundles and none
	// was named.
	ErrBundleAmbiguous = errors.New("the bundle file defines several bundles")
)

// EditableBundleFile is the bundle file of a bundle repository opened for
// changes. It edits the YAML node tree of the file, so comments, the order of
// keys and the layout of what it does not change are kept. A JSON file is
// written as indented JSON.
type EditableBundleFile struct {
	// Path is the file.
	Path string
	// SameSource reports whether two sources as the file writes them name the
	// same repository, so that a skill written with another spelling of its
	// source is found again. Without it, sources are compared ignoring case.
	SameSource func(a, b string) bool
	// repoName names the bundle of a single-bundle file without a name.
	repoName string
	json     bool
	doc      *yaml.Node
}

// OpenBundleFile opens the bundle file of the directory dir for changes. The
// file must hold a valid bundle file (see ParseBundleFile).
func OpenBundleFile(dir string) (*EditableBundleFile, error) {
	found := BundleFilesIn(dir)
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%w in %s: create one with `faehigkeiten bundle repo init`", ErrNoBundleFile, dir)
	case 1:
	default:
		return nil, fmt.Errorf("%s has several bundle files (%s): keep one", dir, strings.Join(found, ", "))
	}
	p := filepath.Join(dir, found[0])
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	f := &EditableBundleFile{Path: p, repoName: repoNameOf(dir), json: filepath.Ext(p) == ".json"}
	if _, err := ParseBundleFile(data, f.repoName); err != nil {
		return nil, fmt.Errorf("%s: %w", found[0], err)
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", found[0], err)
	}
	if doc.Kind == 0 {
		// An empty file: an empty mapping.
		doc = yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mappingNode()}}
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%s: not a mapping", found[0])
	}
	f.doc = &doc
	// An empty "bundles:" reads as no list of bundles: drop it, so that the
	// file is edited as the single bundle it is read as.
	if _, v := mapGet(f.top(), "bundles"); v != nil && v.Kind != yaml.SequenceNode {
		mapDelete(f.top(), "bundles")
	}
	return f, nil
}

// bundleFileHeader is the comment at the top of new bundle files.
const bundleFileHeader = "Bundle file of a faehigkeiten bundle repository, see\n" +
	"https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories"

// NewBundleFile returns a new bundle file .bundle.yaml in dir with the bundle
// b (its name and description; skills may be empty). It is written by Save.
// It fails if dir has a bundle file.
func NewBundleFile(dir string, b Bundle) (*EditableBundleFile, error) {
	if found := BundleFilesIn(dir); len(found) > 0 {
		return nil, fmt.Errorf("%s already has a bundle file (%s)", dir, strings.Join(found, ", "))
	}
	if err := ValidateBundleName(b.Name); err != nil {
		return nil, err
	}
	f := &EditableBundleFile{
		Path:     filepath.Join(dir, BundleFileNames[0]),
		repoName: repoNameOf(dir),
		// On the document, the header stays at the top when the file
		// becomes a list of bundles.
		doc: &yaml.Node{Kind: yaml.DocumentNode, HeadComment: bundleFileHeader, Content: []*yaml.Node{newBundleNode(b.Name, b.Description)}},
	}
	for _, s := range b.Skills {
		if _, err := f.PutSkill(b.Name, s); err != nil {
			return nil, err
		}
	}
	return f, nil
}

func repoNameOf(dir string) string {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	return filepath.Base(dir)
}

// Parse returns the bundles of the file as it is now.
func (f *EditableBundleFile) Parse() (BundleFile, error) {
	data, err := f.encode()
	if err != nil {
		return BundleFile{}, err
	}
	return ParseBundleFile(data, f.repoName)
}

// Multi reports whether the file lists several bundles under "bundles".
func (f *EditableBundleFile) Multi() bool {
	_, v := mapGet(f.top(), "bundles")
	return v != nil && v.Kind == yaml.SequenceNode
}

func (f *EditableBundleFile) top() *yaml.Node { return f.doc.Content[0] }

// bundleNodes returns the mapping nodes of the bundles of the file.
func (f *EditableBundleFile) bundleNodes() []*yaml.Node {
	if _, v := mapGet(f.top(), "bundles"); v != nil && v.Kind == yaml.SequenceNode {
		return v.Content
	}
	return []*yaml.Node{f.top()}
}

// bundleNode returns the node of the bundle named name, ignoring case, and its
// name as the file has it; an empty name picks the only bundle.
func (f *EditableBundleFile) bundleNode(name string) (*yaml.Node, string, error) {
	file, err := f.Parse()
	if err != nil {
		return nil, "", err
	}
	nodes := f.bundleNodes()
	if name == "" {
		if len(file.Bundles) == 1 {
			return nodes[0], file.Bundles[0].Name, nil
		}
		return nil, "", fmt.Errorf("%w (%s)", ErrBundleAmbiguous, strings.Join(file.Names(), ", "))
	}
	for i, b := range file.Bundles {
		if strings.EqualFold(b.Name, name) {
			return nodes[i], b.Name, nil
		}
	}
	return nil, "", fmt.Errorf("%w: the bundle file defines no bundle %s (it has %s)", ErrBundleNotFound, name, strings.Join(file.Names(), ", "))
}

// Bundle returns the bundle named name, or with an empty name the only one,
// as the file has it.
func (f *EditableBundleFile) Bundle(name string) (Bundle, error) {
	_, found, err := f.bundleNode(name)
	if err != nil {
		return Bundle{}, err
	}
	file, err := f.Parse()
	if err != nil {
		return Bundle{}, err
	}
	b, _ := file.Find(found)
	return b, nil
}

// toMulti turns a file with the skills of one bundle into a list of bundles
// with that bundle, which gets a name if it has none.
func (f *EditableBundleFile) toMulti() error {
	if f.Multi() {
		return nil
	}
	file, err := f.Parse()
	if err != nil {
		return err
	}
	old := f.top()
	b := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: old.Content}
	if k, _ := mapGet(b, "name"); k == nil {
		b.Content = append([]*yaml.Node{strNode("name"), strNode(file.Bundles[0].Name)}, b.Content...)
	}
	top := mappingNode()
	top.HeadComment, top.FootComment = old.HeadComment, old.FootComment
	mapSet(top, "bundles", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{b}})
	// A comment at the top of the file is read as the comment of its first
	// key: it stays at the top.
	if first := b.Content[0]; first.HeadComment != "" {
		top.Content[0].HeadComment, first.HeadComment = first.HeadComment, ""
	}
	f.doc.Content[0] = top
	return nil
}

// CreateBundle adds b (its name and description; skills may be empty). A file
// with the skills of one bundle becomes a list of bundles first. It reports
// whether that happened.
func (f *EditableBundleFile) CreateBundle(b Bundle) (converted bool, err error) {
	if err := ValidateBundleName(b.Name); err != nil {
		return false, err
	}
	file, err := f.Parse()
	if err != nil {
		return false, err
	}
	if _, ok := file.Find(b.Name); ok {
		return false, fmt.Errorf("%w: %s", ErrBundleExists, b.Name)
	}
	converted = !f.Multi()
	if err := f.toMulti(); err != nil {
		return false, err
	}
	_, list := mapGet(f.top(), "bundles")
	list.Style = 0
	list.Content = append(list.Content, newBundleNode(b.Name, b.Description))
	for _, s := range b.Skills {
		if _, err := f.PutSkill(b.Name, s); err != nil {
			return converted, err
		}
	}
	return converted, nil
}

// DeleteBundle removes the bundle named name. The only bundle of a file
// cannot be removed.
func (f *EditableBundleFile) DeleteBundle(name string) error {
	n, found, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	if len(f.bundleNodes()) == 1 {
		return fmt.Errorf("%s is the only bundle of the bundle file: delete the file instead", found)
	}
	if ext := f.extenders(found); len(ext) > 0 {
		return fmt.Errorf("%s is extended by %s: change them first", found, strings.Join(ext, ", "))
	}
	_, list := mapGet(f.top(), "bundles")
	list.Content = slices.DeleteFunc(list.Content, func(x *yaml.Node) bool { return x == n })
	return nil
}

// RenameBundle renames the bundle old to name.
func (f *EditableBundleFile) RenameBundle(old, name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	n, found, err := f.bundleNode(old)
	if err != nil {
		return err
	}
	if other, err := f.Bundle(name); err == nil && !strings.EqualFold(other.Name, found) {
		return fmt.Errorf("%w: %s", ErrBundleExists, name)
	}
	file, err := f.Parse()
	if err != nil {
		return err
	}
	if k, v := mapGet(n, "name"); k != nil {
		v.Value, v.Tag, v.Style = name, "!!str", 0
	} else {
		n.Content = append([]*yaml.Node{strNode("name"), strNode(name)}, n.Content...)
	}
	// Bundles that extend it follow.
	for i, b := range file.Bundles {
		refs := slices.Clone(b.Extends)
		renameRefs([]Bundle{{Extends: refs}}, found, name)
		if !slices.Equal(refs, b.Extends) {
			if err := setList(f.bundleNodes()[i], "extends", refs); err != nil {
				return err
			}
		}
	}
	return nil
}

// extenders returns the bundles of the file that extend the one named name.
func (f *EditableBundleFile) extenders(name string) []string {
	file, err := f.Parse()
	if err != nil {
		return nil
	}
	var out []string
	for _, b := range file.Bundles {
		if slices.ContainsFunc(b.Extends, func(r BundleRef) bool { return r.Local() && strings.EqualFold(r.Bundle, name) }) {
			out = append(out, b.Name)
		}
	}
	return out
}

// SetExtends replaces the parents of the bundle named name (or the only one);
// none removes the key. Parents without a source are bundles of the file.
func (f *EditableBundleFile) SetExtends(name string, refs []BundleRef) error {
	n, _, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	return setList(n, "extends", refs)
}

// SetExclude replaces the exclusions of the bundle named name (or the only
// one); none removes the key.
func (f *EditableBundleFile) SetExclude(name string, ex []BundleExclude) error {
	n, _, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	return setList(n, "exclude", ex)
}

// setList sets key of the bundle node n to the sequence of items, placed
// before its skills, or removes it when there are none. Items keep the
// comments of the node they replace, in order.
func setList[T any](n *yaml.Node, key string, items []T) error {
	if len(items) == 0 {
		mapDelete(n, key)
		return nil
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	_, old := mapGet(n, key)
	for i, it := range items {
		var v yaml.Node
		if err := v.Encode(it); err != nil {
			return err
		}
		if old != nil && old.Kind == yaml.SequenceNode && i < len(old.Content) {
			v.HeadComment, v.LineComment, v.FootComment = old.Content[i].HeadComment, old.Content[i].LineComment, old.Content[i].FootComment
		}
		seq.Content = append(seq.Content, &v)
	}
	if old != nil {
		comments := *old
		*old = *seq
		old.HeadComment, old.LineComment, old.FootComment = comments.HeadComment, comments.LineComment, comments.FootComment
		return nil
	}
	// Before the skills, if there are any.
	at := len(n.Content)
	if i := mapIndex(n, "skills"); i >= 0 {
		at = i
	}
	n.Content = slices.Insert(n.Content, at, strNode(key), seq)
	return nil
}

// SetDescription sets the description of the bundle named name; "" removes
// it.
func (f *EditableBundleFile) SetDescription(name, desc string) error {
	n, _, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	if desc == "" {
		mapDelete(n, "description")
		return nil
	}
	if k, v := mapGet(n, "description"); k != nil {
		v.Value, v.Tag, v.Style = desc, "!!str", 0
		return nil
	}
	// After the name, if there is one.
	at := 0
	if i := mapIndex(n, "name"); i >= 0 {
		at = i + 2
	}
	n.Content = slices.Insert(n.Content, at, strNode("description"), strNode(desc))
	return nil
}

// SetSkills replaces the skills of the bundle named name.
func (f *EditableBundleFile) SetSkills(name string, skills []BundleSkill) error {
	n, found, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	seq := skillsNode(n)
	seq.Content, seq.Style = nil, yaml.FlowStyle
	for _, s := range skills {
		if _, err := f.PutSkill(found, s); err != nil {
			return err
		}
	}
	return nil
}

// PutSkill adds s to the bundle named name (or the only one), or changes the
// skill of the bundle with the same url and path. A skill without a url is a
// skill of the bundle repository itself.
func (f *EditableBundleFile) PutSkill(name string, s BundleSkill) (BundleChange, error) {
	n, _, err := f.bundleNode(name)
	if err != nil {
		return BundleUnchanged, err
	}
	s.Path = cleanSkillPath(s.Path)
	seq := skillsNode(n)
	for _, item := range seq.Content {
		var cur BundleSkill
		if err := item.Decode(&cur); err != nil {
			return BundleUnchanged, err
		}
		cur.Path = cleanSkillPath(cur.Path)
		if !f.same(cur, s.URL, s.Path) {
			continue
		}
		if cur == s {
			return BundleUnchanged, nil
		}
		setSkillNode(item, s)
		return BundleUpdated, nil
	}
	seq.Style = 0
	item := mappingNode()
	setSkillNode(item, s)
	seq.Content = append(seq.Content, item)
	return BundleAdded, nil
}

// RemoveSkill removes the skill at path in the source url (empty for a skill
// of the bundle repository) from the bundle named name, and reports whether
// it was there.
func (f *EditableBundleFile) RemoveSkill(name, url, path string) (bool, error) {
	n, _, err := f.bundleNode(name)
	if err != nil {
		return false, err
	}
	_, seq := mapGet(n, "skills")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return false, nil
	}
	path = cleanSkillPath(path)
	before := len(seq.Content)
	var decodeErr error
	seq.Content = slices.DeleteFunc(seq.Content, func(item *yaml.Node) bool {
		var cur BundleSkill
		if err := item.Decode(&cur); err != nil {
			decodeErr = err
			return false
		}
		cur.Path = cleanSkillPath(cur.Path)
		return f.same(cur, url, path)
	})
	if decodeErr != nil {
		return false, decodeErr
	}
	if len(seq.Content) == 0 {
		seq.Style = yaml.FlowStyle
	}
	return len(seq.Content) != before, nil
}

// Save checks the file (see ParseBundleFile) and writes it, replacing the old
// one at once.
func (f *EditableBundleFile) Save() error {
	data, err := f.encode()
	if err != nil {
		return err
	}
	if _, err := ParseBundleFile(data, f.repoName); err != nil {
		return fmt.Errorf("not saving %s: %w", filepath.Base(f.Path), err)
	}
	return writeFileAtomic(f.Path, data)
}

func (f *EditableBundleFile) encode() ([]byte, error) {
	if f.json {
		var buf bytes.Buffer
		if err := writeJSON(&buf, f.top(), ""); err != nil {
			return nil, err
		}
		buf.WriteByte('\n')
		return buf.Bytes(), nil
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f.doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// writeFileAtomic writes data to p through a temporary file in the same
// directory, keeping the permissions of an existing file.
func writeFileAtomic(p string, data []byte) error {
	perm := os.FileMode(0o644)
	if fi, err := os.Stat(p); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), "."+filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), perm); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), p)
}

// same reports whether cur is the skill at path in the source url.
func (f *EditableBundleFile) same(cur BundleSkill, url, path string) bool {
	if cur.Path != path {
		return false
	}
	if (cur.URL == "") != (url == "") {
		return false
	}
	if f.SameSource != nil && cur.URL != "" {
		return f.SameSource(cur.URL, url)
	}
	return strings.EqualFold(cur.URL, url)
}

// skillsNode returns the sequence of skills of the bundle node n, replacing a
// missing or empty "skills:".
func skillsNode(n *yaml.Node) *yaml.Node {
	_, seq := mapGet(n, "skills")
	if seq == nil || seq.Kind != yaml.SequenceNode {
		seq = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		mapSet(n, "skills", seq)
		_, seq = mapGet(n, "skills")
	}
	return seq
}

// cleanSkillPath normalizes the path of a skill as ParseBundleFile does.
func cleanSkillPath(p string) string {
	p = strings.Trim(p, "/")
	if p == "" {
		return "."
	}
	return p
}

var skillName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// ValidateSkillName checks that name follows the naming rule of agent skills:
// lowercase letters, digits and single hyphens, at most 64 characters.
func ValidateSkillName(name string) error {
	if len(name) > 64 || !skillName.MatchString(name) {
		return fmt.Errorf("invalid skill name %q: use lowercase letters, digits and single hyphens, at most 64 characters", name)
	}
	return nil
}

// newBundleNode returns the node of a bundle without skills.
func newBundleNode(name, desc string) *yaml.Node {
	n := mappingNode()
	mapSet(n, "name", strNode(name))
	if desc != "" {
		mapSet(n, "description", strNode(desc))
	}
	mapSet(n, "skills", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle})
	return n
}

// setSkillNode writes the fields of s into the mapping node n, keeping the
// key ("url" or "source") an existing skill names its source with.
func setSkillNode(n *yaml.Node, s BundleSkill) {
	urlKey := "url"
	if k, _ := mapGet(n, "source"); k != nil {
		urlKey = "source"
	}
	set := func(key, value string) {
		if value == "" {
			mapDelete(n, key)
			return
		}
		mapSet(n, key, strNode(value))
	}
	set("name", s.Name)
	set(urlKey, s.URL)
	set("ref", s.Ref)
	set("path", s.Path)
	set("version", s.Version)
}

func mappingNode() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func strNode(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: v} }

// mapIndex returns the index of the key node named key in the mapping m, or -1.
func mapIndex(m *yaml.Node, key string) int {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// mapGet returns the key and value nodes of key in the mapping m, or nils.
func mapGet(m *yaml.Node, key string) (k, v *yaml.Node) {
	if i := mapIndex(m, key); i >= 0 {
		return m.Content[i], m.Content[i+1]
	}
	return nil, nil
}

// mapSet sets key in the mapping m to v: an existing scalar keeps its comments
// and position, other keys are appended.
func mapSet(m *yaml.Node, key string, v *yaml.Node) {
	if _, cur := mapGet(m, key); cur != nil {
		if cur.Kind == yaml.ScalarNode && v.Kind == yaml.ScalarNode {
			cur.Value, cur.Tag, cur.Style = v.Value, v.Tag, v.Style
			return
		}
		*cur = *v
		return
	}
	m.Content = append(m.Content, strNode(key), v)
}

// mapDelete removes key from the mapping m.
func mapDelete(m *yaml.Node, key string) {
	if i := mapIndex(m, key); i >= 0 {
		m.Content = slices.Delete(m.Content, i, i+2)
	}
}

// writeJSON writes n as indented JSON, keeping the order of mapping keys.
func writeJSON(buf *bytes.Buffer, n *yaml.Node, indent string) error {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	inner := indent + "  "
	switch n.Kind {
	case yaml.MappingNode:
		if len(n.Content) == 0 {
			buf.WriteString("{}")
			return nil
		}
		buf.WriteString("{\n")
		for i := 0; i+1 < len(n.Content); i += 2 {
			buf.WriteString(inner)
			if err := writeJSONString(buf, n.Content[i].Value); err != nil {
				return err
			}
			buf.WriteString(": ")
			if err := writeJSON(buf, n.Content[i+1], inner); err != nil {
				return err
			}
			if i+2 < len(n.Content) {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "}")
	case yaml.SequenceNode:
		if len(n.Content) == 0 {
			buf.WriteString("[]")
			return nil
		}
		buf.WriteString("[\n")
		for i, item := range n.Content {
			buf.WriteString(inner)
			if err := writeJSON(buf, item, inner); err != nil {
				return err
			}
			if i+1 < len(n.Content) {
				buf.WriteByte(',')
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(indent + "]")
	case yaml.ScalarNode:
		switch n.ShortTag() {
		case "!!null":
			buf.WriteString("null")
		case "!!bool", "!!int", "!!float":
			var v any
			if err := n.Decode(&v); err != nil {
				return err
			}
			data, err := json.Marshal(v)
			if err != nil {
				// NaN and infinities have no JSON form.
				return writeJSONString(buf, n.Value)
			}
			buf.Write(data)
		default:
			return writeJSONString(buf, n.Value)
		}
	default:
		return fmt.Errorf("line %d: cannot write this value as JSON", n.Line)
	}
	return nil
}

func writeJSONString(buf *bytes.Buffer, s string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	buf.Write(data)
	return nil
}
