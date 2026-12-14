package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"gopkg.in/yaml.v3"

	"github.com/Joessst-Dev/faehigkeiten/internal/config"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// SelectVersions fetches src at the branch or tag ref, updating a cached
// clone, and returns the skills named by selectors (skill[@version]) with the
// version of each ("" or Latest for the newest). Versions are checked against
// the history of each skill.
func (a *App) SelectVersions(ctx context.Context, src, ref string, selectors []string) (*source.Checkout, []skill.Skill, []string, error) {
	// Refreshed like install does, so skills added upstream are found.
	co, all, err := a.Load(ctx, src, ref, true)
	if err != nil {
		return nil, nil, nil, err
	}
	names := make([]string, len(selectors))
	versions := make([]string, len(selectors))
	for i, sel := range selectors {
		names[i], versions[i] = SplitVersion(sel)
	}
	selected, err := Select(all, names)
	if err != nil {
		return nil, nil, nil, err
	}
	refresher := HistoryRefresher{}
	for i, s := range selected {
		v := versions[i]
		if err := a.CheckVersion(ctx, co, s, v, refresher.Refresh(co, Selector{Version: v})); err != nil {
			return nil, nil, nil, err
		}
	}
	return co, selected, versions, nil
}

// CheckVersion checks that version is in the history of s in co; "" and
// Latest always are.
func (a *App) CheckVersion(ctx context.Context, co *source.Checkout, s skill.Skill, version string, refresh bool) error {
	return a.checkVersion(ctx, co, s, version, refresh, nil)
}

// checkVersion is CheckVersion that, given a memo, lists the versions of each
// skill only once.
func (a *App) checkVersion(ctx context.Context, co *source.Checkout, s skill.Skill, version string, refresh bool, histories *memo[[]source.Version]) error {
	if version == "" || version == Latest {
		return nil
	}
	list := func() ([]source.Version, error) { return a.Versions(ctx, co.URL, co.Ref, s.Path, refresh) }
	var vs []source.Version
	var err error
	if histories != nil {
		// NUL cannot appear in a URL, ref or path, so keys cannot collide.
		vs, err = histories.get(ctx, co.URL+"\x00"+co.Ref+"\x00"+s.Path, list)
	} else {
		vs, err = list()
	}
	if err != nil {
		return err
	}
	known := make([]string, len(vs))
	for i, v := range vs {
		if v.Version == version {
			return nil
		}
		known[i] = v.Version
	}
	return fmt.Errorf("version %s of %s not found (available: %s)", version, s.Name, strings.Join(known, ", "))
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
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("%s is not a directory", dir)
	}
	d := &BundleDir{Dir: abs}
	repo, err := git.PlainOpen(abs)
	if err != nil {
		return d, nil
	}
	d.Git = true
	if r, err := repo.Remote("origin"); err == nil && len(r.Config().URLs) > 0 {
		if u, err := source.NormalizeRemote(r.Config().URLs[0]); err == nil {
			d.Origin = u
		}
	}
	return d, nil
}

// OpenBundleDir opens the bundle repository in dir and its bundle file.
func OpenBundleDir(dir string) (*BundleDir, error) {
	d, err := InspectBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if d.File, err = config.OpenBundleFile(d.Dir); err != nil {
		return nil, err
	}
	d.File.SameSource = d.sameSource
	return d, nil
}

// CreateBundleDir creates a bundle file in dir, created if needed, with the
// bundle b. The sources of its skills are written as BundleSkills does.
func CreateBundleDir(dir string, b config.Bundle) (*BundleDir, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	d, err := InspectBundleDir(dir)
	if err != nil {
		return nil, err
	}
	if b.Skills, err = d.BundleSkills(b.Skills); err != nil {
		return nil, err
	}
	if d.File, err = config.NewBundleFile(d.Dir, b); err != nil {
		return nil, err
	}
	d.File.SameSource = d.sameSource
	if err := d.File.Save(); err != nil {
		return nil, err
	}
	return d, nil
}

// rules returns the sources the bundle file of d may name.
func (d *BundleDir) rules() sourceRules {
	if d.Git {
		return rulesRemote
	}
	return rulesDir
}

// SameSource reports whether the sources a and b, as the bundle file of d
// writes them or as given on the command line, name the same repository.
func (d *BundleDir) SameSource(a, b string) bool { return d.sameSource(a, b) }

// sameSource reports whether the sources a and b, as the bundle file of d
// writes them, name the same repository: owner/repo and its GitHub URL, a
// relative and an absolute path, with or without .git.
func (d *BundleDir) sameSource(a, b string) bool {
	return sourceKey(d.resolve(a)) == sourceKey(d.resolve(b))
}

// resolve normalizes the source url of d's bundle file as readers do, or
// returns it as it is if they would reject it.
func (d *BundleDir) resolve(url string) string {
	if u, err := bundleSkillSource(d.checkout(), url, d.rules()); err == nil {
		return u
	}
	return url
}

// sourceKey is a normalized source as it is compared.
func sourceKey(u string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(u), "/"), ".git")
}

// checkout returns d as a checkout, to read its skills and bundle file.
func (d *BundleDir) checkout() *source.Checkout {
	return &source.Checkout{URL: d.Dir, Dir: d.Dir}
}

// Skills discovers the skills of the bundle repository itself.
func (d *BundleDir) Skills() ([]skill.Skill, error) { return skill.Discover(d.Dir) }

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
	out := make([]config.BundleSkill, len(skills))
	var errs []error
	for i, s := range skills {
		if s.URL == "" || d.Own(s.URL, s.Ref) {
			s.URL, s.Ref = "", ""
			out[i] = s
			continue
		}
		u, err := d.WriteSource(s.URL)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Name, err))
			continue
		}
		s.URL = u
		out[i] = s
	}
	return out, errors.Join(errs...)
}

// WriteSource returns the normalized source url as the bundle file of d names
// it, checking that readers of the file accept it.
func (d *BundleDir) WriteSource(url string) (string, error) {
	var w string
	switch {
	case source.IsLocal(url) || source.IsFileURL(url):
		if d.Git {
			return "", fmt.Errorf("%s is on this machine, and %s is a git repository that others clone: use owner/repo or a git URL", url, filepath.Base(d.Dir))
		}
		w = url
		if source.IsLocal(url) {
			if rel, err := filepath.Rel(d.Dir, url); err == nil {
				w = filepath.ToSlash(rel)
				if !strings.HasPrefix(w, "../") && w != ".." {
					w = "./" + w
				}
			}
		}
	default:
		w = url
		if rest, ok := strings.CutPrefix(url, "https://github.com/"); ok && source.IsShorthand(rest) {
			w = rest
		}
	}
	if _, err := bundleSkillSource(d.checkout(), w, d.rules()); err != nil {
		return "", err
	}
	return w, nil
}

// Read reads the bundle file of d as others will: with its own skills from d
// and the sources of the others normalized.
func (d *BundleDir) Read() (config.BundleFile, error) {
	return readBundleFile(d.checkout(), "", d.rules())
}

// Unlisted returns the skills of d that no bundle of its bundle file lists.
func (d *BundleDir) Unlisted() ([]skill.Skill, error) {
	file, err := d.Read()
	if err != nil {
		return nil, err
	}
	skills, err := d.Skills()
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(skills, func(s skill.Skill) bool {
		for _, b := range file.Bundles {
			if slices.ContainsFunc(b.Skills, func(x config.BundleSkill) bool { return x.Is(d.Dir, s.Path) }) {
				return true
			}
		}
		return false
	}), nil
}

// Link returns a bundle of the configuration linked to the bundle named name
// of d's bundle file, through its origin remote.
func (d *BundleDir) Link(name string) (config.Bundle, error) {
	if d.Origin == "" {
		return config.Bundle{}, fmt.Errorf("%s has no origin remote to link to: push it, then import it with `faehigkeiten bundle import <repository>`", filepath.Base(d.Dir))
	}
	b := config.Bundle{Name: name, Source: d.Origin}
	if d.File.Multi() {
		b.RepoBundle = name
	}
	return b, nil
}

// skillTemplate is the body of a new SKILL.md.
const skillTemplate = `
# %s

Describe here what the agent should do when this skill applies: the steps
to follow, the conventions to keep and the files to look at.
`

// ScaffoldSkill creates a skill named name, with the description desc, in the
// directory path (slash-separated, relative to d; "" for skills/<name>), and
// returns it as a skill of the bundle repository.
func (d *BundleDir) ScaffoldSkill(path, name, desc string) (config.BundleSkill, error) {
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
	if _, err := os.Lstat(file); err == nil {
		return config.BundleSkill{}, fmt.Errorf("%s already exists", filepath.Join(path, skill.FileName))
	} else if !errors.Is(err, fs.ErrNotExist) {
		return config.BundleSkill{}, err
	}
	if desc == "" {
		desc = "TODO: say what the skill does and when to use it."
	}
	front, err := yaml.Marshal(struct {
		Name        string `yaml:"name"`
		Description string `yaml:"description"`
		Version     string `yaml:"version"`
	}{name, desc, "0.1.0"})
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
	s := p.Err.Error()
	if p.Skill != "" {
		s = p.Skill + ": " + s
	}
	if len(p.Bundles) > 0 {
		s = "bundle " + strings.Join(p.Bundles, ", ") + ": " + s
	}
	return s
}

// CheckBundleDir checks the bundle file of d as others will read it: every
// skill must be found in its source, and pinned versions in its history.
// Offline only skills of d itself are looked up. It also warns about skills of
// d in no bundle and, in a git repository, about changes not committed.
func (a *App) CheckBundleDir(ctx context.Context, d *BundleDir, offline bool) (config.BundleFile, []Problem, error) {
	file, problems, _, err := a.checkBundleDir(ctx, d, offline)
	return file, problems, err
}

// checkBundleDir is CheckBundleDir, and also returns the sources it fetched.
// It fetches each source and bundle repository once, however many bundles
// name or extend it, and the independent ones concurrently.
func (a *App) checkBundleDir(ctx context.Context, d *BundleDir, offline bool) (config.BundleFile, []Problem, *sourceCache, error) {
	x := a.newExpander(ctx, !offline, offline)
	file, err := d.Read()
	if err != nil {
		return file, nil, x.src, err
	}
	self := x.addDir(d, file)
	// Every skill once, with the bundles listing it.
	type entry struct {
		skill   config.BundleSkill
		bundles []string
	}
	var entries []*entry
	for _, b := range file.Bundles {
		for _, s := range b.Skills {
			i := slices.IndexFunc(entries, func(e *entry) bool { return e.skill == s })
			if i < 0 {
				entries = append(entries, &entry{skill: s})
				i = len(entries) - 1
			}
			entries[i].bundles = append(entries[i].bundles, b.Name)
		}
	}
	var all config.Bundle
	var fetch []sourceRef
	for _, e := range entries {
		if !offline || e.skill.URL == d.Dir {
			all.Skills = append(all.Skills, e.skill)
			fetch = append(fetch, sourceRef{e.skill.URL, e.skill.Ref})
		}
	}
	if !offline {
		for _, b := range file.Bundles {
			for _, r := range b.Extends {
				if !r.Local() {
					fetch = append(fetch, sourceRef{r.Source, r.Ref})
				}
			}
		}
	}
	x.src.prefetch(ctx, fetch)
	_, items, err := a.loadBundle(x, all)
	if err != nil {
		return file, nil, x.src, err
	}
	var problems []Problem
	refresher := HistoryRefresher{}
	var histories memo[[]source.Version]
	for _, it := range items {
		i := slices.IndexFunc(entries, func(e *entry) bool { return e.skill == it.Entry })
		report := func(err error, warning bool) {
			problems = append(problems, Problem{Bundles: entries[i].bundles, Skill: it.Entry.Name, Err: err, Warning: warning})
		}
		if it.Err != nil {
			report(it.Err, false)
			continue
		}
		if it.Skill.Path != it.Entry.Path {
			report(fmt.Errorf("found at %s, not at %s: correct its path", it.Skill.Path, it.Entry.Path), true)
		}
		// Offline, items are only skills of d, whose history is on disk.
		sel := it.Selector()
		if err := a.checkVersion(ctx, it.Checkout, it.Skill, sel.Version, refresher.Refresh(it.Checkout, sel), &histories); err != nil {
			report(err, false)
		}
	}
	problems = append(problems, x.checkInheritance(self)...)
	unlisted, err := d.Unlisted()
	if err != nil {
		return file, problems, x.src, err
	}
	for _, s := range unlisted {
		problems = append(problems, Problem{Skill: s.Name, Err: fmt.Errorf("%s is in no bundle", s.Path), Warning: true})
	}
	if d.Git {
		problems = append(problems, d.uncommitted(file)...)
	}
	return file, problems, x.src, nil
}

// checkInheritance expands the bundles of self, a bundle directory read as
// others read it, that extend others or exclude skills, and reports parents
// that cannot be read and exclusions that drop nothing. Offline, parents in
// other bundle repositories are left out, so exclusions are not checked. The
// bundles share the repositories x fetched.
func (x *expander) checkInheritance(self *BundleRepo) []Problem {
	var problems []Problem
	for _, b := range self.File.Bundles {
		if !b.Inherits() && len(b.Exclude) == 0 {
			continue
		}
		_, _, unmatched, err := x.expand(node{b: b, repo: self, label: b.Name})
		if err != nil {
			problems = append(problems, Problem{Bundles: []string{b.Name}, Err: err})
			continue
		}
		if x.offline {
			continue
		}
		for _, e := range unmatched {
			problems = append(problems, Problem{Bundles: []string{b.Name}, Err: fmt.Errorf("excludes %s, which it does not inherit", e), Warning: true})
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
	wt, err := repo.Worktree()
	if err != nil {
		return nil
	}
	status, err := wt.Status()
	if err != nil {
		return []Problem{{Err: fmt.Errorf("cannot read the git status: %w", err), Warning: true}}
	}
	changed := func(prefix string) bool {
		for p, s := range status {
			if s.Worktree == git.Unmodified && s.Staging == git.Unmodified {
				continue
			}
			// A skill at the root of the repository has the path ".".
			if prefix == "." || p == prefix || strings.HasPrefix(p, prefix+"/") {
				return true
			}
		}
		return false
	}
	var problems []Problem
	if name := filepath.Base(d.File.Path); changed(name) {
		problems = append(problems, Problem{Err: fmt.Errorf("%s has changes that are not committed", name), Warning: true})
	}
	var seen []string
	for _, b := range file.Bundles {
		for _, s := range b.Skills {
			if s.URL != d.Dir || slices.Contains(seen, s.Path) {
				continue
			}
			seen = append(seen, s.Path)
			if changed(s.Path) {
				problems = append(problems, Problem{Skill: s.Name, Err: fmt.Errorf("%s has changes that are not committed", s.Path), Warning: true})
			}
		}
	}
	return problems
}
