package report

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/hostfs"
)

// Selection finds the paths that the settings of a run name.
type Selection struct {
	// Resolve gives the real path of one that may be relative to where the tests ran.
	Resolve func(path string) (string, error)
}

// Why is what keeps a file out of a report.
type Why uint8

const (
	NoPHP Why = iota
	OutsideRoot
	Gone
	NotCollected
	Excluded
	// MayBeExcluded is of a run with a pattern, which only PHP can match as it does.
	MayBeExcluded
	// IsTemplate is of what PHP runs only after it was compiled to another file.
	IsTemplate
)

var whys = [...]struct{ name, text string }{
	NoPHP:         {"noPHP", "not a .php file"},
	OutsideRoot:   {"outsideRoot", "outside the report's root"},
	Gone:          {"gone", "does not exist"},
	NotCollected:  {"notCollected", "not in opcov.collect_paths"},
	Excluded:      {"excluded", "excluded by opcov.exclude_paths"},
	MayBeExcluded: {"mayBeExcluded", "opcov.exclude_pattern may leave it out, which only PHP can tell"},
	IsTemplate:    {"template", "a template, which PHP runs from the file that it is compiled to"},
}

func (w Why) String() string { return whys[w].text }

func (w Why) MarshalText() ([]byte, error) { return []byte(whys[w].name), nil }

// Undecided tells whether tests may have to run the file, for all that is known.
func (w Why) Undecided() bool { return w == MayBeExcluded || w == IsTemplate }

// Why tells whether the run of a report measures a file as it loads it, or why not.
func (s Selection) Why(path string, run Header) (Why, bool, error) {
	if !strings.HasSuffix(path, ".php") {
		return NoPHP, false, nil
	}
	if _, inside := run.Base.Name(path); !inside {
		return OutsideRoot, false, nil
	}
	real, err := s.Resolve(path)
	if err != nil {
		return Gone, false, nil //nolint:nilerr // What does not resolve is not there.
	}
	why, measured, err := s.Collects(real, run)
	if measured && run.Settings.ExcludePattern != nil {
		return MayBeExcluded, false, err
	}
	return why, measured, err
}

// Collects tells whether the paths that a run was told to measure have a file or directory, given by
// its real path, or why not. It does not look at the pattern.
func (s Selection) Collects(real string, run Header) (Why, bool, error) {
	below := func(entries []string) (bool, error) {
		found := false
		for _, entry := range entries {
			dir, err := s.Resolve(Bytes(entry))
			if err != nil {
				return false, fmt.Errorf("the report measured %s, which is not found any more: %w", entry, err)
			}
			_, within := hostfs.Within(dir, real)
			found = found || within || dir == real
		}
		return found, nil
	}
	collected, err := below(run.Settings.CollectPaths)
	if err != nil {
		return 0, false, err
	}
	if !collected {
		return NotCollected, false, nil
	}
	excluded, err := below(run.Settings.ExcludePaths)
	if err != nil || excluded {
		return Excluded, false, err
	}
	return 0, true, nil
}

// SelectionBelow finds paths that are relative to a directory, all of which have to be there.
func SelectionBelow(dir string) Selection { return selection(dir, filepath.EvalSymlinks) }

// FormerSelectionBelow is SelectionBelow for paths that may not be there any more, of which it resolves the part that is.
func FormerSelectionBelow(dir string) Selection { return selection(dir, resolved) }

func selection(dir string, resolve func(path string) (string, error)) Selection {
	return Selection{Resolve: func(path string) (string, error) {
		if !filepath.IsAbs(path) {
			path = filepath.Join(dir, path)
		}
		return resolve(path)
	}}
}

func resolved(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if dir := filepath.Dir(path); errors.Is(err, fs.ErrNotExist) && dir != path {
		if real, err = resolved(dir); err == nil {
			real = filepath.Join(real, filepath.Base(path))
		}
	}
	return real, err
}
