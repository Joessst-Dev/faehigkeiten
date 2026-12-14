package source

import "context"

// Clone and Pull expose the git operations for sources that Fetch refuses,
// such as the plain-HTTP test server.
var (
	Clone = func(ctx context.Context, sourceURL, ref, dir string) error {
		return cloneRepo(ctx, sourceURL, ref, dir, false, 1)
	}
	Pull = pull
)

// CachePath exposes where sources and commit trees are cached.
func (m *Manager) CachePath(sourceURL, ref string) string { return m.cachePath(sourceURL, ref) }
