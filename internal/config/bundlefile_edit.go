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
	for _, fileName := range BundleFileNames {
		if fileInfo, err := os.Lstat(filepath.Join(dir, fileName)); err == nil && fileInfo.Mode().IsRegular() {
			found = append(found, fileName)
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
	SameSource func(first, second string) bool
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
	path := filepath.Join(dir, found[0])
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	file := &EditableBundleFile{Path: path, repoName: repoNameOf(dir), json: filepath.Ext(path) == ".json"}
	if _, err := ParseBundleFile(data, file.repoName); err != nil {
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
	file.doc = &doc
	// An empty "bundles:" reads as no list of bundles: drop it, so that the
	// file is edited as the single bundle it is read as.
	if _, bundles := mapGet(file.top(), "bundles"); bundles != nil && bundles.Kind != yaml.SequenceNode {
		mapDelete(file.top(), "bundles")
	}
	return file, nil
}

// bundleFileHeader is the comment at the top of new bundle files.
const bundleFileHeader = "Bundle file of a faehigkeiten bundle repository, see\n" +
	"https://joessst-dev.github.io/faehigkeiten/guide/bundle-repositories"

// NewBundleFile returns a new bundle file .bundle.yaml in dir with bundle
// (its name and description; skills may be empty). It is written by Save.
// It fails if dir has a bundle file.
func NewBundleFile(dir string, bundle Bundle) (*EditableBundleFile, error) {
	if found := BundleFilesIn(dir); len(found) > 0 {
		return nil, fmt.Errorf("%s already has a bundle file (%s)", dir, strings.Join(found, ", "))
	}
	if err := ValidateBundleName(bundle.Name); err != nil {
		return nil, err
	}
	file := &EditableBundleFile{
		Path:     filepath.Join(dir, BundleFileNames[0]),
		repoName: repoNameOf(dir),
		// On the document, the header stays at the top when the file
		// becomes a list of bundles.
		doc: &yaml.Node{Kind: yaml.DocumentNode, HeadComment: bundleFileHeader, Content: []*yaml.Node{newBundleNode(bundle.Name, bundle.Description)}},
	}
	for _, skill := range bundle.Skills {
		if _, err := file.PutSkill(bundle.Name, skill); err != nil {
			return nil, err
		}
	}
	return file, nil
}

func repoNameOf(dir string) string {
	if absolute, err := filepath.Abs(dir); err == nil {
		dir = absolute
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
	_, bundles := mapGet(f.top(), "bundles")
	return bundles != nil && bundles.Kind == yaml.SequenceNode
}

func (f *EditableBundleFile) top() *yaml.Node { return f.doc.Content[0] }

// bundleNodes returns the mapping nodes of the bundles of the file.
func (f *EditableBundleFile) bundleNodes() []*yaml.Node {
	if _, bundles := mapGet(f.top(), "bundles"); bundles != nil && bundles.Kind == yaml.SequenceNode {
		return bundles.Content
	}
	return []*yaml.Node{f.top()}
}

// locatedBundle is a bundle found in the file: its mapping node and its name
// as the file has it.
type locatedBundle struct {
	node *yaml.Node
	name string
}

// bundleNode returns the node of the bundle named name, ignoring case, and its
// name as the file has it; an empty name picks the only bundle.
func (f *EditableBundleFile) bundleNode(name string) (locatedBundle, error) {
	file, err := f.Parse()
	if err != nil {
		return locatedBundle{}, err
	}
	nodes := f.bundleNodes()
	if name == "" {
		if len(file.Bundles) == 1 {
			return locatedBundle{node: nodes[0], name: file.Bundles[0].Name}, nil
		}
		return locatedBundle{}, fmt.Errorf("%w (%s)", ErrBundleAmbiguous, strings.Join(file.Names(), ", "))
	}
	for i, bundle := range file.Bundles {
		if strings.EqualFold(bundle.Name, name) {
			return locatedBundle{node: nodes[i], name: bundle.Name}, nil
		}
	}
	return locatedBundle{}, fmt.Errorf("%w: the bundle file defines no bundle %s (it has %s)", ErrBundleNotFound, name, strings.Join(file.Names(), ", "))
}

// Bundle returns the bundle named name, or with an empty name the only one,
// as the file has it.
func (f *EditableBundleFile) Bundle(name string) (Bundle, error) {
	located, err := f.bundleNode(name)
	if err != nil {
		return Bundle{}, err
	}
	file, err := f.Parse()
	if err != nil {
		return Bundle{}, err
	}
	bundle, _ := file.Find(located.name)
	return bundle, nil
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
	oldTop := f.top()
	bundle := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: oldTop.Content}
	if nameKey, _ := mapGet(bundle, "name"); nameKey == nil {
		bundle.Content = append([]*yaml.Node{stringNode("name"), stringNode(file.Bundles[0].Name)}, bundle.Content...)
	}
	top := mappingNode()
	top.HeadComment, top.FootComment = oldTop.HeadComment, oldTop.FootComment
	mapSet(top, "bundles", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Content: []*yaml.Node{bundle}})
	// A comment at the top of the file is read as the comment of its first
	// key: it stays at the top.
	if first := bundle.Content[0]; first.HeadComment != "" {
		top.Content[0].HeadComment, first.HeadComment = first.HeadComment, ""
	}
	f.doc.Content[0] = top
	return nil
}

// CreateBundle adds bundle (its name and description; skills may be empty). A
// file with the skills of one bundle becomes a list of bundles first. It
// reports whether that happened.
func (f *EditableBundleFile) CreateBundle(bundle Bundle) (converted bool, err error) {
	if err := ValidateBundleName(bundle.Name); err != nil {
		return false, err
	}
	file, err := f.Parse()
	if err != nil {
		return false, err
	}
	if _, ok := file.Find(bundle.Name); ok {
		return false, fmt.Errorf("%w: %s", ErrBundleExists, bundle.Name)
	}
	converted = !f.Multi()
	if err := f.toMulti(); err != nil {
		return false, err
	}
	_, list := mapGet(f.top(), "bundles")
	list.Style = 0
	list.Content = append(list.Content, newBundleNode(bundle.Name, bundle.Description))
	for _, skill := range bundle.Skills {
		if _, err := f.PutSkill(bundle.Name, skill); err != nil {
			return converted, err
		}
	}
	return converted, nil
}

// DeleteBundle removes the bundle named name. The only bundle of a file
// cannot be removed.
func (f *EditableBundleFile) DeleteBundle(name string) error {
	located, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	if len(f.bundleNodes()) == 1 {
		return fmt.Errorf("%s is the only bundle of the bundle file: delete the file instead", located.name)
	}
	if extenders := f.extenders(located.name); len(extenders) > 0 {
		return fmt.Errorf("%s is extended by %s: change them first", located.name, strings.Join(extenders, ", "))
	}
	_, list := mapGet(f.top(), "bundles")
	list.Content = slices.DeleteFunc(list.Content, func(candidate *yaml.Node) bool { return candidate == located.node })
	return nil
}

// RenameBundle renames the bundle oldName to name.
func (f *EditableBundleFile) RenameBundle(oldName, name string) error {
	if err := ValidateBundleName(name); err != nil {
		return err
	}
	located, err := f.bundleNode(oldName)
	if err != nil {
		return err
	}
	if other, err := f.Bundle(name); err == nil && !strings.EqualFold(other.Name, located.name) {
		return fmt.Errorf("%w: %s", ErrBundleExists, name)
	}
	file, err := f.Parse()
	if err != nil {
		return err
	}
	setBundleNodeName(located.node, name)
	// Bundles that extend it follow.
	return f.renameExtendsRefs(file, located.name, name)
}

// setBundleNodeName sets the name of the bundle node to name, adding the key
// at the top when the bundle has no name.
func setBundleNodeName(node *yaml.Node, name string) {
	if nameKey, nameValue := mapGet(node, "name"); nameKey != nil {
		nameValue.Value, nameValue.Tag, nameValue.Style = name, "!!str", 0
		return
	}
	node.Content = append([]*yaml.Node{stringNode("name"), stringNode(name)}, node.Content...)
}

// renameExtendsRefs renames the parent oldName to newName in the bundles of
// file, as parsed before the rename, that extend it.
func (f *EditableBundleFile) renameExtendsRefs(file BundleFile, oldName, newName string) error {
	for i, bundle := range file.Bundles {
		refs := slices.Clone(bundle.Extends)
		renameRefs([]Bundle{{Extends: refs}}, oldName, newName)
		if slices.Equal(refs, bundle.Extends) {
			continue
		}
		if err := setList(f.bundleNodes()[i], "extends", refs); err != nil {
			return err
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
	var extenders []string
	for _, bundle := range file.Bundles {
		if slices.ContainsFunc(bundle.Extends, func(parent BundleRef) bool { return parent.Local() && strings.EqualFold(parent.Bundle, name) }) {
			extenders = append(extenders, bundle.Name)
		}
	}
	return extenders
}

// SetExtends replaces the parents of the bundle named name (or the only one);
// none removes the key. Parents without a source are bundles of the file.
func (f *EditableBundleFile) SetExtends(name string, refs []BundleRef) error {
	located, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	return setList(located.node, "extends", refs)
}

// SetExclude replaces the exclusions of the bundle named name (or the only
// one); none removes the key.
func (f *EditableBundleFile) SetExclude(name string, exclusions []BundleExclude) error {
	located, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	return setList(located.node, "exclude", exclusions)
}

// setList sets key of the bundle node to the sequence of items, placed
// before its skills, or removes it when there are none. Items keep the
// comments of the node they replace, in order.
func setList[T any](bundleNode *yaml.Node, key string, items []T) error {
	if len(items) == 0 {
		mapDelete(bundleNode, key)
		return nil
	}
	sequence := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	_, oldNode := mapGet(bundleNode, key)
	for i, item := range items {
		var itemNode yaml.Node
		if err := itemNode.Encode(item); err != nil {
			return err
		}
		if oldNode != nil && oldNode.Kind == yaml.SequenceNode && i < len(oldNode.Content) {
			itemNode.HeadComment, itemNode.LineComment, itemNode.FootComment = oldNode.Content[i].HeadComment, oldNode.Content[i].LineComment, oldNode.Content[i].FootComment
		}
		sequence.Content = append(sequence.Content, &itemNode)
	}
	if oldNode != nil {
		comments := *oldNode
		*oldNode = *sequence
		oldNode.HeadComment, oldNode.LineComment, oldNode.FootComment = comments.HeadComment, comments.LineComment, comments.FootComment
		return nil
	}
	// Before the skills, if there are any.
	position := len(bundleNode.Content)
	if skillsIndex := mapIndex(bundleNode, "skills"); skillsIndex >= 0 {
		position = skillsIndex
	}
	bundleNode.Content = slices.Insert(bundleNode.Content, position, stringNode(key), sequence)
	return nil
}

// SetDescription sets the description of the bundle named name; "" removes
// it.
func (f *EditableBundleFile) SetDescription(name, description string) error {
	located, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	if description == "" {
		mapDelete(located.node, "description")
		return nil
	}
	if descriptionKey, descriptionValue := mapGet(located.node, "description"); descriptionKey != nil {
		descriptionValue.Value, descriptionValue.Tag, descriptionValue.Style = description, "!!str", 0
		return nil
	}
	// After the name, if there is one.
	position := 0
	if nameIndex := mapIndex(located.node, "name"); nameIndex >= 0 {
		position = nameIndex + 2
	}
	located.node.Content = slices.Insert(located.node.Content, position, stringNode("description"), stringNode(description))
	return nil
}

// SetSkills replaces the skills of the bundle named name.
func (f *EditableBundleFile) SetSkills(name string, skills []BundleSkill) error {
	located, err := f.bundleNode(name)
	if err != nil {
		return err
	}
	sequence := skillsNode(located.node)
	sequence.Content, sequence.Style = nil, yaml.FlowStyle
	for _, skill := range skills {
		if _, err := f.PutSkill(located.name, skill); err != nil {
			return err
		}
	}
	return nil
}

// PutSkill adds skill to the bundle named name (or the only one), or changes
// the skill of the bundle with the same url and path. A skill without a url
// is a skill of the bundle repository itself.
func (f *EditableBundleFile) PutSkill(name string, skill BundleSkill) (BundleChange, error) {
	located, err := f.bundleNode(name)
	if err != nil {
		return BundleUnchanged, err
	}
	skill.Path = cleanSkillPath(skill.Path)
	sequence := skillsNode(located.node)
	for _, item := range sequence.Content {
		var current BundleSkill
		if err := item.Decode(&current); err != nil {
			return BundleUnchanged, err
		}
		current.Path = cleanSkillPath(current.Path)
		if !f.same(current, skill.URL, skill.Path) {
			continue
		}
		if current == skill {
			return BundleUnchanged, nil
		}
		setSkillNode(item, skill)
		return BundleUpdated, nil
	}
	sequence.Style = 0
	item := mappingNode()
	setSkillNode(item, skill)
	sequence.Content = append(sequence.Content, item)
	return BundleAdded, nil
}

// RemoveSkill removes the skill at path in the source url (empty for a skill
// of the bundle repository) from the bundle named name, and reports whether
// it was there.
func (f *EditableBundleFile) RemoveSkill(name, url, path string) (bool, error) {
	located, err := f.bundleNode(name)
	if err != nil {
		return false, err
	}
	_, sequence := mapGet(located.node, "skills")
	if sequence == nil || sequence.Kind != yaml.SequenceNode {
		return false, nil
	}
	path = cleanSkillPath(path)
	before := len(sequence.Content)
	var decodeErr error
	sequence.Content = slices.DeleteFunc(sequence.Content, func(item *yaml.Node) bool {
		var current BundleSkill
		if err := item.Decode(&current); err != nil {
			decodeErr = err
			return false
		}
		current.Path = cleanSkillPath(current.Path)
		return f.same(current, url, path)
	})
	if decodeErr != nil {
		return false, decodeErr
	}
	if len(sequence.Content) == 0 {
		sequence.Style = yaml.FlowStyle
	}
	return len(sequence.Content) != before, nil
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
		var buffer bytes.Buffer
		if err := writeJSON(&buffer, f.top(), ""); err != nil {
			return nil, err
		}
		buffer.WriteByte('\n')
		return buffer.Bytes(), nil
	}
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(f.doc); err != nil {
		return nil, err
	}
	if err := encoder.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// writeFileAtomic writes data to path through a temporary file in the same
// directory, keeping the permissions of an existing file.
func writeFileAtomic(path string, data []byte) error {
	permissions := os.FileMode(0o644)
	if fileInfo, err := os.Stat(path); err == nil {
		permissions = fileInfo.Mode().Perm()
	}
	tempFile, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tempFile.Name())
	_, err = tempFile.Write(data)
	if closeErr := tempFile.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(tempFile.Name(), permissions); err != nil {
		return err
	}
	return os.Rename(tempFile.Name(), path)
}

// same reports whether candidate is the skill at path in the source url.
func (f *EditableBundleFile) same(candidate BundleSkill, url, path string) bool {
	if candidate.Path != path {
		return false
	}
	if (candidate.URL == "") != (url == "") {
		return false
	}
	if f.SameSource != nil && candidate.URL != "" {
		return f.SameSource(candidate.URL, url)
	}
	return strings.EqualFold(candidate.URL, url)
}

// skillsNode returns the sequence of skills of the bundle node, replacing a
// missing or empty "skills:".
func skillsNode(bundleNode *yaml.Node) *yaml.Node {
	_, sequence := mapGet(bundleNode, "skills")
	if sequence == nil || sequence.Kind != yaml.SequenceNode {
		sequence = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle}
		mapSet(bundleNode, "skills", sequence)
		_, sequence = mapGet(bundleNode, "skills")
	}
	return sequence
}

// cleanSkillPath normalizes the path of a skill as ParseBundleFile does.
func cleanSkillPath(path string) string {
	path = strings.Trim(path, "/")
	if path == "" {
		return "."
	}
	return path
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
func newBundleNode(name, description string) *yaml.Node {
	node := mappingNode()
	mapSet(node, "name", stringNode(name))
	if description != "" {
		mapSet(node, "description", stringNode(description))
	}
	mapSet(node, "skills", &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq", Style: yaml.FlowStyle})
	return node
}

// setSkillNode writes the fields of skill into the mapping node, keeping the
// key ("url" or "source") an existing skill names its source with.
func setSkillNode(node *yaml.Node, skill BundleSkill) {
	urlKey := "url"
	if sourceKey, _ := mapGet(node, "source"); sourceKey != nil {
		urlKey = "source"
	}
	set := func(key, value string) {
		if value == "" {
			mapDelete(node, key)
			return
		}
		mapSet(node, key, stringNode(value))
	}
	set("name", skill.Name)
	set(urlKey, skill.URL)
	set("ref", skill.Ref)
	set("path", skill.Path)
	set("version", skill.Version)
}

func mappingNode() *yaml.Node { return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"} }

func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

// mapIndex returns the index of the key node named key in the mapping, or -1.
func mapIndex(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// mapGet returns the key and value nodes of key in the mapping, or nils.
func mapGet(mapping *yaml.Node, key string) (keyNode, valueNode *yaml.Node) {
	if index := mapIndex(mapping, key); index >= 0 {
		return mapping.Content[index], mapping.Content[index+1]
	}
	return nil, nil
}

// mapSet sets key in the mapping to value: an existing scalar keeps its
// comments and position, other keys are appended.
func mapSet(mapping *yaml.Node, key string, value *yaml.Node) {
	_, current := mapGet(mapping, key)
	if current == nil {
		mapping.Content = append(mapping.Content, stringNode(key), value)
		return
	}
	if current.Kind == yaml.ScalarNode && value.Kind == yaml.ScalarNode {
		current.Value, current.Tag, current.Style = value.Value, value.Tag, value.Style
		return
	}
	*current = *value
}

// mapDelete removes key from the mapping.
func mapDelete(mapping *yaml.Node, key string) {
	if index := mapIndex(mapping, key); index >= 0 {
		mapping.Content = slices.Delete(mapping.Content, index, index+2)
	}
}

// writeJSON writes node as indented JSON, keeping the order of mapping keys.
func writeJSON(buffer *bytes.Buffer, node *yaml.Node, indent string) error {
	if node.Kind == yaml.AliasNode {
		node = node.Alias
	}
	switch node.Kind {
	case yaml.MappingNode:
		return writeJSONMapping(buffer, node, indent)
	case yaml.SequenceNode:
		return writeJSONSequence(buffer, node, indent)
	case yaml.ScalarNode:
		return writeJSONScalar(buffer, node)
	default:
		return fmt.Errorf("line %d: cannot write this value as JSON", node.Line)
	}
}

// writeJSONMapping writes the mapping node as a JSON object.
func writeJSONMapping(buffer *bytes.Buffer, node *yaml.Node, indent string) error {
	if len(node.Content) == 0 {
		buffer.WriteString("{}")
		return nil
	}
	inner := indent + "  "
	buffer.WriteString("{\n")
	for i := 0; i+1 < len(node.Content); i += 2 {
		buffer.WriteString(inner)
		if err := writeJSONString(buffer, node.Content[i].Value); err != nil {
			return err
		}
		buffer.WriteString(": ")
		if err := writeJSON(buffer, node.Content[i+1], inner); err != nil {
			return err
		}
		if i+2 < len(node.Content) {
			buffer.WriteByte(',')
		}
		buffer.WriteByte('\n')
	}
	buffer.WriteString(indent + "}")
	return nil
}

// writeJSONSequence writes the sequence node as a JSON array.
func writeJSONSequence(buffer *bytes.Buffer, node *yaml.Node, indent string) error {
	if len(node.Content) == 0 {
		buffer.WriteString("[]")
		return nil
	}
	inner := indent + "  "
	buffer.WriteString("[\n")
	for i, item := range node.Content {
		buffer.WriteString(inner)
		if err := writeJSON(buffer, item, inner); err != nil {
			return err
		}
		if i+1 < len(node.Content) {
			buffer.WriteByte(',')
		}
		buffer.WriteByte('\n')
	}
	buffer.WriteString(indent + "]")
	return nil
}

// writeJSONScalar writes the scalar node as a JSON null, boolean, number or
// string.
func writeJSONScalar(buffer *bytes.Buffer, node *yaml.Node) error {
	switch node.ShortTag() {
	case "!!null":
		buffer.WriteString("null")
		return nil
	case "!!bool", "!!int", "!!float":
	default:
		return writeJSONString(buffer, node.Value)
	}
	var value any
	if err := node.Decode(&value); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		// NaN and infinities have no JSON form.
		return writeJSONString(buffer, node.Value)
	}
	buffer.Write(data)
	return nil
}

func writeJSONString(buffer *bytes.Buffer, text string) error {
	data, err := json.Marshal(text)
	if err != nil {
		return err
	}
	buffer.Write(data)
	return nil
}
