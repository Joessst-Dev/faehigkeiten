package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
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

// ExpandBundle returns b with the skills of the bundles it extends, resolving
// linked bundles and fetching bundle repositories (each source and ref once;
// cached clones are updated when refresh is set). Inherited skills are merged
// in the order of the parents, a later one replacing an earlier one with the
// same source and path; the exclusions of b drop inherited skills, and its own
// skills replace inherited ones.
func (a *App) ExpandBundle(ctx context.Context, b config.Bundle, refresh bool) (*Expanded, error) {
	return a.newExpander(ctx, refresh, false).root(b)
}

// sourceCache fetches each source and ref once for one operation, updating
// cached clones once when refresh is set, and remembers failures too, so that
// bundles sharing parents or sources do not fetch them again. It is safe for
// concurrent use.
type sourceCache struct {
	a       *App
	refresh bool
	loads   memo[loaded]
	// fetched counts the sources fetched, for tests.
	fetched atomic.Int32
}

func (a *App) newSourceCache(refresh bool) *sourceCache {
	return &sourceCache{a: a, refresh: refresh}
}

// load fetches src at the branch or tag ref and discovers its skills, like
// App.Load, once per source and ref.
func (c *sourceCache) load(ctx context.Context, src, ref string) (*source.Checkout, []skill.Skill, error) {
	l, err := c.loads.get(ctx, sourceKeyOf(src)+"\x00"+ref, func() (loaded, error) {
		c.fetched.Add(1)
		co, skills, err := c.a.Load(ctx, src, ref, c.refresh)
		return loaded{co, skills}, err
	})
	return l.co, l.skills, err
}

// sourceKeyOf is the normalized source src as sourceCache keys it: remote URLs
// ignoring case, as repoKey does, and paths on this machine as they are, since
// file systems may tell case apart. NUL cannot appear in a URL or ref, so keys
// joined with it cannot collide.
func sourceKeyOf(src string) string {
	n, err := source.Normalize(src)
	if err != nil {
		return src
	}
	if source.IsLocal(n) || source.IsFileURL(n) {
		return n
	}
	return strings.ToLower(n)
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
	var wg sync.WaitGroup
	sem := make(chan struct{}, fetchConcurrency)
	for _, r := range refs {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			_, _, _ = c.load(ctx, r.url, r.ref)
		})
	}
	wg.Wait()
}

type expander struct {
	a   *App
	ctx context.Context
	src *sourceCache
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
	return &expander{a: a, ctx: ctx, src: a.newSourceCache(refresh), offline: offline, repos: map[string]*BundleRepo{}}
}

// node is a bundle and the bundle repository its parents without a source are
// bundles of, nil for saved bundles.
type node struct {
	b     config.Bundle
	repo  *BundleRepo
	label string
}

func repoKey(url, ref string) string { return strings.ToLower(url) + "\x00" + ref }

func (x *expander) repo(src, ref string) (*BundleRepo, error) {
	if r, ok := x.repos[repoKey(src, ref)]; ok {
		return r, nil
	}
	co, _, err := x.src.load(x.ctx, src, ref)
	if err != nil {
		return nil, err
	}
	r, err := newBundleRepo(src, ref, co)
	if err != nil {
		return nil, err
	}
	// Sources are given normalized, but cached under the URL of the
	// checkout too.
	x.repos[repoKey(src, ref)] = r
	x.repos[repoKey(r.Checkout.URL, ref)] = r
	return r, nil
}

func (x *expander) root(b config.Bundle) (*Expanded, error) {
	n := node{b: b, label: b.Name}
	if b.Linked() {
		r, err := x.repo(b.Source, b.Ref)
		if err != nil {
			return nil, err
		}
		if n.b, err = r.Resolve(b); err != nil {
			return nil, err
		}
		n.repo, n.label = r, n.b.Name
	}
	return x.run(n)
}

// run expands n, the bundle being expanded.
func (x *expander) run(n node) (*Expanded, error) {
	ex := &Expanded{Bundle: n.b}
	skills, excluded, unmatched, err := x.expand(n)
	if err != nil {
		return ex, err
	}
	ex.From = make([]string, len(skills))
	if len(skills) > 0 {
		ex.Bundle.Skills = make([]config.BundleSkill, len(skills))
	} // else nil or empty, as it was
	for i, s := range skills {
		ex.Bundle.Skills[i], ex.From[i] = s.Skill, s.From
	}
	ex.Excluded, ex.Unmatched = excluded, unmatched
	return ex, nil
}

// identity identifies n, to find bundles that extend each other.
func (n node) identity() string {
	if n.repo == nil {
		return "saved\x00" + strings.ToLower(n.b.Name)
	}
	return repoKey(n.repo.Checkout.URL, n.repo.Ref) + "\x00" + strings.ToLower(n.b.Name)
}

// expand returns the skills of n with those it inherits, the inherited skills
// its exclusions drop and the exclusions that drop nothing.
func (x *expander) expand(n node) (skills, excluded []ExpandedSkill, unmatched []config.BundleExclude, err error) {
	id := n.identity()
	if i := slices.Index(x.stack, id); i >= 0 {
		return nil, nil, nil, config.CycleError(append(slices.Clone(x.labels[i:]), n.label))
	}
	if len(x.stack) >= maxExtendsDepth {
		return nil, nil, nil, fmt.Errorf("bundles extend each other more than %d levels deep: %s", maxExtendsDepth, strings.Join(append(x.labels, n.label), " → "))
	}
	x.stack, x.labels = append(x.stack, id), append(x.labels, n.label)
	defer func() { x.stack, x.labels = x.stack[:len(x.stack)-1], x.labels[:len(x.labels)-1] }()

	var inherited []ExpandedSkill
	for _, ref := range n.b.Extends {
		if x.offline && !ref.Local() {
			continue
		}
		p, err := x.parent(n, ref)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("%s extends %s: %w", n.label, ref, err)
		}
		ps, _, _, err := x.expand(p)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, s := range ps {
			if s.From == "" {
				s.From = p.label
			}
			if i := slices.IndexFunc(inherited, func(e ExpandedSkill) bool { return e.Skill.Is(s.Skill.URL, s.Skill.Path) }); i >= 0 {
				inherited[i] = s
			} else {
				inherited = append(inherited, s)
			}
		}
	}
	for _, e := range n.b.Exclude {
		matched := false
		inherited = slices.DeleteFunc(inherited, func(s ExpandedSkill) bool {
			if e.Matches(s.Skill) {
				matched = true
				excluded = append(excluded, s)
				return true
			}
			return false
		})
		if !matched && !slices.ContainsFunc(excluded, func(s ExpandedSkill) bool { return e.Matches(s.Skill) }) {
			unmatched = append(unmatched, e)
		}
	}
	for _, s := range n.b.Skills {
		inherited = slices.DeleteFunc(inherited, func(e ExpandedSkill) bool { return e.Skill.Is(s.URL, s.Path) })
	}
	skills = inherited
	for _, s := range n.b.Skills {
		skills = append(skills, ExpandedSkill{Skill: s})
	}
	return skills, excluded, unmatched, nil
}

// parent returns the bundle ref names as a parent of n.
func (x *expander) parent(n node, ref config.BundleRef) (node, error) {
	if !ref.Local() {
		r, err := x.repo(ref.Source, ref.Ref)
		if err != nil {
			return node{}, err
		}
		fb, err := r.Bundle(ref.Bundle)
		if err != nil {
			return node{}, err
		}
		label := source.DisplayName(r.Checkout.URL)
		if ref.Ref != "" {
			label += "@" + ref.Ref
		}
		if r.File.Multi {
			label += "#" + fb.Name
		}
		return node{b: fb, repo: r, label: label}, nil
	}
	if n.repo != nil {
		fb, ok := n.repo.File.Find(ref.Bundle)
		if !ok {
			return node{}, fmt.Errorf("%w: %s defines no bundle %s", config.ErrBundleNotFound, n.repo.Name(), ref.Bundle)
		}
		return node{b: fb, repo: n.repo, label: fb.Name}, nil
	}
	b, ok := x.a.Config.Bundle(ref.Bundle)
	if !ok {
		return node{}, fmt.Errorf("%w: %s", config.ErrBundleNotFound, ref.Bundle)
	}
	if !b.Linked() {
		return node{b: b, label: b.Name}, nil
	}
	if x.offline {
		return node{b: config.Bundle{Name: b.Name}, label: b.Name}, nil
	}
	r, err := x.repo(b.Source, b.Ref)
	if err != nil {
		return node{}, err
	}
	resolved, err := r.Resolve(b)
	if err != nil {
		return node{}, err
	}
	return node{b: resolved, repo: r, label: b.Name}, nil
}

// ExpandDirBundle expands the bundle named name of the bundle file of d as
// others will read it (see ExpandBundle).
func (a *App) ExpandDirBundle(ctx context.Context, d *BundleDir, name string, refresh bool) (*Expanded, error) {
	file, err := d.Read()
	if err != nil {
		return nil, err
	}
	fb, ok := file.Find(name)
	if !ok {
		return nil, fmt.Errorf("%w: %s", config.ErrBundleNotFound, name)
	}
	x := a.newExpander(ctx, refresh, false)
	self := x.addDir(d, file)
	return x.run(node{b: fb, repo: self, label: fb.Name})
}

// addDir adds the bundle repository d, with its bundle file file as others
// read it, to the repositories of x, and returns it.
func (x *expander) addDir(d *BundleDir, file config.BundleFile) *BundleRepo {
	self := &BundleRepo{Src: d.Dir, Checkout: d.checkout(), File: file}
	x.repos[repoKey(d.Dir, "")] = self
	return self
}

// WriteRef returns the parent r (its source normalized) as the bundle file of
// d writes it, checking that readers of the file accept it. A bundle of d
// itself is named by its name alone.
func (d *BundleDir) WriteRef(r config.BundleRef) (config.BundleRef, error) {
	if r.Local() {
		return r, nil
	}
	if d.Own(r.Source, r.Ref) {
		if r.Bundle == "" {
			return r, fmt.Errorf("%s is this bundle repository: name one of its bundles by its name", source.DisplayName(r.Source))
		}
		return config.BundleRef{Bundle: r.Bundle}, nil
	}
	w, err := d.WriteSource(r.Source)
	if err != nil {
		return r, err
	}
	r.Source = w
	return r, nil
}

// WriteExclude returns the exclusion e (its source normalized) as the bundle
// file of d writes it: skills of d itself by their path without a source,
// which the file reads as this repository.
func (d *BundleDir) WriteExclude(e config.BundleExclude) (config.BundleExclude, error) {
	if e.URL == "" {
		return e, nil
	}
	if e.Path != "" && d.Own(e.URL, "") {
		e.URL = ""
		return e, nil
	}
	w, err := d.WriteSource(e.URL)
	if err != nil {
		return e, err
	}
	e.URL = w
	return e, nil
}
