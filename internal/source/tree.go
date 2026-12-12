package source

import (
	"path"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// TreeHash returns the git tree hash of the directory at the slash-separated
// path skillPath in the commit of co ("" for the root), as the skills CLI
// records it for global installations. It reads the clone of co, or the
// cached clones and history of its source when co.Dir is empty, and never
// fetches; it returns "" when none has the commit, and for local sources.
func (m *Manager) TreeHash(co *Checkout, skillPath string) string {
	if co == nil || IsLocal(co.URL) || !plumbing.IsHash(co.Commit) {
		return ""
	}
	dirs := []string{
		co.Dir,
		m.cachePath(co.URL, co.Ref), m.cachePath(co.URL, ""),
		m.cachePath(co.URL, co.Ref) + ".history", m.cachePath(co.URL, "") + ".history",
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		repo, err := git.PlainOpen(dir)
		if err != nil {
			continue
		}
		if h := treeHash(repo, co.Commit, skillPath); h != "" {
			return h
		}
	}
	return ""
}

func treeHash(repo *git.Repository, commit, skillPath string) string {
	c, err := repo.CommitObject(plumbing.NewHash(commit))
	if err != nil {
		return ""
	}
	tree, err := c.Tree()
	if err != nil {
		return ""
	}
	if p := strings.Trim(path.Clean("/"+skillPath), "/"); p != "" {
		if tree, err = tree.Tree(p); err != nil {
			return ""
		}
	}
	return tree.Hash.String()
}
