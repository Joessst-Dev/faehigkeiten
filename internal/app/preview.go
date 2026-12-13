package app

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// Preview is a skill with the files installing it copies, to be read before
// installing it.
type Preview struct {
	// Skill is the previewed skill; its Dir holds the files.
	Skill skill.Skill
	Files []skill.File
	// Checkout is the checkout the skill is in; nil for an installed copy.
	Checkout *source.Checkout
	// Source and SourceSkill are the checkout and skill the preview was
	// asked for, which installing starts from: unlike Checkout and Skill not
	// moved to a pinned commit, so the pin decision can be made again for
	// another target. Source is nil for an installed copy.
	Source      *source.Checkout
	SourceSkill skill.Skill
	// Origin says where the files come from: a source and its commit, or the
	// installed directory.
	Origin string
	// Pin is set when installing the skill pins it; the files are those of
	// the pinned version then.
	Pin Pin
	// KeptPin is set when Pin is an existing pin of the target, which
	// installing the skill without a version keeps.
	KeptPin bool
}

// Note explains which version installing the skill gives when it is pinned,
// or is empty.
func (p Preview) Note() string {
	switch {
	case !p.Pin.Pinned:
		return ""
	case p.KeptPin:
		return fmt.Sprintf("%s is pinned at %s in this target: installing it keeps that version, which is shown here", p.Skill.Name, p.Pin.Version)
	}
	return fmt.Sprintf("installing %s pins it at %s", p.Skill.Name, p.Pin.Version)
}

// NewPreview lists the files of s, a skill of the checkout co (nil for an
// installed copy).
func NewPreview(co *source.Checkout, s skill.Skill) (Preview, error) {
	files, err := skill.Files(s.Dir)
	if err != nil {
		return Preview{}, err
	}
	return Preview{Skill: s, Files: files, Checkout: co, Source: co, SourceSkill: s, Origin: Origin(co, s.Dir)}, nil
}

// Origin describes where the files of a skill in the checkout co come from,
// or the directory dir of an installed copy when co is nil.
func Origin(co *source.Checkout, dir string) string {
	switch {
	case co == nil:
		return dir
	case co.Commit == "":
		return co.URL
	}
	ref := co.Ref
	if ref == "" {
		ref = "HEAD"
	}
	return co.URL + " @ " + ref + " " + source.ShortCommit(co.Commit)
}

// Size is the total size of the files.
func (p Preview) Size() int64 {
	var n int64
	for _, f := range p.Files {
		n += f.Size
	}
	return n
}

// Summary counts the files and their size, e.g. "3 files, 2.1 KiB".
func (p Preview) Summary() string {
	files := "files"
	if len(p.Files) == 1 {
		files = "file"
	}
	return fmt.Sprintf("%d %s, %s", len(p.Files), files, FormatSize(p.Size()))
}

// Read returns the text of the file at the slash-separated path rel of the
// skill, refusing paths that leave the skill directory.
func (p Preview) Read(rel string) (skill.Text, error) {
	file, err := within(p.Skill.Dir, rel, "file")
	if err != nil {
		return skill.Text{}, err
	}
	return skill.ReadText(file)
}

// FindSkill loads the skill named name (its name, path or directory name) in
// the branch or tag ref of src. Refresh fetches the source first instead of
// using its cached checkout.
func (a *App) FindSkill(ctx context.Context, src, ref, name string, refresh bool) (*source.Checkout, skill.Skill, error) {
	co, skills, err := a.Load(ctx, src, ref, refresh)
	if err != nil {
		return nil, skill.Skill{}, err
	}
	selected, err := Select(skills, []string{name})
	if err == nil {
		return co, selected[0], nil
	}
	// Directories such as skills.sh lists them are named by the directory.
	i := slices.IndexFunc(skills, func(s skill.Skill) bool { return strings.EqualFold(path.Base(s.Path), name) })
	if i < 0 {
		return nil, skill.Skill{}, err
	}
	return co, skills[i], nil
}

// PreviewInstall previews s, a skill of the checkout co, as installing it
// with sel into the target of in gives it: when that pins the skill, at the
// pinned version, also when sel keeps an existing pin of the target. Without
// an installer (in nil) no pin is kept. Refresh updates the cached history
// before looking up a pinned version, as installing does.
func (a *App) PreviewInstall(ctx context.Context, in *install.Installer, co *source.Checkout, s skill.Skill, sel Selector, refresh bool) (Preview, error) {
	pin := PinFor(in, co, s, sel)
	if !pin.Pinned {
		return NewPreview(co, s)
	}
	pco, ps, err := a.loadPin(ctx, co, s, pin, refresh)
	if err != nil {
		return Preview{}, err
	}
	p, err := NewPreview(pco, ps)
	if err != nil {
		return Preview{}, err
	}
	p.Source, p.SourceSkill = co, s
	p.Pin, p.KeptPin = pin, sel.Version == ""
	return p, nil
}

// PreviewSkill previews the skill named name (its name, path or directory
// name) in the branch or tag ref of src as installing it with sel into the
// target of in gives it (see PreviewInstall). Refresh fetches the source and
// its history first, as installing from the command line does.
func (a *App) PreviewSkill(ctx context.Context, in *install.Installer, src, ref, name string, sel Selector, refresh bool) (Preview, error) {
	co, s, err := a.FindSkill(ctx, src, ref, name, refresh)
	if err != nil {
		return Preview{}, err
	}
	return a.PreviewInstall(ctx, in, co, s, sel, refresh)
}

// PreviewInstalled previews the installed copy of a lockfile entry or an
// unmanaged skill.
func PreviewInstalled(in *install.Installer, v any) (Preview, error) {
	var dir string
	switch v := v.(type) {
	case lock.Entry:
		d, err := in.InstalledDir(v)
		if err != nil {
			return Preview{}, err
		}
		dir = d
	case install.Found:
		if err := v.CheckDirs(); err != nil {
			return Preview{}, err
		}
		dir = v.Dirs[0]
	default:
		return Preview{}, fmt.Errorf("cannot preview %T", v)
	}
	s, err := skill.LoadDir(dir, dir)
	if err != nil {
		return Preview{}, err
	}
	return NewPreview(nil, s)
}

// FormatSize formats a file size in bytes for display.
func FormatSize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}
