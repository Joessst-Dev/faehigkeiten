package app

import (
	"context"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// adoptConcurrency bounds how many skills ResolveAll resolves at once.
const adoptConcurrency = 8

// Resolver chooses adopt sources. It reads the index once, loads and scans
// each repository once and hashes each directory once, so resolving many
// skills from the same repository does not repeat that work. Failures are
// remembered too, except cancellations, so an unreachable repository is not
// tried again for every skill. It is safe for concurrent use. It assumes
// sources and local copies do not change while it is used, so use one per
// run, and a new one to retry after a failure.
type Resolver struct {
	app *App

	searchIndex memo[indexed]
	sources     *sourceCache
	hashes      memo[string]
}

type indexed struct {
	index *registry.Index
	order map[string]int // registry position by URL
}

// NewResolver returns a Resolver for one adopt run.
func (a *App) NewResolver() *Resolver {
	return &Resolver{app: a, sources: a.newSourceCache(false)}
}

// memo computes a value once per key, even when asked concurrently, and
// remembers the result. A computation that was cancelled or panicked is
// forgotten: compute runs with the context of whoever asked first, so a waiter
// whose own ctx is still live computes it again.
type memo[V any] struct {
	mu      sync.Mutex
	entries map[string]*memoEntry[V]
}

type memoEntry[V any] struct {
	once  sync.Once
	value V
	err   error
}

// errInterrupted is left in an entry whose computation panicked.
var errInterrupted = errors.New("interrupted")

// get returns the value for key, computing it with compute if needed.
// compute must use ctx.
func (c *memo[V]) get(ctx context.Context, key string, compute func() (V, error)) (V, error) {
	for {
		c.mu.Lock()
		if c.entries == nil {
			c.entries = map[string]*memoEntry[V]{}
		}
		entry, ok := c.entries[key]
		if !ok {
			entry = &memoEntry[V]{}
			c.entries[key] = entry
		}
		c.mu.Unlock()
		entry.once.Do(func() {
			entry.err = errInterrupted // kept if compute panics
			entry.value, entry.err = compute()
		})
		if !errors.Is(entry.err, errInterrupted) && !isContextErr(entry.err) {
			return entry.value, entry.err
		}
		c.mu.Lock()
		if c.entries[key] == entry {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		if isContextErr(entry.err) && ctx.Err() != nil {
			return entry.value, entry.err
		}
		// Panicked, or cancelled through another caller's context: compute
		// it again.
	}
}

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func (r *Resolver) index(ctx context.Context) (indexed, error) {
	return r.searchIndex.get(ctx, "", func() (indexed, error) {
		skillIndex, err := r.app.Index(ctx, false, nil)
		if err != nil {
			return indexed{}, err
		}
		// Drop repositories removed while the index was built.
		repos := r.app.Repos()
		order := map[string]int{}
		for i, repo := range repos {
			order[repo.URL] = i
		}
		return indexed{skillIndex.Retain(repos), order}, nil
	})
}

// Load fetches a source and discovers its skills, like App.Load, once per
// source and ref.
func (r *Resolver) Load(ctx context.Context, sourceURL, ref string) (LoadedSource, error) {
	return r.sources.load(ctx, sourceURL, ref)
}

// hash returns skill.Hash of dir, once per directory.
func (r *Resolver) hash(dir string) (string, error) {
	return r.hashes.get(context.Background(), dir, func() (string, error) { return skill.Hash(dir) })
}

// Identical reports whether the skill directories first and second have the
// same content. Errors count as different.
func (r *Resolver) Identical(first, second string) bool {
	firstHash, err := r.hash(first)
	if err != nil {
		return false
	}
	secondHash, err := r.hash(second)
	return err == nil && firstHash == secondHash
}

// Candidates looks up skills with the same name as found in the known
// repositories. Identical copies come first, then repositories in registry
// order (user repositories, then by popularity).
func (r *Resolver) Candidates(ctx context.Context, found install.Found) ([]Candidate, error) {
	if err := found.CheckDirs(); err != nil {
		return nil, err
	}
	searchIndex, err := r.index(ctx)
	if err != nil {
		return nil, err
	}
	skillIndex, order := searchIndex.index, searchIndex.order
	localHash, err := r.hash(found.Dirs[0])
	if err != nil {
		return nil, err
	}
	var candidates []Candidate
	for _, entry := range skillIndex.Entries {
		if install.DirName(entry.Name) != found.Name && path.Base(entry.Path) != found.Name {
			continue
		}
		candidates = append(candidates, r.candidate(ctx, entry, localHash))
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].Identical != candidates[j].Identical {
			return candidates[i].Identical
		}
		return order[candidates[i].Entry.Repo.URL] < order[candidates[j].Entry.Repo.URL]
	})
	return candidates, nil
}

// candidate describes the index entry as a candidate for a local copy with
// the hash localHash. A repository that cannot be loaded, or no longer has the
// skill, gives a candidate that is not identical.
func (r *Resolver) candidate(ctx context.Context, entry registry.Entry, localHash string) Candidate {
	candidate := Candidate{Entry: entry}
	loaded, err := r.Load(ctx, entry.Repo.URL, entry.Repo.Ref)
	if err != nil {
		return candidate
	}
	skills := loaded.Skills
	index := slices.IndexFunc(skills, func(upstream skill.Skill) bool { return upstream.Path == entry.Path })
	if index < 0 {
		return candidate
	}
	if upstreamHash, err := r.hash(skills[index].Dir); err == nil {
		candidate.Identical = upstreamHash == localHash
	}
	return candidate
}

// ResolveAdopt builds the request that adopts found from its upstream source.
// When version tracking is requested but upstream has no version, it falls
// back to hash tracking; callers can compare the request's Tracking with
// options.Tracking. An empty Tracking becomes install.DefaultAdoptTracking.
func (r *Resolver) ResolveAdopt(ctx context.Context, found install.Found, options AdoptOptions) (install.AdoptRequest, error) {
	if err := found.CheckDirs(); err != nil {
		return install.AdoptRequest{}, err
	}
	sourceURL, ref, skillPath := options.From, options.Ref, options.Path
	var candidates []Candidate
	if sourceURL == "" {
		var err error
		if candidates, err = r.adoptCandidates(ctx, found, options); err != nil {
			return install.AdoptRequest{}, err
		}
		sourceURL, skillPath = candidates[0].Entry.Repo.URL, candidates[0].Entry.Path
		if ref == "" {
			ref = candidates[0].Entry.Repo.Ref
		}
	}
	located, err := r.Upstream(ctx, sourceURL, ref, skillPath, found.Name)
	if err != nil {
		return install.AdoptRequest{}, err
	}
	checkout, upstream := located.Checkout, &located.Skill
	if options.IdenticalOnly {
		if err := r.checkIdenticalCopies(found, checkout, upstream, candidates); err != nil {
			return install.AdoptRequest{}, err
		}
	}
	// Adopt hashes the copies again when it records them: the request may
	// wait for confirmation while the files change.
	request := install.AdoptRequest{Found: found, Checkout: checkout, Upstream: upstream, Tracking: options.Tracking}
	switch {
	case request.Tracking == "":
		request.Tracking = install.DefaultAdoptTracking(*upstream)
	case request.Tracking == lock.TrackVersion && !upstream.HasVersion():
		request.Tracking = lock.TrackHash
	}
	return request, nil
}

// adoptCandidates returns the candidates for found, of which ResolveAdopt
// adopts it from the first: one with identical content, or, unless options
// asks for identical content only, the only one. Otherwise it fails with a
// NoSourceError.
func (r *Resolver) adoptCandidates(ctx context.Context, found install.Found, options AdoptOptions) ([]Candidate, error) {
	candidates, err := r.Candidates(ctx, found)
	if err != nil {
		return nil, err
	}
	ok := len(candidates) > 0 && (candidates[0].Identical || len(candidates) == 1 && !options.IdenticalOnly)
	if !ok {
		return nil, &NoSourceError{Name: found.Name, Candidates: candidates}
	}
	return candidates, nil
}

// checkIdenticalCopies fails with a NoSourceError unless every copy of found
// has the content of upstream, the skill of checkout it is adopted from. The
// candidate check of adoptCandidates used the repository's own ref and only
// the first copy; this compares what is actually tracked with every copy,
// since an update replaces them all, and covers explicit sources. Without
// candidates, the error names upstream.
func (r *Resolver) checkIdenticalCopies(found install.Found, checkout *source.Checkout, upstream *skill.Skill, candidates []Candidate) error {
	upstreamHash, err := r.hash(upstream.Dir)
	if err != nil {
		return err
	}
	for _, dir := range found.Dirs {
		localHash, err := r.hash(dir)
		if err != nil {
			return err
		}
		if localHash == upstreamHash {
			continue
		}
		if candidates == nil {
			repo := registry.Repo{Name: source.DisplayName(checkout.URL), URL: checkout.URL, Ref: checkout.Ref}
			candidates = []Candidate{{Entry: registry.Entry{Name: upstream.Name, Path: upstream.Path, Repo: repo}}}
		}
		return &NoSourceError{Name: found.Name, Candidates: candidates}
	}
	return nil
}

// Upstream fetches sourceURL and returns the skill at skillPath, or the skill
// named name when skillPath is empty.
func (r *Resolver) Upstream(ctx context.Context, sourceURL, ref, skillPath, name string) (FoundSkill, error) {
	loaded, err := r.Load(ctx, sourceURL, ref)
	if err != nil {
		return FoundSkill{}, err
	}
	checkout, skills := loaded.Checkout, loaded.Skills
	matches := func(candidate skill.Skill) bool {
		return install.DirName(candidate.Name) == name || path.Base(candidate.Path) == name
	}
	wanted := name
	if skillPath != "" {
		trimmed := strings.Trim(skillPath, "/")
		matches = func(candidate skill.Skill) bool { return candidate.Path == trimmed }
		wanted = skillPath
	}
	index := slices.IndexFunc(skills, matches)
	if index < 0 {
		if err := loaded.invalidError(wanted); err != nil {
			return FoundSkill{}, err
		}
		return FoundSkill{}, fmt.Errorf("skill %q not found in %s", wanted, source.DisplayName(checkout.URL))
	}
	// Skill is a copy, so that callers cannot change the skills of the
	// shared checkout.
	return FoundSkill{Checkout: checkout, Skill: skills[index]}, nil
}

// Resolution is the outcome of resolving one skill.
type Resolution struct {
	Req install.AdoptRequest
	Err error
}

// ResolveAll resolves found in parallel, each with options, and returns the
// results in the same order. Skills not started before ctx is cancelled fail
// with its error.
func (r *Resolver) ResolveAll(ctx context.Context, found []install.Found, options AdoptOptions) []Resolution {
	results := make([]Resolution, len(found))
	var workers sync.WaitGroup
	semaphore := make(chan struct{}, adoptConcurrency)
	for i, unmanaged := range found {
		semaphore <- struct{}{}
		workers.Go(func() {
			defer func() { <-semaphore }()
			if err := ctx.Err(); err != nil {
				results[i].Err = err
				return
			}
			results[i].Req, results[i].Err = r.ResolveAdopt(ctx, unmanaged, options)
		})
	}
	workers.Wait()
	return results
}
