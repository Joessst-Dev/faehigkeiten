// Package app wires configuration, sources, agents and lockfiles together for
// the CLI and the TUI.
package app

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/Joessst-Dev/faehigkeiten/internal/agent"
	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/registry"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// App holds the shared services.
type App struct {
	Config    *config.Config
	Agents    *agent.Registry
	Sources   *source.Manager
	Remote    *registry.RemoteSearch
	ConfigDir string
	CacheDir  string
	Home      string

	indexerOnce sync.Once
	indexer     *registry.Indexer
}

// New loads configuration and resolves state directories.
func New() (*App, error) {
	appConfig, err := config.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	configDir, err := config.Dir()
	if err != nil {
		return nil, err
	}
	cacheDir, err := config.CacheDir()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return &App{
		Config:    appConfig,
		Agents:    agent.NewRegistry(appConfig),
		Sources:   source.NewManager(cacheDir),
		Remote:    registry.NewRemoteSearch(),
		ConfigDir: configDir,
		CacheDir:  cacheDir,
		Home:      home,
	}, nil
}

// Target builds an install target. For project scope, projectDir defaults to
// the git root of the working directory.
func (a *App) Target(scope agent.Scope, projectDir string) (install.Target, error) {
	target := install.Target{Scope: scope, Home: a.Home}
	if scope == agent.ScopeProject {
		root, err := ProjectRoot(projectDir)
		if err != nil {
			return target, err
		}
		target.ProjectRoot = root
	}
	return target, nil
}

// Installer loads the lockfile for target and returns an installer for it.
func (a *App) Installer(target install.Target) (*install.Installer, error) {
	lockPath, err := lock.PathFor(target.Scope, target.ProjectRoot, a.ConfigDir)
	if err != nil {
		return nil, err
	}
	lockfile, err := lock.Load(lockPath)
	if err != nil {
		return nil, err
	}
	installer := &install.Installer{Target: target, Lock: lockfile, Registry: a.Agents}
	shared, err := installer.AttachShared(install.SharedPath(target), a.DefaultAgents(target))
	if err != nil {
		return nil, err
	}
	if shared != nil {
		shared.TreeHash = a.Sources.TreeHash
	}
	return installer, nil
}

// DefaultAgents returns the agents to preselect: the configured defaults,
// otherwise agents detected in the target, otherwise Claude Code.
func (a *App) DefaultAgents(target install.Target) []string {
	if ids := a.Config.DefaultAgentList(); len(ids) > 0 {
		return ids
	}
	if ids := a.Agents.Detect(target.Scope, target.ProjectRoot, target.Home); len(ids) > 0 {
		return ids
	}
	return []string{"claude-code"}
}

// Repos returns user and builtin repositories. It is safe to call from
// background tasks while the configuration's repositories change.
func (a *App) Repos() []registry.Repo { return registry.Repos(a.Config) }

// Indexer returns the shared background indexer.
func (a *App) Indexer() *registry.Indexer {
	a.indexerOnce.Do(func() {
		a.indexer = &registry.Indexer{
			Fetcher: a.Sources,
			Path:    registry.IndexPath(a.CacheDir),
			Repos:   a.Repos,
			TTL:     registry.DefaultTTL,
		}
	})
	return a.indexer
}

// Index returns the skill index, waiting for it to be built or updated when
// it is missing, stale, lacks configured repositories or refresh is set.
func (a *App) Index(ctx context.Context, refresh bool, progress registry.Progress) (*registry.Index, error) {
	return a.Indexer().Wait(ctx, refresh, progress)
}

// LoadedSource is a fetched source and the skills discovered in it.
type LoadedSource struct {
	Checkout *source.Checkout
	Skills   []skill.Skill
	// Invalid are the skills whose SKILL.md frontmatter could not be parsed.
	Invalid []skill.Invalid
}

// Load fetches a source and discovers its skills.
func (a *App) Load(ctx context.Context, sourceURL, ref string, refresh bool) (LoadedSource, error) {
	checkout, err := a.Sources.Fetch(ctx, sourceURL, ref, refresh)
	if err != nil {
		return LoadedSource{}, err
	}
	discovered, err := skill.Discover(checkout.Dir)
	if err != nil {
		return LoadedSource{}, err
	}
	return LoadedSource{Checkout: checkout, Skills: discovered.Skills, Invalid: discovered.Invalid}, nil
}

// FoundSkill is a skill and the checkout of its source it was found in.
type FoundSkill struct {
	Checkout *source.Checkout
	Skill    skill.Skill
}

// Versions lists the versions of the skill at path in the branch or tag ref
// of sourceURL, newest first. Refresh updates the cached history first.
func (a *App) Versions(ctx context.Context, sourceURL, ref, path string, refresh bool) ([]source.Version, error) {
	versions, err := a.Sources.Versions(ctx, sourceURL, ref, path, refresh)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		return nil, fmt.Errorf("skill at %s has no versions in its history", path)
	}
	return versions, nil
}

// loadVersion fetches the skill at path of sourceURL as it was at version.
// Refresh updates the cached history first; installing several versions from
// one source only needs to do that once.
func (a *App) loadVersion(ctx context.Context, sourceURL, ref, path, version string, refresh bool) (FoundSkill, error) {
	versions, err := a.Versions(ctx, sourceURL, ref, path, refresh)
	if err != nil {
		return FoundSkill{}, err
	}
	index := slices.IndexFunc(versions, func(candidate source.Version) bool { return candidate.Version == version })
	if index < 0 {
		known := make([]string, len(versions))
		for i, available := range versions {
			known[i] = available.Version
		}
		return FoundSkill{}, fmt.Errorf("version %s of %s not found (available: %s)", version, path, strings.Join(known, ", "))
	}
	return a.LoadCommit(ctx, sourceURL, ref, path, versions[index].Commit)
}

// LoadCommit fetches the skill at path of sourceURL as it was at commit.
func (a *App) LoadCommit(ctx context.Context, sourceURL, ref, path, commit string) (FoundSkill, error) {
	checkout, err := a.Sources.FetchCommit(ctx, sourceURL, ref, commit, path)
	if err != nil {
		return FoundSkill{}, err
	}
	dir, err := checkout.SkillDir(path)
	if err != nil {
		return FoundSkill{}, err
	}
	loadedSkill, err := skill.LoadDir(dir, checkout.Dir)
	if err != nil {
		return FoundSkill{}, fmt.Errorf("skill %s at %s: %w", path, commit, err)
	}
	loadedSkill.Path = path
	return FoundSkill{Checkout: checkout, Skill: loadedSkill}, nil
}

// keptPin returns the lockfile entry that keeps candidate pinned when it is
// installed from checkout without a version: a pin of the same source, path
// and ref. Installing from another ref replaces the pin. Without an installer
// (installer nil) no pin is kept.
func keptPin(installer *install.Installer, checkout *source.Checkout, candidate skill.Skill) (lock.Entry, bool) {
	if installer == nil {
		return lock.Entry{}, false
	}
	entry, ok := installer.Lock.Get(install.DirName(candidate.Name))
	if !ok || !entry.Pinned || entry.Commit == "" || entry.Source != checkout.URL || entry.Path != candidate.Path || entry.Ref != checkout.Ref {
		return lock.Entry{}, false
	}
	return entry, true
}

// Selector chooses the version of a skill to install.
type Selector struct {
	// Version is "" to keep an existing pin, Latest to install the checkout
	// and remove a pin, or a version to install pinned.
	Version string
	// Commit optionally names the commit of Version when it is already known,
	// which saves walking the history again.
	Commit string
}

// Pin describes whether installing a skill pins it, and at which version and
// commit ("" when the commit still has to be looked up).
type Pin struct {
	Pinned          bool
	Version, Commit string
}

// PinFor decides, without fetching anything, whether installing candidate
// from checkout with selector pins it:
//   - "": only if the skill is pinned already (see keptPin), which keeps it
//     at its pinned commit;
//   - Latest: never; a pin is removed;
//   - anything else: always, at that version.
func PinFor(installer *install.Installer, checkout *source.Checkout, candidate skill.Skill, selector Selector) Pin {
	switch selector.Version {
	case "":
		if entry, ok := keptPin(installer, checkout, candidate); ok {
			return Pin{Pinned: true, Version: entry.Version, Commit: entry.Commit}
		}
	case Latest:
	default:
		return Pin{Pinned: true, Version: selector.Version, Commit: selector.Commit}
	}
	return Pin{}
}

// Prepare builds the request for installing candidate from checkout with
// selector, as PinFor decides: unpinned skills are installed from checkout,
// pinned ones from the history of its ref. Refresh updates the cached history before looking up a version;
// installing several versions from one source only needs to do that once. The
// returned request has Skill, Checkout and Pinned set.
func (a *App) Prepare(ctx context.Context, installer *install.Installer, checkout *source.Checkout, candidate skill.Skill, selector Selector, refresh bool) (install.Request, error) {
	request := install.Request{Skill: candidate, Checkout: checkout}
	pin := PinFor(installer, checkout, candidate, selector)
	if !pin.Pinned {
		return request, nil
	}
	pinned, err := a.loadPin(ctx, checkout, candidate, pin, refresh)
	request.Checkout, request.Skill = pinned.Checkout, pinned.Skill
	if err != nil {
		return request, err
	}
	request.Pinned = true
	return request, nil
}

// loadPin fetches candidate, a skill of checkout, at the version of pin.
func (a *App) loadPin(ctx context.Context, checkout *source.Checkout, candidate skill.Skill, pin Pin, refresh bool) (FoundSkill, error) {
	var (
		pinned FoundSkill
		err    error
	)
	if pin.Commit != "" {
		pinned, err = a.LoadCommit(ctx, checkout.URL, checkout.Ref, candidate.Path, pin.Commit)
	} else {
		pinned, err = a.loadVersion(ctx, checkout.URL, checkout.Ref, candidate.Path, pin.Version, refresh)
	}
	if err != nil {
		return FoundSkill{}, fmt.Errorf("%s at %s: %w", candidate.Name, pin.Version, err)
	}
	return pinned, nil
}

// Latest is the version selector for the newest, unpinned skill.
const Latest = "latest"

// SplitVersion splits a "name@version" selector. Names without a version
// return an empty version. Versions cannot contain "/", so paths with an "@"
// in a directory name (e.g. "skills/@org/tool") are not split.
func SplitVersion(selector string) (name, version string) {
	atIndex := strings.LastIndex(selector, "@")
	if atIndex > 0 && atIndex < len(selector)-1 && !strings.Contains(selector[atIndex+1:], "/") {
		return selector[:atIndex], selector[atIndex+1:]
	}
	return selector, ""
}

// Select picks skills by name or path. An empty selection is an error.
func Select(skills []skill.Skill, names []string) ([]skill.Skill, error) {
	return LoadedSource{Skills: skills}.Select(names)
}

// Select picks skills of l by name or path, as the package's Select does,
// and reports a named skill whose SKILL.md could not be parsed.
func (l LoadedSource) Select(names []string) ([]skill.Skill, error) {
	var selected []skill.Skill
	for _, name := range names {
		index := slices.IndexFunc(l.Skills, func(candidate skill.Skill) bool { return selectMatches(candidate, name) })
		if index >= 0 {
			selected = append(selected, l.Skills[index])
			continue
		}
		if err := l.invalidError(name); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("skill %q not found in source", name)
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("no skills selected")
	}
	return selected, nil
}

// invalidError reports the skill of l whose SKILL.md could not be parsed and
// that one of selectors names, trying them in order: by its path, or by the
// name of its directory, ignoring case. It is nil when none does.
//
// A source with no skill but a root SKILL.md that could not be parsed has
// nothing else to name, so any selector names that.
func (l LoadedSource) invalidError(selectors ...string) error {
	for _, selector := range selectors {
		if err := l.findInvalid(func(invalid skill.Invalid) bool { return invalidMatches(invalid, selector) }); err != nil {
			return err
		}
	}
	if len(l.Skills) > 0 || len(selectors) == 0 {
		return nil
	}
	return l.invalidAt(".")
}

// invalidAt reports the skill of l at skillPath when its SKILL.md could not
// be parsed. It is nil otherwise.
func (l LoadedSource) invalidAt(skillPath string) error {
	skillPath = strings.Trim(skillPath, "/")
	return l.findInvalid(func(invalid skill.Invalid) bool { return invalid.Path == skillPath })
}

// findInvalid reports the first skill of l whose SKILL.md could not be
// parsed and that matches. It is nil when none does.
func (l LoadedSource) findInvalid(matches func(skill.Invalid) bool) error {
	index := slices.IndexFunc(l.Invalid, matches)
	if index < 0 {
		return nil
	}
	invalid := l.Invalid[index]
	return fmt.Errorf("%s in %s has %w", invalid.File(), source.DisplayName(l.Checkout.URL), invalid.Err)
}

// invalidMatches reports whether selector names invalid: by its path, or by
// the name of its directory, ignoring case.
func invalidMatches(invalid skill.Invalid, selector string) bool {
	return invalid.Path == strings.Trim(selector, "/") || strings.EqualFold(path.Base(invalid.Path), selector)
}

// selectMatches reports whether Select picks candidate for name: by its name,
// ignoring case, or by its path.
func selectMatches(candidate skill.Skill, name string) bool {
	return strings.EqualFold(candidate.Name, name) || candidate.Path == strings.Trim(name, "/")
}

// ProjectRoot returns the git root containing dir, or dir itself when it is
// not inside a repository. An empty dir means the working directory.
func ProjectRoot(dir string) (string, error) {
	if dir == "" {
		workDir, err := os.Getwd()
		if err != nil {
			return "", err
		}
		dir = workDir
	}
	// Only "~" and "~/..." refer to the user's home; "~other" is left alone.
	if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(home, dir[1:])
	}
	absoluteDir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	fileInfo, err := os.Stat(absoluteDir)
	if err != nil {
		return "", err
	}
	if !fileInfo.IsDir() {
		return "", fmt.Errorf("%s is not a directory", absoluteDir)
	}
	for current := absoluteDir; ; {
		if _, err := os.Stat(filepath.Join(current, ".git")); err == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return absoluteDir, nil
		}
		current = parent
	}
}

// Candidate is a possible upstream source for an unmanaged skill.
type Candidate struct {
	Entry registry.Entry
	// Identical reports whether the upstream content equals the local copy.
	Identical bool
}

// AdoptOptions controls how ResolveAdopt chooses the source of a skill.
type AdoptOptions struct {
	// From, Ref and Path name the source explicitly. Without From the known
	// repositories are searched for a skill with the same name.
	From, Ref, Path string
	// Tracking is the requested mode; empty picks version tracking for
	// versioned upstreams and hash tracking otherwise.
	Tracking lock.Tracking
	// IdenticalOnly accepts a source only when its content, at the ref that
	// will be tracked, equals the local copy. Without it, an explicit source or
	// the only skill with that name is accepted even if it differs. Use it when
	// the user has not looked at each skill.
	IdenticalOnly bool
}

// NoSourceError reports that no source could be chosen automatically.
type NoSourceError struct {
	Name       string
	Candidates []Candidate
}

func (e *NoSourceError) Error() string {
	switch len(e.Candidates) {
	case 0:
		return fmt.Sprintf("no known repository contains a skill named %s", e.Name)
	case 1:
		return fmt.Sprintf("%s differs from its only source, %s", e.Name, e.Candidates[0].Entry.Repo.Name)
	}
	return fmt.Sprintf("%d repositories contain %s and none matches the local copy exactly", len(e.Candidates), e.Name)
}

// FindUnmanaged returns the unmanaged skill with the given name.
func FindUnmanaged(installer *install.Installer, name string) (install.Found, error) {
	for _, found := range installer.Unmanaged() {
		if found.Name == name {
			return found, nil
		}
	}
	if _, ok := installer.Lock.Get(name); ok {
		return install.Found{}, fmt.Errorf("%s is already managed", name)
	}
	return install.Found{}, fmt.Errorf("no unmanaged skill named %q in this target", name)
}
