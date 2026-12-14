// Package source fetches skill repositories into a local cache.
package source

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
)

// Checkout is a skill repository available on disk.
type Checkout struct {
	// URL is the normalized source location.
	URL string
	// Ref is the branch or tag that was checked out ("" for plain directories).
	Ref string
	// Commit is the checked out commit hash ("" for plain directories).
	Commit string
	// Dir is the root of the working tree.
	Dir string
}

var shorthand = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// Normalize turns user input into a source location: "owner/repo" and
// "github.com/owner/repo" become GitHub HTTPS URLs, existing local
// directories become absolute paths, other URLs are kept as-is.
func Normalize(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", errors.New("empty source")
	}
	if IsFileURL(trimmed) {
		return trimmed, nil
	}
	if err := checkSecure(input, trimmed); err != nil {
		return "", err
	}
	if fileInfo, err := os.Stat(trimmed); err == nil && fileInfo.IsDir() {
		return filepath.Abs(trimmed)
	}
	return normalizeRemote(input, trimmed)
}

// NormalizeRemote is Normalize for sources that must not be on this machine,
// such as those named by a file fetched from elsewhere: it never looks at the
// file system, and refuses absolute paths and file:// URLs.
func NormalizeRemote(input string) (string, error) {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return "", errors.New("empty source")
	}
	if err := checkSecure(input, trimmed); err != nil {
		return "", err
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") {
		return "", fmt.Errorf("refusing local source %q here: use owner/repo or a git URL", input)
	}
	// go-git reads the scheme ignoring case, so FILE:// is a local clone
	// too: only the remote schemes are allowed, besides git@host:path.
	if scheme, _, ok := strings.Cut(trimmed, "://"); ok {
		switch strings.ToLower(scheme) {
		case "https", "ssh":
		case "file":
			return "", fmt.Errorf("refusing local source %q here: use owner/repo or a git URL", input)
		default:
			return "", fmt.Errorf("refusing source %q here: use owner/repo, https:// or ssh", input)
		}
	}
	// Only the scp form git@host:path: without the colon, git (and this
	// package's Normalize, which Fetch applies again) reads a path.
	if rest, ok := strings.CutPrefix(trimmed, "git@"); ok {
		if host, path, ok := strings.Cut(rest, ":"); !ok || host == "" || path == "" || strings.Contains(host, "/") {
			return "", fmt.Errorf("refusing source %q here: write it as git@host:path", input)
		}
	}
	return normalizeRemote(input, trimmed)
}

// IsFileURL reports whether location is a file:// URL, ignoring the case of
// the scheme as git does.
func IsFileURL(location string) bool {
	return len(location) >= len("file://") && strings.EqualFold(location[:len("file://")], "file://")
}

// IsShorthand reports whether input has the owner/repo form of a GitHub
// repository.
func IsShorthand(input string) bool { return shorthand.MatchString(strings.TrimSpace(input)) }

func checkSecure(input, trimmed string) error {
	if lower := strings.ToLower(trimmed); strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "git://") {
		return fmt.Errorf("refusing insecure source %q: use https:// or ssh", input)
	}
	return nil
}

// normalizeRemote normalizes trimmed, the trimmed input, as a git URL or
// GitHub shorthand.
func normalizeRemote(input, trimmed string) (string, error) {
	if strings.HasPrefix(trimmed, "git@") || strings.Contains(trimmed, "://") {
		return strings.TrimSuffix(trimmed, "/"), nil
	}
	if strings.HasPrefix(trimmed, "github.com/") {
		return "https://" + strings.TrimSuffix(trimmed, ".git"), nil
	}
	if shorthand.MatchString(trimmed) {
		return "https://github.com/" + strings.TrimSuffix(trimmed, ".git"), nil
	}
	return "", fmt.Errorf("unrecognized source %q (use owner/repo, a git URL or a local directory)", input)
}

// ShortCommit abbreviates a commit hash to seven characters.
func ShortCommit(commit string) string { return commit[:min(7, len(commit))] }

// IsLocal reports whether a normalized source is a directory on disk.
func IsLocal(sourceURL string) bool {
	return filepath.IsAbs(sourceURL) && !strings.Contains(sourceURL, "://")
}

// DisplayName returns a short human-readable name like "owner/repo".
func DisplayName(sourceURL string) string {
	if IsLocal(sourceURL) {
		return filepath.Base(sourceURL)
	}
	name := strings.TrimSuffix(sourceURL, ".git")
	if strings.HasPrefix(name, "git@") {
		if _, after, ok := strings.Cut(name, ":"); ok {
			return after
		}
	}
	if parsed, err := url.Parse(name); err == nil && parsed.Path != "" {
		return strings.Trim(parsed.Path, "/")
	}
	return name
}

// Manager clones and refreshes repositories below a cache directory.
type Manager struct {
	CacheDir string

	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

// NewManager returns a Manager storing clones below cacheDir/repos.
func NewManager(cacheDir string) *Manager {
	return &Manager{CacheDir: cacheDir, locks: map[string]*sync.Mutex{}}
}

func (m *Manager) lock(key string) func() {
	m.mu.Lock()
	keyLock, ok := m.locks[key]
	if !ok {
		keyLock = &sync.Mutex{}
		m.locks[key] = keyLock
	}
	m.mu.Unlock()
	keyLock.Lock()
	return keyLock.Unlock
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func (m *Manager) cachePath(sourceURL, ref string) string {
	// The readable part may collide (a/b vs a_b); the hash keeps keys unique.
	sum := sha256.Sum256([]byte(sourceURL + "\x00" + ref))
	key := unsafeChars.ReplaceAllString(strings.TrimPrefix(sourceURL, "https://"), "_")
	if ref != "" {
		key += "@" + unsafeChars.ReplaceAllString(ref, "_")
	}
	return filepath.Join(m.CacheDir, "repos", key+"-"+hex.EncodeToString(sum[:4]))
}

// Fetch makes sourceURL available on disk. Plain local directories are used in
// place. Git sources are shallow-cloned into the cache; an existing clone is
// reused as is, or updated to the latest commit when refresh is set (falling
// back to a fresh clone if the update fails).
func (m *Manager) Fetch(ctx context.Context, sourceURL, ref string, refresh bool) (*Checkout, error) {
	sourceURL, err := Normalize(sourceURL)
	if err != nil {
		return nil, err
	}
	if IsLocal(sourceURL) {
		return localCheckout(sourceURL)
	}
	dir := m.cachePath(sourceURL, ref)
	if ref != "" {
		// Installs record the branch they got (e.g. "main") even when they
		// fetched the default branch; reuse that clone instead of cloning the
		// same branch a second time under its name.
		defaultDir := m.cachePath(sourceURL, "")
		if checkout, err := openCheckout(sourceURL, defaultDir, ""); err == nil && checkout.Ref == ref {
			dir = defaultDir
		}
	}
	defer m.lock(dir)()

	if checkout, err := openCheckout(sourceURL, dir, ref); err == nil {
		if !refresh {
			return checkout, nil
		}
		err := pull(ctx, dir)
		if err == nil {
			return openCheckout(sourceURL, dir, ref)
		}
		if isAuthErr(err) {
			// A fresh clone would be rejected the same way.
			return nil, fmt.Errorf("update %s: %w", sourceURL, err)
		}
		// Fall back to a fresh clone if the incremental update failed.
	}
	if err := cloneInto(ctx, sourceURL, ref, dir, false, 1); err != nil {
		return nil, err
	}
	return openCheckout(sourceURL, dir, ref)
}

// pull updates a shallow single-branch clone to the latest commit of its
// branch. Detached checkouts (tags) are not updated and report an error so
// the caller re-clones.
func pull(ctx context.Context, dir string) error {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return err
	}
	head, err := repo.Head()
	if err != nil {
		return err
	}
	if !head.Name().IsBranch() {
		return errors.New("not on a branch")
	}
	branch := head.Name().Short()
	remoteRef := plumbing.NewRemoteReferenceName("origin", branch)
	if err := fetchRefSpec(ctx, repo, "+"+head.Name().String()+":"+remoteRef.String(), 1); err != nil {
		return err
	}
	ref, err := repo.Reference(remoteRef, true)
	if err != nil {
		return err
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err := worktree.Reset(&git.ResetOptions{Commit: ref.Hash(), Mode: git.HardReset}); err != nil {
		return err
	}
	// Remove files that upstream deleted but the reset left behind.
	return worktree.Clean(&git.CleanOptions{Dir: true})
}

// fetchRefSpec fetches refSpec from the clone's origin remote. A depth of 0
// fetches the full history.
func fetchRefSpec(ctx context.Context, repo *git.Repository, refSpec string, depth int) error {
	return newAuthenticator(ctx, remoteURL(repo)).run(func(auth transport.AuthMethod) error {
		err := repo.FetchContext(ctx, &git.FetchOptions{
			RefSpecs: []config.RefSpec{config.RefSpec(refSpec)},
			Depth:    depth,
			Tags:     git.NoTags,
			Force:    true,
			Auth:     auth,
		})
		if errors.Is(err, git.NoErrAlreadyUpToDate) {
			return nil
		}
		return err
	})
}

// cloneInto clones ref of sourceURL into a temp dir next to dir and then
// replaces dir with it.
func cloneInto(ctx context.Context, sourceURL, ref, dir string, bare bool, depth int) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	// A unique temp dir keeps concurrent processes from clobbering each other.
	tempDir, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	if err := cloneRepo(ctx, sourceURL, ref, tempDir, bare, depth); err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	return os.Rename(tempDir, dir)
}

// cloneRepo clones the branch or tag ref (the default branch when empty) of
// sourceURL into dir. A depth of 0 fetches the full history.
func cloneRepo(ctx context.Context, sourceURL, ref, dir string, bare bool, depth int) error {
	// The branch and tag attempts share credentials, so they are looked up once.
	sourceAuth := newAuthenticator(ctx, sourceURL)
	cloneRef := func(name plumbing.ReferenceName) error {
		return sourceAuth.run(func(auth transport.AuthMethod) error {
			_ = os.RemoveAll(dir)
			_, err := git.PlainCloneContext(ctx, dir, bare, &git.CloneOptions{
				URL: sourceURL, Auth: auth, ReferenceName: name, Depth: depth, SingleBranch: true, Tags: git.NoTags,
			})
			return err
		})
	}
	if ref == "" {
		return wrapCloneErr(sourceURL, cloneRef(""))
	}
	err := cloneRef(plumbing.NewBranchReferenceName(ref))
	if !errors.Is(err, git.NoMatchingRefSpecError{}) {
		return wrapCloneErr(sourceURL, err)
	}
	if err := cloneRef(plumbing.NewTagReferenceName(ref)); err != nil {
		if errors.Is(err, git.NoMatchingRefSpecError{}) {
			return wrapCloneErr(sourceURL, fmt.Errorf("ref %q not found", ref))
		}
		return wrapCloneErr(sourceURL, err)
	}
	return nil
}

// remoteURL returns the URL of the clone's origin remote.
func remoteURL(repo *git.Repository) string {
	remote, err := repo.Remote("origin")
	if err != nil || len(remote.Config().URLs) == 0 {
		return ""
	}
	return remote.Config().URLs[0]
}

func wrapCloneErr(sourceURL string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("clone %s: %w", sourceURL, err)
}

// SkillDir returns the directory at the slash-separated path relativePath
// inside the checkout. It fails when the path resolves outside the checkout,
// e.g. through a symlink committed to the repository.
func (c *Checkout) SkillDir(relativePath string) (string, error) {
	dir := filepath.Join(c.Dir, filepath.FromSlash(relativePath))
	root, err := filepath.EvalSymlinks(c.Dir)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if relative, err := filepath.Rel(root, resolved); err != nil || (relative != "." && !filepath.IsLocal(relative)) {
		return "", fmt.Errorf("%s points outside of %s", relativePath, DisplayName(c.URL))
	}
	return dir, nil
}

// openCheckout describes the clone at dir. Tag clones have a detached HEAD,
// so they report the requested ref instead of "HEAD".
func openCheckout(sourceURL, dir, ref string) (*Checkout, error) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return nil, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, err
	}
	return &Checkout{URL: sourceURL, Ref: headRef(head, ref), Commit: head.Hash().String(), Dir: dir}, nil
}

// headRef names the checked out ref: the requested ref for a detached HEAD
// (tag clones), otherwise HEAD's branch.
func headRef(head *plumbing.Reference, ref string) string {
	if !head.Name().IsBranch() && ref != "" {
		return ref
	}
	return head.Name().Short()
}

// localCheckout uses a local directory in place, recording git metadata when
// the directory is a repository.
func localCheckout(dir string) (*Checkout, error) {
	checkout := &Checkout{URL: dir, Dir: dir}
	repo, err := git.PlainOpenWithOptions(dir, &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return checkout, nil
	}
	if head, err := repo.Head(); err == nil {
		checkout.Ref = head.Name().Short()
		checkout.Commit = head.Hash().String()
	}
	return checkout, nil
}
