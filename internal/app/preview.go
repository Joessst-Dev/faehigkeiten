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
	// Origin says where the files come from: a source and its commit, or the
	// installed directory.
	Origin string
}

// NewPreview lists the files of s, a skill of the checkout co (nil for an
// installed copy).
func NewPreview(co *source.Checkout, s skill.Skill) (Preview, error) {
	files, err := skill.Files(s.Dir)
	if err != nil {
		return Preview{}, err
	}
	return Preview{Skill: s, Files: files, Checkout: co, Origin: Origin(co, s.Dir)}, nil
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
// the branch or tag ref of src.
func (a *App) FindSkill(ctx context.Context, src, ref, name string) (*source.Checkout, skill.Skill, error) {
	co, skills, err := a.Load(ctx, src, ref, false)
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

// PreviewSkill previews the skill named name (its name, path or directory
// name) in the branch or tag ref of src.
func (a *App) PreviewSkill(ctx context.Context, src, ref, name string) (Preview, error) {
	return a.PreviewVersion(ctx, src, ref, name, "")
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

// PreviewVersion previews the skill named name in the branch or tag ref of
// src as it is at version: "" or Latest for the newest one.
func (a *App) PreviewVersion(ctx context.Context, src, ref, name, version string) (Preview, error) {
	co, s, err := a.FindSkill(ctx, src, ref, name)
	switch {
	case err != nil:
		return Preview{}, err
	case version == "" || version == Latest:
		return NewPreview(co, s)
	}
	return a.previewAt(ctx, co, s, version)
}

// PreviewItem previews a skill of a bundle as the bundle installs it: at its
// pinned version, if it has one.
func (a *App) PreviewItem(ctx context.Context, it BundleItem) (Preview, error) {
	if it.Err != nil {
		return Preview{}, it.Err
	}
	if v := it.Entry.Version; v == "" || v == Latest || v == it.Skill.Version {
		return NewPreview(it.Checkout, it.Skill)
	}
	return a.previewAt(ctx, it.Checkout, it.Skill, it.Entry.Version)
}

// previewAt previews s, a skill of the checkout co, as it was at version.
func (a *App) previewAt(ctx context.Context, co *source.Checkout, s skill.Skill, version string) (Preview, error) {
	vco, vs, err := a.loadVersion(ctx, co.URL, co.Ref, s.Path, version, false)
	if err != nil {
		return Preview{}, err
	}
	return NewPreview(vco, vs)
}
