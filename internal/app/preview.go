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

// NewPreview lists the files of previewed, a skill of checkout (nil for an
// installed copy).
func NewPreview(checkout *source.Checkout, previewed skill.Skill) (Preview, error) {
	files, err := skill.Files(previewed.Dir)
	if err != nil {
		return Preview{}, err
	}
	return Preview{Skill: previewed, Files: files, Checkout: checkout, Source: checkout, SourceSkill: previewed, Origin: Origin(checkout, previewed.Dir)}, nil
}

// Origin describes where the files of a skill in checkout come from, or the
// directory dir of an installed copy when checkout is nil.
func Origin(checkout *source.Checkout, dir string) string {
	switch {
	case checkout == nil:
		return dir
	case checkout.Commit == "":
		return checkout.URL
	}
	ref := checkout.Ref
	if ref == "" {
		ref = "HEAD"
	}
	return checkout.URL + " @ " + ref + " " + source.ShortCommit(checkout.Commit)
}

// Size is the total size of the files.
func (p Preview) Size() int64 {
	var total int64
	for _, file := range p.Files {
		total += file.Size
	}
	return total
}

// Summary counts the files and their size, e.g. "3 files, 2.1 KiB".
func (p Preview) Summary() string {
	files := "files"
	if len(p.Files) == 1 {
		files = "file"
	}
	return fmt.Sprintf("%d %s, %s", len(p.Files), files, FormatSize(p.Size()))
}

// Read returns the text of the file at the slash-separated path relativePath of
// the skill, refusing paths that leave the skill directory.
func (p Preview) Read(relativePath string) (skill.Text, error) {
	file, err := within(p.Skill.Dir, relativePath, "file")
	if err != nil {
		return skill.Text{}, err
	}
	return skill.ReadText(file)
}

// FindSkill loads the skill named name (its name, path or directory name) in
// the branch or tag ref of sourceURL. Refresh fetches the source first instead
// of using its cached checkout.
func (a *App) FindSkill(ctx context.Context, sourceURL, ref, name string, refresh bool) (FoundSkill, error) {
	loaded, err := a.Load(ctx, sourceURL, ref, refresh)
	if err != nil {
		return FoundSkill{}, err
	}
	selected, err := Select(loaded.Skills, []string{name})
	if err == nil {
		return FoundSkill{Checkout: loaded.Checkout, Skill: selected[0]}, nil
	}
	// Directories such as skills.sh lists them are named by the directory.
	index := slices.IndexFunc(loaded.Skills, func(candidate skill.Skill) bool { return strings.EqualFold(path.Base(candidate.Path), name) })
	if index < 0 {
		return FoundSkill{}, err
	}
	return FoundSkill{Checkout: loaded.Checkout, Skill: loaded.Skills[index]}, nil
}

// PreviewInstall previews candidate, a skill of checkout, as installing it
// with selector into the target of installer gives it: when that pins the
// skill, at the pinned version, also when selector keeps an existing pin of
// the target. Without an installer (installer nil) no pin is kept. Refresh
// updates the cached history before looking up a pinned version, as
// installing does.
func (a *App) PreviewInstall(ctx context.Context, installer *install.Installer, checkout *source.Checkout, candidate skill.Skill, selector Selector, refresh bool) (Preview, error) {
	pin := PinFor(installer, checkout, candidate, selector)
	if !pin.Pinned {
		return NewPreview(checkout, candidate)
	}
	pinned, err := a.loadPin(ctx, checkout, candidate, pin, refresh)
	if err != nil {
		return Preview{}, err
	}
	preview, err := NewPreview(pinned.Checkout, pinned.Skill)
	if err != nil {
		return Preview{}, err
	}
	preview.Source, preview.SourceSkill = checkout, candidate
	preview.Pin, preview.KeptPin = pin, selector.Version == ""
	return preview, nil
}

// PreviewSkill previews the skill named name (its name, path or directory name)
// in the branch or tag ref of sourceURL as installing it with selector into the
// target of installer gives it (see PreviewInstall). Refresh fetches the source
// and its history first, as installing from the command line does.
func (a *App) PreviewSkill(ctx context.Context, installer *install.Installer, sourceURL, ref, name string, selector Selector, refresh bool) (Preview, error) {
	found, err := a.FindSkill(ctx, sourceURL, ref, name, refresh)
	if err != nil {
		return Preview{}, err
	}
	return a.PreviewInstall(ctx, installer, found.Checkout, found.Skill, selector, refresh)
}

// PreviewInstalled previews the installed copy of a lockfile entry or an
// unmanaged skill.
func PreviewInstalled(installer *install.Installer, installed any) (Preview, error) {
	var dir string
	switch installed := installed.(type) {
	case lock.Entry:
		entryDir, err := installer.InstalledDir(installed)
		if err != nil {
			return Preview{}, err
		}
		dir = entryDir
	case install.Found:
		if err := installed.CheckDirs(); err != nil {
			return Preview{}, err
		}
		dir = installed.Dirs[0]
	default:
		return Preview{}, fmt.Errorf("cannot preview %T", installed)
	}
	installedSkill, err := skill.LoadDir(dir, dir)
	if err != nil {
		return Preview{}, err
	}
	return NewPreview(nil, installedSkill)
}

// FormatSize formats a file size in bytes for display.
func FormatSize(size int64) string {
	switch {
	case size < 1<<10:
		return fmt.Sprintf("%d B", size)
	case size < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(size)/(1<<10))
	}
	return fmt.Sprintf("%.1f MiB", float64(size)/(1<<20))
}
