// Package testutil contains helpers shared by the test suites.
package testutil

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// WriteFiles creates every file in files (slash-separated relative path → content) below root.
func WriteFiles(root string, files map[string]string) error {
	for relativePath, content := range files {
		path := filepath.Join(root, filepath.FromSlash(relativePath))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// FileURL returns a file:// URL for a local path, including Windows drive paths.
func FileURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return "file://" + slashed
}

// SkillMD renders a SKILL.md with the given name, description and optional version.
func SkillMD(name, description, version string) string {
	content := "---\nname: " + name + "\ndescription: " + description + "\n"
	if version != "" {
		content += "version: " + version + "\n"
	}
	return content + "---\n\n# " + name + "\n"
}

// InitRepo creates a git repository at dir containing files and commits them.
func InitRepo(dir string, files map[string]string) (*git.Repository, error) {
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		return nil, err
	}
	return repo, Commit(repo, dir, files, "initial")
}

// Commit writes files into the worktree at dir and commits all changes.
func Commit(repo *git.Repository, dir string, files map[string]string, message string) error {
	if err := WriteFiles(dir, files); err != nil {
		return err
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return err
	}
	if err := worktree.AddWithOptions(&git.AddOptions{All: true}); err != nil {
		return err
	}
	_, err = worktree.Commit(message, &git.CommitOptions{
		Author: &object.Signature{Name: "test", Email: "test@example.com", When: time.Now()},
	})
	return err
}

// SeedIndex adds repos (typically local directories) to appConfig, saves it, and
// stores their skill index in cacheDir. The builtin repositories are marked
// as indexed, so lookups never reach them.
func SeedIndex(appConfig *config.Config, cacheDir string, repos ...registry.Repo) error {
	for _, repo := range repos {
		appConfig.AddRepo(config.Repo{Name: repo.Name, URL: repo.URL, Ref: repo.Ref})
	}
	if err := appConfig.Save(); err != nil {
		return err
	}
	index := registry.Build(context.Background(), source.NewManager(cacheDir), repos, false, nil)
	index = index.WithScanned(registry.Builtin()...)
	return index.Save(registry.IndexPath(cacheDir))
}
