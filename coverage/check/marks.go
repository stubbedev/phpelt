package check

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/hostfs"
)

// Marks tell whether files are as they were.
type Marks struct {
	// Patterns are those of the files that count wherever they turn up, as fs.Glob takes them in the project.
	Patterns []string `json:"patterns"`
	// Files have what was there by absolute path: the digest of a text, or one of the marks below.
	Files map[string]string `json:"files"`
}

const (
	absent    = ""
	directory = "directory"
	// present is for a file of which only that it is there counts.
	present    = "file"
	unreadable = "unreadable: "
)

// Mark looks at what the patterns match in a project, and at more files, each with whether its text counts.
func Mark(disk fs.FS, project string, patterns []string, files map[string]bool) (Marks, error) {
	m := Marks{patterns, make(map[string]string, len(files))}
	for path, read := range files {
		m.Files[path] = mark(disk, path, read)
	}
	below, err := fs.Sub(disk, hostfs.Name(project))
	if err != nil {
		return m, err
	}
	for _, pattern := range patterns {
		found, err := fs.Glob(below, pattern)
		if err != nil {
			return m, err
		}
		for _, name := range found {
			path := filepath.Join(project, filepath.FromSlash(name))
			m.Files[path] = mark(disk, path, true)
		}
	}
	return m, nil
}

func mark(disk fs.FS, path string, read bool) string {
	is, err := fs.Stat(disk, hostfs.Name(path))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return absent
	case err != nil:
		return unreadable + err.Error()
	case is.IsDir():
		return directory
	case !read:
		return present
	}
	text, err := hostfs.ReadFile(disk, path)
	if err != nil {
		return unreadable + err.Error()
	}
	of := sha256.Sum256(text)
	return hex.EncodeToString(of[:])
}

// Asked gives the files with whether their text counts, to mark them again.
func (m Marks) Asked() map[string]bool {
	files := make(map[string]bool, len(m.Files))
	for path, was := range m.Files {
		files[path] = was != present
	}
	return files
}

// Differ gives the files that are not as they were, sorted, also those that turned up.
func (m Marks) Differ(disk fs.FS, project string) (paths []string, err error) {
	now, err := Mark(disk, project, m.Patterns, m.Asked())
	if err != nil {
		return nil, err
	}
	for _, path := range slices.Sorted(maps.Keys(now.Files)) {
		if now.Files[path] != m.Files[path] {
			paths = append(paths, path)
		}
	}
	return paths, nil
}
