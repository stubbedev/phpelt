// Package touched has what somebody did to the files of a project: the lines that are new, the
// places where some are gone, and both versions of each file.
package touched

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/plugins"
)

// Lines are lines of a file, counted from 1, with the last among them.
type Lines struct{ First, Last uint32 }

func (l Lines) String() string {
	if l.First == l.Last {
		return strconv.FormatUint(uint64(l.First), 10)
	}
	return fmt.Sprintf("%d-%d", l.First, l.Last)
}

// Extent tells how much of a file changed.
type Extent uint8

const (
	// Parts is of a file of which Lines and Gaps have what changed.
	Parts Extent = iota
	// Whole is of a file that is asked for as it is.
	Whole
	// Opaque is of a file that is no text, of which only that is known.
	Opaque
)

// File is a file that changed. Paths are absolute, and those of the file system.
type File struct {
	// Path is where the file is now, or was where it is gone.
	Path string
	// Was is where it was before, and empty for a new one.
	Was    string
	Gone   bool
	Extent Extent
	// Lines are those that are new, sorted.
	Lines []Lines
	// Gaps are the lines before which others were taken out with nothing in their place.
	Gaps []uint32
}

// Set is a change of a project. Versions has the text of each file before and after, but for those
// that are Opaque, and is empty where only the lines were given.
type Set struct {
	Files    []File
	Versions []changes.File
}

// Read gives the text of a file by its absolute path.
type Read func(path string) (string, error)

// Diff reads a unified diff whose paths are below a directory once as many directories as strip are
// taken off them. The files have to be as they are after it.
func Diff(diff string, strip int, base string, read Read) (Set, error) {
	patches, err := changes.ParseDiff(diff, strip)
	if err != nil {
		return Set{}, fmt.Errorf("reading the diff: %w", err)
	}
	at := func(path string) string {
		if path == "" {
			return ""
		}
		return filepath.Join(base, filepath.FromSlash(path))
	}
	var set Set
	for _, p := range patches {
		one := File{Path: at(p.After), Was: at(p.Before)}
		if p.After == "" {
			one.Path, one.Gone = one.Was, true
		}
		if p.Binary {
			one.Extent = Opaque
		}
		for _, h := range p.Hunks {
			one.hunk(h)
		}
		set.Files = append(set.Files, one)
	}
	set.Versions, err = changes.Files(patches, func(path string) (string, error) { return read(at(path)) })
	if err != nil {
		return Set{}, err
	}
	for i := range set.Versions {
		for _, version := range []*plugins.Source{set.Versions[i].Before, set.Versions[i].After} {
			if version != nil {
				version.Path = at(version.Path)
			}
		}
	}
	return set, nil
}

// Add takes a new file into the change, as one that Git does not know yet.
func (s *Set) Add(path, src string) {
	s.Files = append(s.Files, File{Path: path, Extent: Whole})
	s.Versions = append(s.Versions, changes.File{After: &plugins.Source{Path: path, Src: src}})
}

// Drop takes away the files that are of no interest.
func (s *Set) Drop(is func(path string) bool) {
	s.Files = slices.DeleteFunc(s.Files, func(f File) bool { return is(f.Path) })
	s.Versions = slices.DeleteFunc(s.Versions, func(v changes.File) bool {
		return (v.Before == nil || is(v.Before.Path)) && (v.After == nil || is(v.After.Path))
	})
}

func (f *File) hunk(h changes.Hunk) {
	line := uint32(h.After)
	if !slices.ContainsFunc(h.Lines, func(l changes.Line) bool { return l.Kind != changes.LineRemoved }) {
		line++
	}
	added, removed := false, false
	ends := func() {
		if removed && !added {
			f.Gaps = append(f.Gaps, line)
		}
		added, removed = false, false
	}
	for _, l := range h.Lines {
		switch l.Kind {
		case changes.LineKept:
			ends()
			line++
		case changes.LineRemoved:
			removed = true
		case changes.LineAdded:
			added = true
			if n := len(f.Lines); n > 0 && f.Lines[n-1].Last+1 == line {
				f.Lines[n-1].Last = line
			} else {
				f.Lines = append(f.Lines, Lines{line, line})
			}
			line++
		}
	}
	ends()
}

// Entries reads files and lines of them, each as path or path:4,7-9, with paths relative to a
// directory. A path without lines is the whole file.
func Entries(entries []string, base string) (Set, error) {
	var set Set
	places := map[string]int{}
	for _, entry := range entries {
		volume := filepath.VolumeName(entry)
		path, lines, given := strings.CutLast(entry[len(volume):], ":")
		if !given {
			path = entry[len(volume):]
		}
		if path == "" {
			return Set{}, fmt.Errorf("%q names no file", entry)
		}
		path = volume + path
		if !filepath.IsAbs(path) {
			path = filepath.Join(base, path)
		}
		one := File{Path: filepath.Clean(path), Was: filepath.Clean(path), Extent: Whole}
		if given {
			one.Extent = Parts
			for text := range strings.SplitSeq(lines, ",") {
				at, err := parseLines(text)
				if err != nil {
					return Set{}, fmt.Errorf("%s: %w", entry, err)
				}
				one.Lines = append(one.Lines, at)
			}
		}
		if i, there := places[one.Path]; there {
			set.Files[i].merge(one)
			continue
		}
		places[one.Path] = len(set.Files)
		set.Files = append(set.Files, one)
	}
	for _, file := range set.Files {
		slices.SortFunc(file.Lines, func(x, y Lines) int { return cmp.Compare(x.First, y.First) })
	}
	return set, nil
}

// merge adds the lines that another entry names of the file.
func (f *File) merge(other File) {
	if f.Extent == Whole || other.Extent == Whole {
		f.Extent, f.Lines = Whole, nil
		return
	}
	f.Lines = append(f.Lines, other.Lines...)
}

func parseLines(text string) (Lines, error) {
	first, last, isRange := strings.Cut(text, "-")
	if !isRange {
		last = first
	}
	from, err := strconv.ParseUint(first, 10, 32)
	to, failed := strconv.ParseUint(last, 10, 32)
	if err != nil || failed != nil || from == 0 || to < from {
		return Lines{}, fmt.Errorf("%q is not a line range", text)
	}
	return Lines{uint32(from), uint32(to)}, nil
}
