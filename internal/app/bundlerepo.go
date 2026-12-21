package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// SelectedSkills are skills chosen from a source, each with a version.
type SelectedSkills struct {
	Checkout *source.Checkout
	Skills   []skill.Skill
	// Versions holds the version of each of Skills, "" or Latest for the
	// newest.
	Versions []string
}

// SelectVersions fetches sourceURL at the branch or tag ref, updating a cached
// clone, and returns the skills named by selectors (skill[@version]) with the
// version of each ("" or Latest for the newest). Versions are checked against
// the history of each skill.
func (a *App) SelectVersions(ctx context.Context, sourceURL, ref string, selectors []string) (SelectedSkills, error) {
	// Refreshed like install does, so skills added upstream are found.
	loaded, err := a.Load(ctx, sourceURL, ref, true)
	if err != nil {
		return SelectedSkills{}, err
	}
	checkout := loaded.Checkout
	names := make([]string, len(selectors))
	versions := make([]string, len(selectors))
	for i, selector := range selectors {
		names[i], versions[i] = SplitVersion(selector)
	}
	selected, err := loaded.Select(names)
	if err != nil {
		return SelectedSkills{}, err
	}
	refresher := HistoryRefresher{}
	for i, selectedSkill := range selected {
		version := versions[i]
		if err := a.CheckVersion(ctx, checkout, selectedSkill, version, refresher.Refresh(checkout, Selector{Version: version})); err != nil {
			return SelectedSkills{}, err
		}
	}
	return SelectedSkills{Checkout: checkout, Skills: selected, Versions: versions}, nil
}

// CheckVersion checks that version is in the history of candidate in
// checkout; "" and Latest always are.
func (a *App) CheckVersion(ctx context.Context, checkout *source.Checkout, candidate skill.Skill, version string, refresh bool) error {
	return a.checkVersion(ctx, checkout, candidate, version, refresh, nil)
}

// checkVersion is CheckVersion that, given a memo, lists the versions of each
// skill only once.
func (a *App) checkVersion(ctx context.Context, checkout *source.Checkout, candidate skill.Skill, version string, refresh bool, histories *memo[[]source.Version]) error {
	if version == "" || version == Latest {
		return nil
	}
	list := func() ([]source.Version, error) {
		return a.Versions(ctx, checkout.URL, checkout.Ref, candidate.Path, refresh)
	}
	var versions []source.Version
	var err error
	if histories != nil {
		// NUL cannot appear in a URL, ref or path, so keys cannot collide.
		versions, err = histories.get(ctx, checkout.URL+"\x00"+checkout.Ref+"\x00"+candidate.Path, list)
	} else {
		versions, err = list()
	}
	if err != nil {
		return err
	}
	known := make([]string, len(versions))
	for i, available := range versions {
		if available.Version == version {
			return nil
		}
		known[i] = available.Version
	}
	return fmt.Errorf("version %s of %s not found (available: %s)", version, candidate.Name, strings.Join(known, ", "))
}

// BundleDir is a bundle repository being written: a directory with a bundle
// file, which is the root of a git repository or a plain directory.
type BundleDir struct {
	// Dir is the absolute directory.
	Dir string
	// File is its bundle file; nil until it has one.
	File *config.EditableBundleFile
	// Git reports that Dir is the root of a git repository. Its bundle file is
	// read by others from a clone, so it can only name remote sources.
	Git bool
	// Origin is the normalized URL of the repository's origin remote, if any.
	Origin string
}

// InspectBundleDir describes the directory dir, which must exist, without
// opening its bundle file.
func InspectBundleDir(dir string) (*BundleDir, error) {
	absoluteDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fileInfo, err := os.Stat(absoluteDir)
	if err != nil {
		return nil, err
	}
	if !fileInfo.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	bundleDir := &BundleDir{Dir: absoluteDir}
	repo, err := git.PlainOpen(absoluteDir)
	if err != nil {
		return bundleDir, nil
	}
	bundleDir.Git = true
	if remote, err := repo.Remote("origin"); err == nil && len(remote.Config().URLs) > 0 {
		if origin, err := source.NormalizeRemote(remote.Config().URLs[0]); err == nil {
			bundleDir.Origin = origin
		}
	}
	return bundleDir, nil
}

// OpenBundleDir opens the bundle repository in dir and its bundle file.
func OpenBundleDir(dir string) (*BundleDir, error) {
	bundleDir, err := InspectBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if bundleDir.File, err = config.OpenBundleFile(bundleDir.Dir); err != nil {
		return nil, err
	}
	bundleDir.File.SameSource = bundleDir.sameSource
	return bundleDir, nil
}

// CreateBundleDir creates a bundle file in dir, created if needed, with
// bundle. The sources of its skills are written as BundleSkills does.
func CreateBundleDir(dir string, bundle config.Bundle) (*BundleDir, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	bundleDir, err := InspectBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if bundle.Skills, err = bundleDir.BundleSkills(bundle.Skills); err != nil {
		return nil, err
	}
	if bundleDir.File, err = config.NewBundleFile(bundleDir.Dir, bundle); err != nil {
		return nil, err
	}
	bundleDir.File.SameSource = bundleDir.sameSource
	if err := bundleDir.File.Save(); err != nil {
		return nil, err
	}
	return bundleDir, nil
}

// rules returns the sources the bundle file of d may name.
func (d *BundleDir) rules() sourceRules {
	if d.Git {
		return rulesRemote
	}
	return rulesDir
}

// SameSource reports whether the sources first and second, as the bundle file
// of d writes them or as given on the command line, name the same repository.
func (d *BundleDir) SameSource(first, second string) bool { return d.sameSource(first, second) }

// sameSource reports whether the sources first and second, as the bundle file
// of d writes them, name the same repository: owner/repo and its GitHub URL, a
// relative and an absolute path, with or without .git.
func (d *BundleDir) sameSource(first, second string) bool {
	return sourceKey(d.resolve(first)) == sourceKey(d.resolve(second))
}

// resolve normalizes the source url of d's bundle file as readers do, or
// returns it as it is if they would reject it.
func (d *BundleDir) resolve(url string) string {
	if resolved, err := bundleSkillSource(d.checkout(), url, d.rules()); err == nil {
		return resolved
	}
	return url
}

// sourceKey is a normalized source as it is compared.
func sourceKey(url string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(url), "/"), ".git")
}

// checkout returns d as a checkout, to read its skills and bundle file.
func (d *BundleDir) checkout() *source.Checkout {
	return &source.Checkout{URL: d.Dir, Dir: d.Dir}
}

// Skills discovers the skills of the bundle repository itself.
func (d *BundleDir) Skills() (skill.Discovery, error) { return skill.Discover(d.Dir) }

// Own reports whether the source url (normalized) at the branch or tag ref is
// the bundle repository itself, whose skills are written without a url.
func (d *BundleDir) Own(url, ref string) bool {
	if strings.EqualFold(url, d.Dir) {
		return true
	}
	return d.Origin != "" && ref == "" && sourceKey(url) == sourceKey(d.Origin)
}

// BundleSkills returns skills (with normalized sources, as the config holds
// them) as they are written to the bundle file of d: skills of d itself have
// no url, GitHub repositories are written as owner/repo, and in a plain
// directory, other directories relative to it. A git repository cannot name
// sources on this machine.
func (d *BundleDir) BundleSkills(skills []config.BundleSkill) ([]config.BundleSkill, error) {
	written := make([]config.BundleSkill, len(skills))
	var errs []error
	for i, bundleSkill := range skills {
		if bundleSkill.URL == "" || d.Own(bundleSkill.URL, bundleSkill.Ref) {
			bundleSkill.URL, bundleSkill.Ref = "", ""
			written[i] = bundleSkill
			continue
		}
		url, err := d.WriteSource(bundleSkill.URL)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", bundleSkill.Name, err))
			continue
		}
		bundleSkill.URL = url
		written[i] = bundleSkill
	}
	return written, errors.Join(errs...)
}

// WriteSource returns the normalized source url as the bundle file of d names
// it, checking that readers of the file accept it.
func (d *BundleDir) WriteSource(url string) (string, error) {
	var written string
	switch {
	case source.IsLocal(url) || source.IsFileURL(url):
		if d.Git {
			return "", fmt.Errorf("%s is on this machine, and %s is a git repository that others clone: use owner/repo or a git URL", url, filepath.Base(d.Dir))
		}
		written = url
		if source.IsLocal(url) {
			written = d.relativeSource(url)
		}
	default:
		written = url
		if rest, ok := strings.CutPrefix(url, "https://github.com/"); ok && source.IsShorthand(rest) {
			written = rest
		}
	}
	if _, err := bundleSkillSource(d.checkout(), written, d.rules()); err != nil {
		return "", err
	}
	return written, nil
}

// relativeSource returns the local directory dir relative to d, starting with
// ./ or ../, or dir itself when it has no relative path.
func (d *BundleDir) relativeSource(dir string) string {
	relativePath, err := filepath.Rel(d.Dir, dir)
	if err != nil {
		return dir
	}
	relative := filepath.ToSlash(relativePath)
	if !strings.HasPrefix(relative, "../") && relative != ".." {
		relative = "./" + relative
	}
	return relative
}

// Read reads the bundle file of d as others will: with its own skills from d
// and the sources of the others normalized.
func (d *BundleDir) Read() (config.BundleFile, error) {
	return readBundleFile(d.checkout(), "", d.rules())
}

// Unlisted returns the skills of d, and those whose SKILL.md could not be
// parsed, that no bundle of its bundle file lists.
func (d *BundleDir) Unlisted() (skill.Discovery, error) {
	file, err := d.Read()
	if err != nil {
		return skill.Discovery{}, err
	}
	discovered, err := d.Skills()
	if err != nil {
		return skill.Discovery{}, err
	}
	isListed := func(skillPath string) bool {
		return slices.ContainsFunc(file.Bundles, func(bundle config.Bundle) bool {
			return slices.ContainsFunc(bundle.Skills, func(listed config.BundleSkill) bool { return listed.Is(d.Dir, skillPath) })
		})
	}
	discovered.Skills = slices.DeleteFunc(discovered.Skills, func(candidate skill.Skill) bool { return isListed(candidate.Path) })
	discovered.Invalid = slices.DeleteFunc(discovered.Invalid, func(invalid skill.Invalid) bool { return isListed(invalid.Path) })
	return discovered, nil
}

// Link returns a bundle of the configuration linked to the bundle named name
// of d's bundle file, through its origin remote.
func (d *BundleDir) Link(name string) (config.Bundle, error) {
	if d.Origin == "" {
		return config.Bundle{}, fmt.Errorf("%s has no origin remote to link to: push it, then import it with `faehigkeiten bundle import <repository>`", filepath.Base(d.Dir))
	}
	bundle := config.Bundle{Name: name, Source: d.Origin}
	if d.File.Multi() {
		bundle.RepoBundle = name
	}
	return bundle, nil
}

// skillTemplate is the body of a new SKILL.md.
const skillTemplate = `
# %s

Describe here what the agent should do when this skill applies: the steps
to follow, the conventions to keep and the files to look at.
`

// ScaffoldSkill creates a skill named name, with description, in the
// directory path (slash-separated, relative to d; "" for skills/<name>), and
// returns it as a skill of the bundle repository.
func (d *BundleDir) ScaffoldSkill(path, name, description string) (config.BundleSkill, error) {
	if err := config.ValidateSkillName(name); err != nil {
		return config.BundleSkill{}, err
	}
	if path == "" {
		path = "skills/" + name
	}
	path = strings.Trim(filepath.ToSlash(filepath.Clean(filepath.FromSlash(path))), "/")
	if path == "." || path == ".." || strings.HasPrefix(path, "../") || filepath.IsAbs(filepath.FromSlash(path)) {
		return config.BundleSkill{}, fmt.Errorf("the skill path %s must be a directory inside %s", path, filepath.Base(d.Dir))
	}
	dir := filepath.Join(d.Dir, filepath.FromSlash(path))
	file := filepath.Join(dir, skill.FileName)
	_, err := os.Lstat(file)
	if err == nil {
		return config.BundleSkill{}, fmt.Errorf("%s already exists", filepath.Join(path, skill.FileName))
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return config.BundleSkill{}, err
	}
	if description == "" {
		description = "TODO: say what the skill does and when to use it."
	}
	front, err := yaml.Marshal(struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
	}{name, description, "0.1.0"})
	if err != nil {
		return config.BundleSkill{}, err
	}
	content := "---\n" + string(front) + "---\n" + fmt.Sprintf(skillTemplate, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return config.BundleSkill{}, err
	}
	if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
		return config.BundleSkill{}, err
	}
	return config.BundleSkill{Name: name, Path: path}, nil
}

// Problem is something CheckBundleDir found.
type Problem struct {
	// Bundles are the bundles concerned, empty for the whole file.
	Bundles []string
	// Skill is the skill concerned, if any.
	Skill string
	Err   error
	// Warning marks a problem that does not keep the bundles from being
	// installed.
	Warning bool
}

func (p Problem) Error() string {
	message := p.Err.Error()
	if p.Skill != "" {
		message = p.Skill + ": " + message
	}
	if len(p.Bundles) > 0 {
		message = "bundle " + strings.Join(p.Bundles, ", ") + ": " + message
	}
	return message
}

// CheckBundleDir checks the bundle file of bundleDir as others will read it:
// every skill must be found in its source, and pinned versions in its history.
// Offline only skills of bundleDir itself are looked up. It also warns about
// skills of bundleDir in no bundle and, in a git repository, about changes not
// committed.
func (a *App) CheckBundleDir(ctx context.Context, bundleDir *BundleDir, offline bool) (BundleCheck, error) {
	return a.checkBundleDir(ctx, a.newExpander(ctx, !offline, offline), bundleDir, offline)
}

// BundleCheck is the outcome of checking a bundle directory.
type BundleCheck struct {
	// File is its bundle file as it was read.
	File config.BundleFile
	// Problems are the problems found, errors and warnings.
	Problems []Problem
}

// checkBundleDir is CheckBundleDir with bundleExpander, which fetches each
// source and bundle repository once, however many bundles name or extend it,
// and the independent ones concurrently.
func (a *App) checkBundleDir(ctx context.Context, bundleExpander *expander, bundleDir *BundleDir, offline bool) (BundleCheck, error) {
	file, err := bundleDir.Read()
	if err != nil {
		return BundleCheck{File: file}, err
	}
	self := bundleExpander.addDir(bundleDir, file)
	entries := listedSkills(file)
	all, fetch := checkedSkills(entries, bundleDir.Dir, offline)
	if !offline {
		fetch = append(fetch, remoteParents(file)...)
	}
	bundleExpander.sources.prefetch(ctx, fetch)
	loaded, err := a.loadBundle(bundleExpander, all)
	if err != nil {
		return BundleCheck{File: file}, err
	}
	problems := a.checkBundleItems(ctx, entries, loaded.Items)
	problems = append(problems, bundleExpander.checkInheritance(self)...)
	unlisted, err := bundleDir.Unlisted()
	if err != nil {
		return BundleCheck{File: file, Problems: problems}, err
	}
	problems = append(problems, unlistedProblems(unlisted)...)
	if bundleDir.Git {
		problems = append(problems, bundleDir.uncommitted(file)...)
	}
	return BundleCheck{File: file, Problems: problems}, nil
}

// unlistedProblems warns about the skills of a bundle directory that no
// bundle lists: that they are in no bundle, that their SKILL.md was read
// leniently, and that it could not be parsed.
func unlistedProblems(unlisted skill.Discovery) []Problem {
	var problems []Problem
	for _, unlistedSkill := range unlisted.Skills {
		problems = append(problems, Problem{Skill: unlistedSkill.Name, Err: fmt.Errorf("%s is in no bundle", unlistedSkill.Path), Warning: true})
		if unlistedSkill.Lenient != "" {
			warning := unlistedSkill.LenientWarning(path.Join(unlistedSkill.Path, skill.FileName))
			problems = append(problems, Problem{Skill: unlistedSkill.Name, Err: errors.New(warning), Warning: true})
		}
	}
	for _, invalid := range unlisted.Invalid {
		problems = append(problems, Problem{Err: fmt.Errorf("%s has %w", invalid.File(), invalid.Err), Warning: true})
	}
	return problems
}

// listedSkill is a skill of a bundle file with the bundles listing it.
type listedSkill struct {
	skill   config.BundleSkill
	bundles []string
}

// listedSkills returns every skill of file once, with the bundles listing it,
// in the order they are first listed.
func listedSkills(file config.BundleFile) []*listedSkill {
	var entries []*listedSkill
	for _, bundle := range file.Bundles {
		for _, bundleSkill := range bundle.Skills {
			entries = addListedSkill(entries, bundleSkill, bundle.Name)
		}
	}
	return entries
}

// addListedSkill records in entries that the bundle bundleName lists
// bundleSkill.
func addListedSkill(entries []*listedSkill, bundleSkill config.BundleSkill, bundleName string) []*listedSkill {
	index := slices.IndexFunc(entries, func(entry *listedSkill) bool { return entry.skill == bundleSkill })
	if index < 0 {
		entries = append(entries, &listedSkill{skill: bundleSkill})
		index = len(entries) - 1
	}
	entries[index].bundles = append(entries[index].bundles, bundleName)
	return entries
}

// checkedSkills returns the skills of entries that checkBundleDir looks up, as
// one bundle, and their sources to fetch: offline only the skills of the
// bundle directory dir itself.
func checkedSkills(entries []*listedSkill, dir string, offline bool) (config.Bundle, []sourceRef) {
	var all config.Bundle
	var fetch []sourceRef
	for _, entry := range entries {
		if offline && entry.skill.URL != dir {
			continue
		}
		all.Skills = append(all.Skills, entry.skill)
		fetch = append(fetch, sourceRef{entry.skill.URL, entry.skill.Ref})
	}
	return all, fetch
}

// remoteParents returns the parents of the bundles of file that are in other
// bundle repositories.
func remoteParents(file config.BundleFile) []sourceRef {
	var fetch []sourceRef
	for _, bundle := range file.Bundles {
		for _, parent := range bundle.Extends {
			if !parent.Local() {
				fetch = append(fetch, sourceRef{parent.Source, parent.Ref})
			}
		}
	}
	return fetch
}

// checkBundleItems reports the items, of the skills of entries, that are not
// found, found at another path or pinned at a version not in their history.
// Offline, items are only skills of the bundle directory, whose history is on
// disk.
func (a *App) checkBundleItems(ctx context.Context, entries []*listedSkill, items []BundleItem) []Problem {
	var problems []Problem
	refresher := HistoryRefresher{}
	var histories memo[[]source.Version]
	for _, item := range items {
		index := slices.IndexFunc(entries, func(entry *listedSkill) bool { return entry.skill == item.Entry })
		report := func(err error, warning bool) {
			problems = append(problems, Problem{Bundles: entries[index].bundles, Skill: item.Entry.Name, Err: err, Warning: warning})
		}
		if item.Err != nil {
			report(item.Err, false)
			continue
		}
		if item.Skill.Path != item.Entry.Path {
			report(fmt.Errorf("found at %s, not at %s: correct its path", item.Skill.Path, item.Entry.Path), true)
		}
		if item.Skill.Lenient != "" {
			subject := path.Join(item.Skill.Path, skill.FileName) + " in " + source.DisplayName(item.Checkout.URL)
			report(errors.New(item.Skill.LenientWarning(subject)), true)
		}
		selector := item.Selector()
		if err := a.checkVersion(ctx, item.Checkout, item.Skill, selector.Version, refresher.Refresh(item.Checkout, selector), &histories); err != nil {
			report(err, false)
		}
	}
	return problems
}

// checkInheritance expands the bundles of self, a bundle directory read as
// others read it, that extend others or exclude skills, and reports parents
// that cannot be read and exclusions that drop nothing. Offline, parents in
// other bundle repositories are left out, so exclusions are not checked. The
// bundles share the repositories x fetched.
func (x *expander) checkInheritance(self *BundleRepo) []Problem {
	var problems []Problem
	for _, bundle := range self.File.Bundles {
		if !bundle.Inherits() && len(bundle.Exclude) == 0 {
			continue
		}
		result, err := x.expand(node{bundle: bundle, repo: self, label: bundle.Name})
		if err != nil {
			problems = append(problems, Problem{Bundles: []string{bundle.Name}, Err: err})
			continue
		}
		if x.offline {
			continue
		}
		for _, exclude := range result.unmatched {
			problems = append(problems, Problem{Bundles: []string{bundle.Name}, Err: fmt.Errorf("excludes %s, which it does not inherit", exclude), Warning: true})
		}
	}
	return problems
}

// uncommitted warns about the bundle file and skills of the git repository d
// that have changes not committed, which others do not get.
func (d *BundleDir) uncommitted(file config.BundleFile) []Problem {
	repo, err := git.PlainOpen(d.Dir)
	if err != nil {
		return nil
	}
	worktree, err := repo.Worktree()
	if err != nil {
		return nil
	}
	status, err := worktree.Status()
	if err != nil {
		return []Problem{{Err: fmt.Errorf("cannot read the git status: %w", err), Warning: true}}
	}
	var problems []Problem
	if name := filepath.Base(d.File.Path); changedIn(status, name) {
		problems = append(problems, Problem{Err: fmt.Errorf("%s has changes that are not committed", name), Warning: true})
	}
	for _, ownSkill := range d.ownSkills(file) {
		if changedIn(status, ownSkill.Path) {
			problems = append(problems, Problem{Skill: ownSkill.Name, Err: fmt.Errorf("%s has changes that are not committed", ownSkill.Path), Warning: true})
		}
	}
	return problems
}

// ownSkills returns the skills that the bundles of file list from d itself,
// each path once.
func (d *BundleDir) ownSkills(file config.BundleFile) []config.BundleSkill {
	var own []config.BundleSkill
	var seen []string
	for _, bundle := range file.Bundles {
		for _, bundleSkill := range bundle.Skills {
			if bundleSkill.URL != d.Dir || slices.Contains(seen, bundleSkill.Path) {
				continue
			}
			seen = append(seen, bundleSkill.Path)
			own = append(own, bundleSkill)
		}
	}
	return own
}

// changedIn reports whether status has changes, staged or not, to the file or
// directory prefix (slash-separated; "." for the whole repository).
func changedIn(status git.Status, prefix string) bool {
	for filePath, fileStatus := range status {
		if fileStatus.Worktree == git.Unmodified && fileStatus.Staging == git.Unmodified {
			continue
		}
		// A skill at the root of the repository has the path ".".
		if prefix == "." || filePath == prefix || strings.HasPrefix(filePath, prefix+"/") {
			return true
		}
	}
	return false
}
