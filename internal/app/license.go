package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Joessst-Dev/faehigkeiten/internal/install"
	"github.com/Joessst-Dev/faehigkeiten/internal/lock"
	"github.com/Joessst-Dev/faehigkeiten/internal/skill"
	"github.com/Joessst-Dev/faehigkeiten/internal/source"
)

// ErrNoLicense is returned when a skill declares no license and has no
// license file.
var ErrNoLicense = errors.New("no license found")

// LicenseText returns the text of license resolved against root: its
// license file, or the license field when there is none.
func LicenseText(root string, license skill.License) (string, error) {
	if license.File != "" {
		file, err := within(root, license.File, "license file")
		if err != nil {
			return "", err
		}
		return skill.ReadLicenseText(file)
	}
	if license.ID != "" {
		return license.ID + "\n", nil
	}
	return "", ErrNoLicense
}

// within returns the slash-separated path relativePath of a file (what names
// its kind in errors) below root, refusing paths that leave it, also through
// symlinked directories of an untrusted tree.
func within(root, relativePath, what string) (string, error) {
	if !filepath.IsLocal(filepath.FromSlash(relativePath)) {
		return "", fmt.Errorf("invalid %s %q", what, relativePath)
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	// The file itself is checked to be no symlink when it is read.
	dir, err := filepath.EvalSymlinks(filepath.Join(base, filepath.Dir(filepath.FromSlash(relativePath))))
	if err != nil {
		return "", err
	}
	if relativeDir, err := filepath.Rel(base, dir); err != nil || !filepath.IsLocal(relativeDir) && relativeDir != "." {
		return "", fmt.Errorf("%s %q is outside of %s", what, relativePath, root)
	}
	return filepath.Join(dir, filepath.Base(filepath.FromSlash(relativePath))), nil
}

// FoundLicenseText returns the license text of an unmanaged skill.
func FoundLicenseText(found install.Found) (string, error) {
	if err := found.CheckDirs(); err != nil {
		return "", err
	}
	return LicenseText(found.Dirs[0], found.License())
}

// SkillLicenseText returns the license text of the skill named name (its
// name, path or directory name) in the branch or tag ref of sourceURL.
func (a *App) SkillLicenseText(ctx context.Context, sourceURL, ref, name string) (string, error) {
	found, err := a.FindSkill(ctx, sourceURL, ref, name, false)
	if err != nil {
		return "", err
	}
	text, err := LicenseText(found.Checkout.Dir, found.Skill.License)
	if err != nil {
		return "", fmt.Errorf("%s: %w", found.Skill.Name, err)
	}
	return text, nil
}

// EntryLicense is the license text of an installed skill.
type EntryLicense struct {
	Text string
	// Note is set when the text comes from another version than the
	// installed one, and says why.
	Note string
}

// EntryLicenseText returns the license text of an installed skill. License
// files inside the skill are read from the installed copy; others, such as a
// repository's root license, from the source at the installed commit. Note
// is set when the text comes from another version than the installed one.
func (a *App) EntryLicenseText(ctx context.Context, installer *install.Installer, entry lock.Entry) (EntryLicense, error) {
	if entry.NoLicense {
		return EntryLicense{}, ErrNoLicense
	}
	dir, err := installer.InstalledDir(entry)
	if err != nil {
		return EntryLicense{}, err
	}
	license := install.License(entry)
	switch {
	case license == (skill.License{}):
		return a.unrecordedLicenseText(ctx, installer, entry, dir)
	case license.File == "":
		text, err := LicenseText(dir, license)
		return EntryLicense{Text: text}, err
	case inSkill(entry.Path, license.File):
		relativePath, _ := strings.CutPrefix(license.File, path.Clean(entry.Path)+"/")
		text, err := LicenseText(dir, skill.License{File: relativePath})
		if errors.Is(err, fs.ErrNotExist) && entry.Source != "" {
			// Deleted from the installed copy, or adopted from a source with
			// different content.
			return a.sourceLicenseFile(ctx, entry, license.File)
		}
		return EntryLicense{Text: text}, err
	case entry.Source == "":
		text, err := LicenseText(dir, skill.License{ID: license.ID})
		return EntryLicense{Text: text}, err
	}
	return a.sourceLicenseFile(ctx, entry, license.File)
}

// unrecordedLicenseText returns the license text of entry, installed in dir,
// whose license was recorded by an older version: it looks at the installed
// copy, then at the source it came from.
func (a *App) unrecordedLicenseText(ctx context.Context, installer *install.Installer, entry lock.Entry, dir string) (EntryLicense, error) {
	installed, err := installer.InstalledSkill(entry)
	if err != nil {
		return EntryLicense{}, err
	}
	if installed.License.Label() != "" || entry.Source == "" {
		text, err := LicenseText(dir, installed.License)
		return EntryLicense{Text: text}, err
	}
	text, err := a.resolveSourceLicense(ctx, entry)
	return EntryLicense{Text: text}, err
}

func inSkill(skillPath, file string) bool {
	cleanPath := path.Clean(skillPath)
	return cleanPath == "." || strings.HasPrefix(file, cleanPath+"/")
}

// sourceLicenseFile reads the recorded license file of entry from its source
// at the installed commit, from the cached checkout when that is at the
// commit. When the commit cannot be fetched, e.g. because the history was
// rewritten or is not cached offline, it reads the file from the latest
// checkout and says so in note: the source may have been relicensed since.
func (a *App) sourceLicenseFile(ctx context.Context, entry lock.Entry, file string) (EntryLicense, error) {
	license := skill.License{File: file}
	latest, latestErr := a.Sources.Fetch(ctx, entry.Source, entry.Ref, false)
	if latestErr == nil && (entry.Commit == "" || latest.Commit == entry.Commit) {
		text, err := LicenseText(latest.Dir, license)
		return EntryLicense{Text: text}, err
	}
	if entry.Commit == "" {
		return EntryLicense{}, latestErr
	}
	checkout, commitErr := a.Sources.FetchCommit(ctx, entry.Source, entry.Ref, entry.Commit, entry.Path)
	if commitErr == nil {
		text, err := LicenseText(checkout.Dir, license)
		return EntryLicense{Text: text}, err
	}
	if latestErr != nil {
		return EntryLicense{}, errors.Join(commitErr, latestErr)
	}
	text, err := LicenseText(latest.Dir, license)
	if err != nil {
		return EntryLicense{}, errors.Join(commitErr, err)
	}
	note := fmt.Sprintf("the installed commit %s is unavailable (%v); this is the license file of the latest version, which may differ",
		source.ShortCommit(entry.Commit), commitErr)
	return EntryLicense{Text: text, Note: note}, nil
}

// resolveSourceLicense resolves the license of entry, recorded without one,
// from its source at the installed commit. Unlike sourceLicenseFile it does
// not fall back to a later commit, whose license may differ from the installed
// one; only skills installed without a known commit use the latest checkout.
func (a *App) resolveSourceLicense(ctx context.Context, entry lock.Entry) (string, error) {
	if entry.Commit != "" {
		found, err := a.LoadCommit(ctx, entry.Source, entry.Ref, entry.Path, entry.Commit)
		if err != nil {
			return "", err
		}
		return LicenseText(found.Checkout.Dir, found.Skill.License)
	}
	loaded, err := a.Load(ctx, entry.Source, entry.Ref, false)
	if err != nil {
		return "", err
	}
	index := slices.IndexFunc(loaded.Skills, func(candidate skill.Skill) bool { return candidate.Path == entry.Path })
	if index < 0 {
		return "", fmt.Errorf("skill %s no longer found at %s", entry.Name, entry.Path)
	}
	return LicenseText(loaded.Checkout.Dir, loaded.Skills[index].License)
}
