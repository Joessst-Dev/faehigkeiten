package app

import "context"

// Counts reports how many repositories r loaded and directories it hashed.
func (r *Resolver) Counts() (loads, hashes int) { return r.sources.loads.len(), r.hashes.len() }

func (c *memo[V]) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Memo exposes the Resolver's cache to tests.
type Memo = memo[string]

func (c *memo[V]) Get(ctx context.Context, key string, compute func() (V, error)) (V, error) {
	return c.get(ctx, key, compute)
}

// CountedCheck is the outcome of CheckBundleDirFetches: the check and how
// many sources it fetched.
type CountedCheck struct {
	BundleCheck
	Fetched int
}

// CheckBundleDirFetches is CheckBundleDir, and also reports how many sources
// it fetched.
func (a *App) CheckBundleDirFetches(ctx context.Context, bundleDir *BundleDir, offline bool) (CountedCheck, error) {
	bundleExpander := a.newExpander(ctx, !offline, offline)
	check, err := a.checkBundleDir(ctx, bundleExpander, bundleDir, offline)
	return CountedCheck{BundleCheck: check, Fetched: int(bundleExpander.sources.fetched.Load())}, err
}

// SourceKeyOf exposes the key of a source in a sourceCache.
var SourceKeyOf = sourceKeyOf
