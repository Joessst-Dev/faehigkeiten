package skill

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"unicode/utf8"
)

// MaxPreviewSize caps how much of a file ReadText reads.
const MaxPreviewSize = 1 << 20

// binarySniff is how much of a file decides whether it is binary.
const binarySniff = 8 << 10

// File is a file of a skill directory.
type File struct {
	// Path is relative to the skill directory, using forward slashes. It may
	// contain control characters: print it with Display.
	Path string
	Size int64
}

// Unprintable reports whether the path contains control characters or
// bidirectional overrides, which cannot be printed as they are.
func (f File) Unprintable() bool { return hasControl(f.Path) }

// Display is the path, safe to print: quoted with escapes when it is
// unprintable, so that such names stand out and cannot be mistaken for
// others.
func (f File) Display() string {
	if f.Unprintable() {
		return strconv.Quote(f.Path)
	}
	return f.Path
}

// Files lists the files that installing the skill in dir copies: every
// regular file except those in .git directories; symlinks are not copied.
// SKILL.md comes first, the others are sorted by path.
func Files(dir string) ([]File, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	var files []File
	err = filepath.WalkDir(dir, func(walkedPath string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if walkedPath != dir && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		relativePath, err := filepath.Rel(dir, walkedPath)
		if err != nil {
			return err
		}
		relativePath = filepath.ToSlash(relativePath)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		files = append(files, File{Path: relativePath, Size: info.Size()})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(files, func(i, j int) bool {
		if (files[i].Path == FileName) != (files[j].Path == FileName) {
			return files[i].Path == FileName
		}
		return files[i].Path < files[j].Path
	})
	return files, nil
}

// Text is the content of a file, made safe to print.
type Text struct {
	Text string
	// Size is the size of the file.
	Size int64
	// Binary is set for files that are not UTF-8 text; Text is empty then.
	Binary bool
	// Truncated is set when only the first MaxPreviewSize bytes are in Text.
	Truncated bool
}

// ReadText reads a file of an untrusted tree for display. Control
// characters other than newlines are replaced as by Clean, tabs are
// expanded, and files that are not regular files are refused.
func ReadText(file string) (Text, error) {
	data, err := readLimited(file, MaxPreviewSize+1)
	if err != nil {
		return Text{}, err
	}
	info, err := os.Lstat(file)
	if err != nil {
		return Text{}, err
	}
	text := Text{Size: info.Size()}
	if len(data) > MaxPreviewSize {
		data, text.Truncated = data[:MaxPreviewSize], true
	}
	if isBinary(data, text.Truncated) {
		text.Binary, text.Truncated = true, false
		return text, nil
	}
	text.Text = cleanText(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))
	return text, nil
}

// isBinary reports whether data looks like a binary file: a NUL byte or
// invalid UTF-8 near its start. A truncated file may end in the middle of a
// multi-byte character.
func isBinary(data []byte, truncated bool) bool {
	head := data[:min(len(data), binarySniff)]
	if bytes.IndexByte(head, 0) >= 0 {
		return true
	}
	if len(head) < len(data) || truncated {
		// Drop a character cut off at the end of head.
		for i := 0; i < utf8.UTFMax && len(head) > 0 && !utf8.Valid(head); i++ {
			head = head[:len(head)-1]
		}
	}
	return !utf8.Valid(head)
}
