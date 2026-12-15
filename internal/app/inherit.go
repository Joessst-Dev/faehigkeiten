package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// maxExtendsDepth bounds how deep bundles may extend each other, against
// chains of bundle repositories that never end.
const maxExtendsDepth = 16

// ExpandedSkill is a skill of an expanded bundle.
type ExpandedSkill struct {
	Skill config.BundleSkill
	// From names the bundle it is inherited from, "" for a skill of the
	// bundle itself.
	From string
}

// Expanded is a bundle with the skills it inherits.
type Expanded struct {
	// Bundle is the bundle, resolved if it is linked, with the skills it
	// installs: inherited ones, then its own.
	Bundle config.Bundle
	// From names, for each skill of Bundle, the bundle it is inherited from
	// ("" for its own skills).
	From []string
	// Excluded are the inherited skills its exclusions drop.
	Excluded []ExpandedSkill
	// Unmatched are its exclusions that drop nothing.
	Unmatched []config.BundleExclude
}

// ExpandBundle returns bundle with the skills of the bundles it extends,
// resolving linked bundles and fetching bundle repositories (each source and
// ref once; cached clones are updated when refresh is set). Inherited skills
// are merged in the order of the parents, a later one replacing an earlier one
// with the same source and path; the exclusions of bundle drop inherited
// skills, and its own skills replace inherited ones.
func (a *App) ExpandBundle(ctx context.Context, bundle config.Bundle, refresh bool) (*Expanded, error) {
	return a.newExpander(ctx, refresh, false).root(bundle)
}

// sourceCache fetches each source and ref once for one operation, updating
// cached clones once when refresh is set, and remembers failures too, so that
// bundles sharing parents or sources do not fetch them again. It is safe for
// concurrent use.
type sourceCache struct {
	app     *App
	refresh bool
	loads   memo[LoadedSource]
	// fetched counts the sources fetched, for tests.
	fetched atomic.Int32
}

func (a *App) newSourceCache(refresh bool) *sourceCache {
	return &sourceCache{app: a, refresh: refresh}
}

// load fetches sourceURL at the branch or tag ref and discovers its skills,
// like App.Load, once per source and ref.
func (c *sourceCache) load(ctx context.Context, sourceURL, ref string) (LoadedSource, error) {
	return c.loads.get(ctx, sourceKeyOf(sourceURL)+"\x00"+ref, func() (LoadedSource, error) {
		c.fetched.Add(1)
		return c.app.Load(ctx, sourceURL, ref, c.refresh)
	})
}

// sourceKeyOf is the normalized source sourceURL as sourceCache keys it: remote
// URLs ignoring case, as repoKey does, and paths on this machine as they are,
// since file systems may tell case apart. NUL cannot appear in a URL or ref, so
// keys joined with it cannot collide.
func sourceKeyOf(sourceURL string) string {
	normalized, err := source.Normalize(sourceURL)
	if err != nil {
		return sourceURL
	}
	if source.IsLocal(normalized) || source.IsFileURL(normalized) {
		return normalized
	}
	return strings.ToLower(normalized)
}

// fetchConcurrency bounds how many sources sourceCache.prefetch fetches at
// once.
const fetchConcurrency = 8

// sourceRef is a source and a branch or tag of it ("" for the default
// branch).
type sourceRef struct{ url, ref string }

// prefetch loads the sources refs concurrently, so that the loads that follow
// find them. Failures are remembered, and reported by those loads.
func (c *sourceCache) prefetch(ctx context.Context, refs []sourceRef) {
	var workers sync.WaitGroup
	semaphore := make(chan struct{}, fetchConcurrency)
	for _, fetch := range refs {
		semaphore <- struct{}{}
		workers.Go(func() {
			defer func() { <-semaphore }()
			_, _ = c.load(ctx, fetch.url, fetch.ref)
		})
	}
	workers.Wait()
}

type expander struct {
	app     *App
	ctx     context.Context
	sources *sourceCache
	// offline skips parents in other bundle repositories.
	offline bool
	repos   map[string]*BundleRepo
	stack   []string // identities of the bundles being expanded
	labels  []string // their names, for messages
}

// newExpander returns an expander that fetches each bundle repository and
// source once, updating cached clones when refresh is set. It can expand
// several bundles one after the other.
func (a *App) newExpander(ctx context.Context, refresh, offline bool) *expander {
	return &expander{app: a, ctx: ctx, sources: a.newSourceCache(refresh), offline: offline, repos: map[string]*BundleRepo{}}
}

// node is a bundle and the bundle repository its parents without a source are
// bundles of, nil for saved bundles.
type node struct {
	bundle config.Bundle
	repo   *BundleRepo
	label  string
}

func repoKey(url, ref string) string { return strings.ToLower(url) + "\x00" + ref }

func (x *expander) repo(sourceURL, ref string) (*BundleRepo, error) {
	if bundleRepo, ok := x.repos[repoKey(sourceURL, ref)]; ok {
		return bundleRepo, nil
	}
	loaded, err := x.sources.load(x.ctx, sourceURL, ref)
	if err != nil {
		return nil, err
	}
	bundleRepo, err := newBundleRepo(sourceURL, ref, loaded.Checkout)
	if err != nil {
		return nil, err
	}
	// Sources are given normalized, but cached under the URL of the
	// checkout too.
	x.repos[repoKey(sourceURL, ref)] = bundleRepo
	x.repos[repoKey(bundleRepo.Checkout.URL, ref)] = bundleRepo
	return bundleRepo, nil
}

func (x *expander) root(bundle config.Bundle) (*Expanded, error) {
	rootNode := node{bundle: bundle, label: bundle.Name}
	if bundle.Linked() {
		bundleRepo, err := x.repo(bundle.Source, bundle.Ref)
		if err != nil {
			return nil, err
		}
		if rootNode.bundle, err = bundleRepo.Resolve(bundle); err != nil {
			return nil, err
		}
		rootNode.repo, rootNode.label = bundleRepo, rootNode.bundle.Name
	}
	return x.run(rootNode)
}

// run expands current, the bundle being expanded.
func (x *expander) run(current node) (*Expanded, error) {
	expanded := &Expanded{Bundle: current.bundle}
	result, err := x.expand(current)
	if err != nil {
		return expanded, err
	}
	expanded.From = make([]string, len(result.skills))
	if len(result.skills) > 0 {
		expanded.Bundle.Skills = make([]config.BundleSkill, len(result.skills))
	} // else nil or empty, as it was
	for i, expandedSkill := range result.skills {
		expanded.Bundle.Skills[i], expanded.From[i] = expandedSkill.Skill, expandedSkill.From
	}
	expanded.Excluded, expanded.Unmatched = result.excluded, result.unmatched
	return expanded, nil
}

// identity identifies n, to find bundles that extend each other.
func (n node) identity() string {
	if n.repo == nil {
		return "saved\x00" + strings.ToLower(n.bundle.Name)
	}
	return repoKey(n.repo.Checkout.URL, n.repo.Ref) + "\x00" + strings.ToLower(n.bundle.Name)
}

// expansion is the outcome of expanding a bundle.
type expansion struct {
	// skills are the bundle's own skills and the inherited ones it keeps.
	skills []ExpandedSkill
	// excluded are the inherited skills its exclusions drop.
	excluded []ExpandedSkill
	// unmatched are the exclusions that drop nothing.
	unmatched []config.BundleExclude
}

// expand returns the skills of current with those it inherits, the inherited
// skills its exclusions drop and the exclusions that drop nothing.
func (x *expander) expand(current node) (expansion, error) {
	identity := current.identity()
	if index := slices.Index(x.stack, identity); index >= 0 {
		return expansion{}, config.CycleError(append(slices.Clone(x.labels[index:]), current.label))
	}
	if len(x.stack) >= maxExtendsDepth {
		return expansion{}, fmt.Errorf("bundles extend each other more than %d levels deep: %s", maxExtendsDepth, strings.Join(append(x.labels, current.label), " → "))
	}
	x.stack, x.labels = append(x.stack, identity), append(x.labels, current.label)
	defer func() { x.stack, x.labels = x.stack[:len(x.stack)-1], x.labels[:len(x.labels)-1] }()

	inherited, err := x.inherit(current)
	if err != nil {
		return expansion{}, err
	}
	applied := excludeInherited(inherited, current.bundle.Exclude)
	skills := applied.kept
	for _, own := range current.bundle.Skills {
		skills = slices.DeleteFunc(skills, func(candidate ExpandedSkill) bool { return candidate.Skill.Is(own.URL, own.Path) })
	}
	for _, own := range current.bundle.Skills {
		skills = append(skills, ExpandedSkill{Skill: own})
	}
	return expansion{skills: skills, excluded: applied.excluded, unmatched: applied.unmatched}, nil
}

// inherit returns the skills current inherits from its parents, merged in
// their order: a later skill with the same source and path replaces an earlier
// one in its place.
func (x *expander) inherit(current node) ([]ExpandedSkill, error) {
	var inherited []ExpandedSkill
	for _, ref := range current.bundle.Extends {
		if x.offline && !ref.Local() {
			continue
		}
		parent, err := x.parent(current, ref)
		if err != nil {
			return nil, fmt.Errorf("%s extends %s: %w", current.label, ref, err)
		}
		parentExpansion, err := x.expand(parent)
		if err != nil {
			return nil, err
		}
		inherited = mergeInherited(inherited, parentExpansion.skills, parent.label)
	}
	return inherited, nil
}

// mergeInherited merges parentSkills, the skills of the parent labelled
// parentLabel, into inherited.
func mergeInherited(inherited, parentSkills []ExpandedSkill, parentLabel string) []ExpandedSkill {
	for _, parentSkill := range parentSkills {
		if parentSkill.From == "" {
			parentSkill.From = parentLabel
		}
		index := slices.IndexFunc(inherited, func(existing ExpandedSkill) bool {
			return existing.Skill.Is(parentSkill.Skill.URL, parentSkill.Skill.Path)
		})
		if index < 0 {
			inherited = append(inherited, parentSkill)
			continue
		}
		inherited[index] = parentSkill
	}
	return inherited
}

// exclusion is the outcome of applying a bundle's exclusions to the skills it
// inherits.
type exclusion struct {
	// kept are the inherited skills no exclusion matches.
	kept []ExpandedSkill
	// excluded are the inherited skills the exclusions drop.
	excluded []ExpandedSkill
	// unmatched are the exclusions that drop nothing.
	unmatched []config.BundleExclude
}

// excludeInherited drops the skills of inherited that excludes match, and
// returns the rest, the dropped skills and the exclusions that drop nothing.
func excludeInherited(inherited []ExpandedSkill, excludes []config.BundleExclude) exclusion {
	var excluded []ExpandedSkill
	var unmatched []config.BundleExclude
	for _, exclude := range excludes {
		matched := false
		inherited = slices.DeleteFunc(inherited, func(candidate ExpandedSkill) bool {
			if !exclude.Matches(candidate.Skill) {
				return false
			}
			matched = true
			excluded = append(excluded, candidate)
			return true
		})
		if !matched && !slices.ContainsFunc(excluded, func(dropped ExpandedSkill) bool { return exclude.Matches(dropped.Skill) }) {
			unmatched = append(unmatched, exclude)
		}
	}
	return exclusion{kept: inherited, excluded: excluded, unmatched: unmatched}
}

// parent returns the bundle ref names as a parent of child.
func (x *expander) parent(child node, ref config.BundleRef) (node, error) {
	if !ref.Local() {
		return x.remoteParent(ref)
	}
	if child.repo != nil {
		fileBundle, ok := child.repo.File.Find(ref.Bundle)
		if !ok {
			return node{}, fmt.Errorf("%w: %s defines no bundle %s", config.ErrBundleNotFound, child.repo.Name(), ref.Bundle)
		}
		return node{bundle: fileBundle, repo: child.repo, label: fileBundle.Name}, nil
	}
	saved, ok := x.app.Config.Bundle(ref.Bundle)
	if !ok {
		return node{}, fmt.Errorf("%w: %s", config.ErrBundleNotFound, ref.Bundle)
	}
	if !saved.Linked() {
		return node{bundle: saved, label: saved.Name}, nil
	}
	if x.offline {
		return node{bundle: config.Bundle{Name: saved.Name}, label: saved.Name}, nil
	}
	bundleRepo, err := x.repo(saved.Source, saved.Ref)
	if err != nil {
		return node{}, err
	}
	resolved, err := bundleRepo.Resolve(saved)
	if err != nil {
		return node{}, err
	}
	return node{bundle: resolved, repo: bundleRepo, label: saved.Name}, nil
}

// remoteParent returns the bundle ref names in another bundle repository,
// labelled as owner/repo@ref#bundle.
func (x *expander) remoteParent(ref config.BundleRef) (node, error) {
	bundleRepo, err := x.repo(ref.Source, ref.Ref)
	if err != nil {
		return node{}, err
	}
	fileBundle, err := bundleRepo.Bundle(ref.Bundle)
	if err != nil {
		return node{}, err
	}
	label := source.DisplayName(bundleRepo.Checkout.URL)
	if ref.Ref != "" {
		label += "@" + ref.Ref
	}
	if bundleRepo.File.Multi {
		label += "#" + fileBundle.Name
	}
	return node{bundle: fileBundle, repo: bundleRepo, label: label}, nil
}

// ExpandDirBundle expands the bundle named name of the bundle file of
// bundleDir as others will read it (see ExpandBundle).
func (a *App) ExpandDirBundle(ctx context.Context, bundleDir *BundleDir, name string, refresh bool) (*Expanded, error) {
	file, err := bundleDir.Read()
	if err != nil {
		return nil, err
	}
	fileBundle, ok := file.Find(name)
	if !ok {
		return nil, fmt.Errorf("%w: %s", config.ErrBundleNotFound, name)
	}
	bundleExpander := a.newExpander(ctx, refresh, false)
	self := bundleExpander.addDir(bundleDir, file)
	return bundleExpander.run(node{bundle: fileBundle, repo: self, label: fileBundle.Name})
}

// addDir adds the bundle repository bundleDir, with its bundle file file as
// others read it, to the repositories of x, and returns it.
func (x *expander) addDir(bundleDir *BundleDir, file config.BundleFile) *BundleRepo {
	self := &BundleRepo{Src: bundleDir.Dir, Checkout: bundleDir.checkout(), File: file}
	x.repos[repoKey(bundleDir.Dir, "")] = self
	return self
}

// WriteRef returns parent (its source normalized) as the bundle file of d
// writes it, checking that readers of the file accept it. A bundle of d
// itself is named by its name alone.
func (d *BundleDir) WriteRef(parent config.BundleRef) (config.BundleRef, error) {
	if parent.Local() {
		return parent, nil
	}
	if d.Own(parent.Source, parent.Ref) {
		if parent.Bundle == "" {
			return parent, fmt.Errorf("%s is this bundle repository: name one of its bundles by its name", source.DisplayName(parent.Source))
		}
		return config.BundleRef{Bundle: parent.Bundle}, nil
	}
	written, err := d.WriteSource(parent.Source)
	if err != nil {
		return parent, err
	}
	parent.Source = written
	return parent, nil
}

// WriteExclude returns exclude (its source normalized) as the bundle file of
// d writes it: skills of d itself by their path without a source, which the
// file reads as this repository.
func (d *BundleDir) WriteExclude(exclude config.BundleExclude) (config.BundleExclude, error) {
	if exclude.URL == "" {
		return exclude, nil
	}
	if exclude.Path != "" && d.Own(exclude.URL, "") {
		exclude.URL = ""
		return exclude, nil
	}
	written, err := d.WriteSource(exclude.URL)
	if err != nil {
		return exclude, err
	}
	exclude.URL = written
	return exclude, nil
}
