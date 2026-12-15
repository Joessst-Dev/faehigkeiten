package source

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
)

// Version is a version of a skill found in the history of its SKILL.md.
type Version struct {
	// Version is the frontmatter version.
	Version string
	// Commit is the newest commit of the skill that still had this version.
	Commit string
	// Date is the commit time of Commit.
	Date time.Time
	// Latest is set on the version the tip of the ref declares. It is unset
	// everywhere when the skill no longer declares a version there.
	Latest bool
}

// history is a repository with the full history of one ref of a source.
type history struct {
	repo *git.Repository
	// prefix is the path of the source inside the repository, for local
	// directories below a repository root ("" otherwise).
	prefix string
	// ref is the followed branch or tag.
	ref string
	// unlock releases the lock on the cached clone; nil for local
	// repositories, which are not locked.
	unlock func()
}

// release releases the lock on the cached clone. It does nothing on a nil
// history and on local repositories.
func (h *history) release() {
	if h != nil && h.unlock != nil {
		h.unlock()
	}
}

// Versions lists the versions of the skill at the slash-separated path in the
// branch or tag ref of sourceURL, newest first. Every version maps to the
// newest commit that still declared it, so fixes made without a version bump
// are included. Commits without a parseable version are skipped. With refresh,
// the cached history is updated first; if that fails, the cached history is
// used.
func (m *Manager) Versions(ctx context.Context, sourceURL, ref, skillPath string, refresh bool) ([]Version, error) {
	sourceURL, err := Normalize(sourceURL)
	if err != nil {
		return nil, err
	}
	repoHistory, err := m.history(ctx, sourceURL, ref, refresh, false)
	if err != nil {
		return nil, err
	}
	defer repoHistory.release()
	return repoHistory.versions(skillPath)
}

// FetchCommit makes the skill at the slash-separated path skillPath of commit
// in the branch or tag ref of sourceURL available on disk. Only the skill's
// directory is written, once per commit and skill, into a cache directory that
// is reused afterwards; the returned checkout's Dir is the repository root of
// that tree. Symbolic links are not written.
func (m *Manager) FetchCommit(ctx context.Context, sourceURL, ref, commit, skillPath string) (*Checkout, error) {
	sourceURL, err := Normalize(sourceURL)
	if err != nil {
		return nil, err
	}
	if !plumbing.IsHash(commit) {
		return nil, fmt.Errorf("invalid commit %q", commit)
	}
	dir := m.cachePath(sourceURL, commit+":"+skillPath+":licenses")
	// Trees cached under the old key lack the repository's license files.
	// They are replaced, but still used when the history is unavailable.
	legacy := m.cachePath(sourceURL, commit+":"+skillPath)
	remote := !IsLocal(sourceURL) && ref != ""
	if remote {
		// Cached trees need no history; only the ref has to be known.
		if _, err := os.Stat(dir); err == nil {
			os.RemoveAll(legacy)
			return &Checkout{URL: sourceURL, Ref: ref, Commit: commit, Dir: dir}, nil
		}
	}
	repoHistory, err := m.history(ctx, sourceURL, ref, false, true)
	if err != nil {
		if _, statErr := os.Stat(legacy); remote && statErr == nil {
			return &Checkout{URL: sourceURL, Ref: ref, Commit: commit, Dir: legacy}, nil
		}
		return nil, err
	}
	// repoHistory is replaced when the history is refreshed below.
	defer func() { repoHistory.release() }()
	checkout := &Checkout{URL: sourceURL, Ref: repoHistory.ref, Commit: commit, Dir: filepath.Join(dir, filepath.FromSlash(repoHistory.prefix))}
	if _, err := os.Stat(dir); err == nil {
		os.RemoveAll(legacy)
		return checkout, nil
	}
	commitObject, err := repoHistory.repo.CommitObject(plumbing.NewHash(commit))
	if errors.Is(err, plumbing.ErrObjectNotFound) && !IsLocal(sourceURL) {
		// The commit may be newer than the cached history.
		repoHistory.release()
		if repoHistory, err = m.history(ctx, sourceURL, ref, true, true); err != nil {
			return nil, err
		}
		commitObject, err = repoHistory.repo.CommitObject(plumbing.NewHash(commit))
	}
	if err != nil {
		return nil, fmt.Errorf("commit %s of %s: %w", commit, DisplayName(sourceURL), err)
	}
	if err := writeTree(commitObject, path.Join(repoHistory.prefix, skillPath), repoHistory.prefix, dir); err != nil {
		return nil, err
	}
	os.RemoveAll(legacy)
	return checkout, nil
}

// history opens the full history of ref. Local directories use their own
// repository; remote sources keep a bare clone in the cache, which is updated
// when refresh is set. Callers that only read known commits pass anyBranch,
// so local repositories may have another branch checked out. The caller
// releases the clone with release.
func (m *Manager) history(ctx context.Context, sourceURL, ref string, refresh, anyBranch bool) (*history, error) {
	if IsLocal(sourceURL) {
		return localHistory(sourceURL, ref, anyBranch)
	}
	dir := m.cachePath(sourceURL, ref) + ".history"
	if ref != "" {
		// Pins record the branch they got (e.g. "main") even when they read
		// the default branch; reuse that history instead of cloning it again.
		defaultDir := m.cachePath(sourceURL, "") + ".history"
		unlockDefault := m.lock(defaultDir)
		if defaultHistory, err := openHistory(defaultDir, ""); err == nil && defaultHistory.ref == ref {
			dir = defaultDir
		}
		unlockDefault()
	}
	unlock := m.lock(dir)
	repoHistory, err := openHistory(dir, ref)
	if err == nil && refresh {
		if err := fetchHistory(ctx, repoHistory.repo); isAuthErr(err) {
			unlock()
			return nil, fmt.Errorf("update %s: %w", sourceURL, err)
		}
		// Other failures (e.g. being offline) keep the cached history; a
		// fresh clone would most likely fail the same way.
	}
	if err != nil {
		// Missing or broken; clone it again.
		if err := cloneInto(ctx, sourceURL, ref, dir, true, 0); err != nil {
			unlock()
			return nil, err
		}
		if repoHistory, err = openHistory(dir, ref); err != nil {
			unlock()
			return nil, err
		}
	}
	repoHistory.unlock = unlock
	return repoHistory, nil
}

func openHistory(dir, ref string) (*history, error) {
	repo, err := git.PlainOpen(dir)
	if err != nil {
		return nil, err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, err
	}
	return &history{repo: repo, ref: headRef(head, ref)}, nil
}

// fetchHistory updates the branch of a bare history clone. Tags are not
// updated.
func fetchHistory(ctx context.Context, repo *git.Repository) error {
	head, err := repo.Head()
	if err != nil {
		return err
	}
	if !head.Name().IsBranch() {
		return nil
	}
	return fetchRefSpec(ctx, repo, "+"+head.Name().String()+":"+head.Name().String(), 0)
}

// localHistory opens the repository containing the local directory sourceURL.
// Unless anyBranch is set, ref must be its checked-out branch.
func localHistory(sourceURL, ref string, anyBranch bool) (*history, error) {
	repo, err := git.PlainOpenWithOptions(sourceURL, &git.PlainOpenOptions{DetectDotGit: true})
	if err != nil {
		return nil, fmt.Errorf("%s is not a git repository, so it has no version history", sourceURL)
	}
	head, err := repo.Head()
	if err != nil {
		return nil, err
	}
	if ref != "" && ref != head.Name().Short() && !anyBranch {
		return nil, fmt.Errorf("%s has %s checked out, not %s", sourceURL, head.Name().Short(), ref)
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(worktree.Filesystem.Root())
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(sourceURL)
	if err != nil {
		return nil, err
	}
	relativePath, err := filepath.Rel(root, dir)
	if err != nil {
		return nil, err
	}
	repoHistory := &history{repo: repo, ref: head.Name().Short()}
	if ref != "" {
		repoHistory.ref = ref
	}
	if relativePath != "." {
		repoHistory.prefix = filepath.ToSlash(relativePath)
	}
	return repoHistory, nil
}

func (h *history) versions(skillPath string) ([]Version, error) {
	dir := path.Join(h.prefix, skillPath)
	if dir == "." {
		dir = ""
	}
	file := path.Join(dir, skill.FileName)
	head, err := h.repo.Head()
	if err != nil {
		return nil, err
	}
	tip := ""
	if tipCommit, err := h.repo.CommitObject(head.Hash()); err == nil {
		tip = fileVersion(tipCommit, file)
	}
	commits, err := h.repo.Log(&git.LogOptions{
		From: head.Hash(),
		// Newest first also across merges, so every version maps to its
		// newest commit.
		Order: git.LogOrderCommitterTime,
		PathFilter: func(changedPath string) bool {
			return dir == "" || strings.HasPrefix(changedPath, dir+"/")
		},
	})
	if err != nil {
		return nil, err
	}
	defer commits.Close()

	var out []Version
	seen := map[string]bool{}
	err = commits.ForEach(func(commit *object.Commit) error {
		version := fileVersion(commit, file)
		if version == "" || seen[version] {
			return nil
		}
		seen[version] = true
		out = append(out, Version{Version: version, Commit: commit.Hash.String(), Date: commit.Committer.When, Latest: version == tip})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// fileVersion returns the version declared by the SKILL.md file of commit,
// or "" when it is missing, unparseable or has no version.
func fileVersion(commit *object.Commit, file string) string {
	skillFile, err := commit.File(file)
	if err != nil {
		return ""
	}
	content, err := skillFile.Contents()
	if err != nil {
		return ""
	}
	parsed, err := skill.Parse([]byte(content))
	if err != nil {
		return ""
	}
	return parsed.Version
}

// writeTree writes the files below the slash-separated directory subtree of
// commit ("" or "." for all) into dir, keeping their paths relative to the
// repository root. The license files directly in the directory licenses are
// written too, so the license of a skill without its own can be found. The
// directory is created atomically.
func writeTree(commit *object.Commit, subtree, licenses, dir string) error {
	root, err := commit.Tree()
	if err != nil {
		return err
	}
	tree := root
	if subtree = path.Clean(subtree); subtree == "." {
		subtree = ""
	}
	if subtree != "" {
		if tree, err = tree.Tree(subtree); err != nil {
			return fmt.Errorf("%s at commit %s: %w", subtree, commit.Hash, err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	tempDir, err := os.MkdirTemp(filepath.Dir(dir), "."+filepath.Base(dir)+".tmp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)
	err = tree.Files().ForEach(func(file *object.File) error {
		if !isPlainFileMode(file.Mode) {
			// Symlinks could point anywhere and are not installed anyway.
			return nil
		}
		name := path.Join(subtree, file.Name)
		if !filepath.IsLocal(filepath.FromSlash(name)) {
			return fmt.Errorf("refusing unsafe path %q in commit %s", name, commit.Hash)
		}
		return writeBlob(file, filepath.Join(tempDir, filepath.FromSlash(name)))
	})
	if err != nil {
		return err
	}
	if licenses = path.Clean(licenses); licenses != path.Clean(subtree) {
		if err := writeLicenses(commit, root, licenses, tempDir); err != nil {
			return err
		}
	}
	if err := os.Rename(tempDir, dir); err != nil {
		if _, statErr := os.Stat(dir); statErr == nil {
			// Another process wrote the same commit first.
			return nil
		}
		return err
	}
	return nil
}

// writeLicenses writes the license files directly in the directory dir of
// commit below tempDir.
func writeLicenses(commit *object.Commit, root *object.Tree, dir, tempDir string) error {
	tree := root
	if dir != "." {
		var err error
		if tree, err = root.Tree(dir); err != nil {
			// The source directory itself is missing; nothing to add.
			return nil
		}
	}
	for _, entry := range tree.Entries {
		if !isPlainFileMode(entry.Mode) || !skill.IsLicenseFile(entry.Name) {
			continue
		}
		file, err := tree.TreeEntryFile(&entry)
		if err != nil {
			return fmt.Errorf("%s at commit %s: %w", path.Join(dir, entry.Name), commit.Hash, err)
		}
		name := filepath.Join(tempDir, filepath.FromSlash(path.Join(dir, entry.Name)))
		if err := writeBlob(file, name); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

// isPlainFileMode reports whether mode is a regular or executable file, as
// opposed to e.g. a symlink or submodule.
func isPlainFileMode(mode filemode.FileMode) bool {
	return mode == filemode.Regular || mode == filemode.Executable
}

func writeBlob(file *object.File, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if file.Mode == filemode.Executable {
		mode = 0o755
	}
	reader, err := file.Reader()
	if err != nil {
		return err
	}
	defer reader.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, reader); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
