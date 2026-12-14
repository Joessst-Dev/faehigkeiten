package registry

import (
	"context"
	"errors"
	"sync"
	"time"
)

// IndexStatus describes the state of an Indexer.
type IndexStatus struct {
	// Building is set while repositories are being indexed or the index is
	// saved.
	Building bool
	// Done and Total count the repositories of the current or last build;
	// Total is 0 while the index is only saved.
	Done, Total int
	// Gen increases whenever the index changes.
	Gen uint64
	// Err is set when the last build could not be saved or was cancelled.
	Err error
}

// Indexer keeps the skill index in memory and (re)builds it in the
// background. Only one build runs at a time; partial results are visible
// through Snapshot while it runs.
type Indexer struct {
	Fetcher Fetcher
	// Path is where the index is cached.
	Path string
	// Repos returns the repositories to index.
	Repos func() []Repo
	// TTL is how long a cached index is fresh. Stale indexes are still
	// served while they are rebuilt.
	TTL time.Duration

	mu     sync.Mutex
	index  *Index // never mutated once published
	status IndexStatus
	run    *indexRun // the running build; nil when idle
	// saved is the index last read from or written to Path. When index differs
	// and nothing needs indexing, a build only saves it.
	saved *Index
}

// indexRun is one call to Start that had work to do. Requests made while it
// runs are queued and handled before it completes, so done is only closed
// once every caller's request has been served.
type indexRun struct {
	done chan struct{}
	// queued collects requests made while the build was running.
	queued *indexRequest
	// result, valid once done is closed
	index *Index
	err   error
}

// indexRequest is what callers of Start asked for.
type indexRequest struct {
	// contexts are the callers' contexts; the build runs with the first one
	// that is still live when it starts.
	contexts []context.Context
	refresh  bool
	// repos is read on the caller's goroutine: Repos may look at state that
	// only the caller may access.
	repos    []Repo
	progress []Progress
}

// add merges a later request into q. The most recent repository list wins.
func (q *indexRequest) add(later *indexRequest) {
	q.refresh = q.refresh || later.refresh
	q.repos = later.repos
	q.progress = append(q.progress, later.progress...)
	q.contexts = append(q.contexts, later.contexts...)
}

// ctx returns the earliest caller context that is still live, so a caller
// that went away after queueing does not cancel the build for the others.
func (q *indexRequest) ctx() context.Context {
	for _, callerCtx := range q.contexts {
		if callerCtx.Err() == nil {
			return callerCtx
		}
	}
	return q.contexts[0]
}

func (q *indexRequest) report(done, total int, repo Repo, entries []Entry, err error) {
	for _, progress := range q.progress {
		progress(done, total, repo, entries, err)
	}
}

// Start makes sure the index is loaded and up to date. It loads the cache,
// then indexes in the background:
//   - all repositories when refresh is set, the cache is missing or stale
//     (stale rebuilds reuse cached checkouts, refresh re-fetches them),
//   - otherwise only repositories missing from the cache.
//
// Repositories that are no longer returned by Repos are dropped. When a build
// is already running, the request is queued and served right after it, and
// the running build's channel is returned. The channel is closed when the
// index is complete. progress, if not nil, is called for each repository
// indexed for this request.
func (x *Indexer) Start(ctx context.Context, refresh bool, progress Progress) <-chan struct{} {
	return x.start(ctx, refresh, progress).done
}

func (x *Indexer) start(ctx context.Context, refresh bool, progress Progress) *indexRun {
	request := &indexRequest{contexts: []context.Context{ctx}, refresh: refresh, repos: x.Repos()}
	if progress != nil {
		request.progress = []Progress{progress}
	}

	// Read the cache before taking the lock: decoding a large index must
	// not stall Snapshot.
	x.mu.Lock()
	loaded := x.index != nil
	x.mu.Unlock()
	var cached *Index
	if !loaded {
		loadedCache, _ := LoadIndexAny(x.Path, x.TTL)
		cached = loadedCache.Index
	}

	x.mu.Lock()
	defer x.mu.Unlock()
	if running := x.run; running != nil {
		if running.queued == nil {
			running.queued = request
		} else {
			running.queued.add(request)
		}
		return running
	}
	before := x.index
	x.useCached(cached, request.repos)
	todo, full := x.plan(request)
	if len(todo) == 0 && x.index == x.saved {
		// Only signal a change when there is one, so pollers do not redo
		// their work for nothing.
		if x.index != before || x.status.Err != nil {
			x.status = IndexStatus{Done: x.status.Done, Total: x.status.Total, Gen: x.status.Gen + 1}
		}
		finished := &indexRun{done: make(chan struct{}), index: x.index}
		close(finished.done)
		return finished
	}
	run := &indexRun{done: make(chan struct{})}
	x.run = run
	x.begin(len(todo))
	go x.build(run, request, todo, full)
	return run
}

// useCached sets x.index to cached, or to an empty, stale index without one,
// unless an index is already loaded. x.mu must be held.
func (x *Indexer) useCached(cached *Index, repos []Repo) {
	if x.index != nil {
		return
	}
	if cached == nil {
		x.index = NewIndex()
		x.index.BuiltAt = time.Time{} // never built: stale
		return
	}
	if cached.legacy {
		// cached is not published yet, so it may still change. It
		// differs from the file now, so it is saved.
		cached.finishLegacy(repos)
	} else {
		x.saved = cached
	}
	x.index = cached
}

// plan drops removed repositories and returns the ones to index. full is set
// when all of them are indexed and the result is stamped as freshly built.
// x.mu must be held.
func (x *Indexer) plan(request *indexRequest) (todo []Repo, full bool) {
	x.index = x.index.Retain(request.repos)
	if request.refresh || x.TTL > 0 && time.Since(x.index.BuiltAt) > x.TTL {
		return request.repos, true
	}
	return x.index.Missing(request.repos), false
}

// begin resets the status for a build of total repositories, or for only
// saving when total is 0. x.mu must be held.
func (x *Indexer) begin(total int) {
	x.status = IndexStatus{Building: true, Total: total, Gen: x.status.Gen + 1}
}

// build indexes todo and serves the requests queued meanwhile. With nothing
// to index, a round only saves the index, which changed without a build:
// repositories were dropped or an old cache was converted.
func (x *Indexer) build(run *indexRun, request *indexRequest, todo []Repo, full bool) {
	var err error
	for {
		if len(todo) > 0 {
			err = x.buildOnce(request, todo, full)
		} else {
			// Best-effort: the index in memory is complete either way, and
			// err keeps the outcome of an earlier round, such as a
			// cancellation.
			_ = x.save()
		}

		x.mu.Lock()
		if next, another := x.takeQueued(run); another {
			request, todo, full = next.request, next.todo, next.full
			x.mu.Unlock()
			continue
		}
		x.status.Building, x.status.Err = false, err
		x.status.Gen++
		run.index, run.err = x.index, err
		x.run = nil
		close(run.done)
		x.mu.Unlock()
		return
	}
}

// indexRound is the work of one build round: the request it serves, the
// repositories to index and whether that is all of them.
type indexRound struct {
	request *indexRequest
	todo    []Repo
	full    bool
}

// takeQueued takes the requests queued on run during a build round and plans
// them. another is set when they need another round, which has then begun.
// x.mu must be held.
func (x *Indexer) takeQueued(run *indexRun) (next indexRound, another bool) {
	if run.queued == nil {
		return indexRound{}, false
	}
	// Serve requests made during this build: they may want a re-fetch or
	// know about repositories added since it began.
	next.request, run.queued = run.queued, nil
	if next.todo, next.full = x.plan(next.request); len(next.todo) == 0 && x.index == x.saved {
		return next, false
	}
	x.begin(len(next.todo))
	return next, true
}

// buildOnce indexes repos into x.index and saves the result unless the
// request's context is cancelled.
func (x *Indexer) buildOnce(request *indexRequest, repos []Repo, full bool) error {
	ctx := request.ctx()
	started := time.Now().UTC()
	done := 0
	scanAll(ctx, x.Fetcher, repos, request.refresh, func(repo Repo, entries []Entry, err error) {
		done++
		if ctx.Err() == nil {
			x.mu.Lock()
			x.index = x.index.Merge(repo, entries, err)
			x.status.Done = done
			x.status.Gen++
			x.mu.Unlock()
		}
		request.report(done, len(repos), repo, entries, err)
	})

	// A cancelled build keeps its partial results in memory but is never
	// stamped as built, so the next Start completes it.
	if err := ctx.Err(); err != nil {
		return err
	}
	if full {
		x.mu.Lock()
		built := x.index.Clone()
		built.BuiltAt = started
		x.index = built
		x.mu.Unlock()
	}
	return x.save()
}

// save writes the current index to Path. Only the build goroutine saves, so
// writes never overlap, and published indexes are immutable, so the write
// needs no x.mu.
func (x *Indexer) save() error {
	x.mu.Lock()
	current := x.index
	x.mu.Unlock()
	err := current.Save(x.Path)
	x.mu.Lock()
	// Also after a failure, so a failing disk is not retried on every Start.
	x.saved = current
	x.mu.Unlock()
	return err
}

// Snapshot returns the current index (nil before the first Start) and status.
// The returned index must not be modified.
func (x *Indexer) Snapshot() (*Index, IndexStatus) {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.index, x.status
}

// Wait starts the indexer if needed and blocks until the index is complete.
func (x *Indexer) Wait(ctx context.Context, refresh bool, progress Progress) (*Index, error) {
	for {
		run := x.start(ctx, refresh, progress)
		select {
		case <-run.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		// The build may have been cancelled or timed out through another
		// caller's context; ours is still live, so start over.
		if isContextErr(run.err) && ctx.Err() == nil {
			continue
		}
		if run.err != nil {
			return nil, run.err
		}
		return run.index, nil
	}
}

func isContextErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
