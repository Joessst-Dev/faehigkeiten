package app

import "context"

// Counts reports how many repositories r loaded and directories it hashed.
func (r *Resolver) Counts() (loads, hashes int) { return r.src.loads.len(), r.hashes.len() }

func (c *memo[V]) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.m)
}

// Memo exposes the Resolver's cache to tests.
type Memo = memo[string]

func (c *memo[V]) Get(ctx context.Context, key string, fn func() (V, error)) (V, error) {
	return c.get(ctx, key, fn)
}

// CheckBundleDirFetches is CheckBundleDir, and also reports how many sources
// it fetched.
func (a *App) CheckBundleDirFetches(ctx context.Context, d *BundleDir, offline bool) ([]Problem, int, error) {
	_, problems, src, err := a.checkBundleDir(ctx, d, offline)
	return problems, int(src.fetched.Load()), err
}

// SourceKeyOf exposes the key of a source in a sourceCache.
var SourceKeyOf = sourceKeyOf
