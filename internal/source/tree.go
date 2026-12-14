package source

import (
	"path"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
)

// TreeHash returns the git tree hash of the directory at the slash-separated
// path skillPath in the commit of checkout ("" for the root), as the skills
// CLI records it for global installations. It reads the clone of checkout, or
// the cached clones and history of its source when checkout.Dir is empty, and
// never fetches; it returns "" when none has the commit, and for local
// sources.
func (m *Manager) TreeHash(checkout *Checkout, skillPath string) string {
	if checkout == nil || IsLocal(checkout.URL) || !plumbing.IsHash(checkout.Commit) {
		return ""
	}
	dirs := []string{
		checkout.Dir,
		m.cachePath(checkout.URL, checkout.Ref), m.cachePath(checkout.URL, ""),
		m.cachePath(checkout.URL, checkout.Ref) + ".history", m.cachePath(checkout.URL, "") + ".history",
	}
	for _, dir := range dirs {
		if dir == "" {
			continue
		}
		repo, err := git.PlainOpen(dir)
		if err != nil {
			continue
		}
		if hash := treeHash(repo, checkout.Commit, skillPath); hash != "" {
			return hash
		}
	}
	return ""
}

func treeHash(repo *git.Repository, commit, skillPath string) string {
	commitObject, err := repo.CommitObject(plumbing.NewHash(commit))
	if err != nil {
		return ""
	}
	tree, err := commitObject.Tree()
	if err != nil {
		return ""
	}
	if dir := strings.Trim(path.Clean("/"+skillPath), "/"); dir != "" {
		if tree, err = tree.Tree(dir); err != nil {
			return ""
		}
	}
	return tree.Hash.String()
}
