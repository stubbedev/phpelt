// Package gate tells what the tests of a project leave open in the functions that a change
// touches: lines that no test ran, outcomes that none had, loops that none ran zero times or more
// than once. It lays a report over what phpkit says of the code, and lists apart what cannot come
// about.
package gate

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
)

// Request is what is to be checked.
type Request struct {
	Files []Wanted
	// Paths is nil where the ways through functions are not asked for.
	Paths *PathRule
	// Selection says which files a run measures.
	Selection report.Selection
	// Unresolved are given on to the report.
	Unresolved []Unresolved
}

// Wanted is a file with something to check in it. One that did not change itself has Parts as its
// Extent and no lines.
type Wanted struct {
	touched.File
	// Users are what of the file uses something that changed.
	Users []User
	// Template tells that the file is in a template language.
	Template bool
}

func (w *Wanted) changed() bool { return w.Extent != touched.Parts || len(w.Lines)+len(w.Gaps) > 0 }

// User is code that uses a member that changed.
type User struct {
	session.Code
	Of        string
	Certainty session.Certainty
}

// Project gives the code of a project.
type Project interface {
	// Read lends use a file by its absolute path. It is an fs.ErrNotExist where there is none.
	Read(path string, use func(*Code) error) error
}

// Check checks what is asked for by a report, which it reads file by file.
func Check(from *report.Reader, of Request, project Project) (*Report, error) {
	header := from.Header()
	left := map[string]*Wanted{}
	var paths []string
	found := &Report{Files: []File{}, Unloaded: []Unloaded{}, Unmeasured: []Unmeasured{}, Unresolved: of.Unresolved}
	for i := range of.Files {
		w := &of.Files[i]
		path, inside := header.Base.Name(w.Path)
		if why, is := unmeasurable(w, inside); is {
			found.Unmeasured = append(found.Unmeasured, Unmeasured{Path: w.Path, Why: why, changed: w.changed()})
			continue
		}
		left[path] = w
		paths = append(paths, path)
	}
	var entry report.Entry
	var ran report.File
	for {
		more, err := from.Next(&entry)
		if err != nil {
			return nil, err
		}
		if !more {
			break
		}
		w := left[entry.Path()]
		if w == nil {
			continue
		}
		delete(left, entry.Path())
		if err := from.Decode(&entry, &ran); err != nil {
			return nil, err
		}
		err = project.Read(w.Path, func(code *Code) error {
			file, err := check(w, &ran, header.Tests, code, of.Paths)
			if err == nil && len(file.Functions) > 0 {
				found.Files = append(found.Files, *file)
			}
			return err
		})
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s is in the report, but not there any more: %w", w.Path, err)
		}
		if err != nil {
			return nil, err
		}
	}
	for _, path := range paths {
		if w := left[path]; w != nil {
			if err := found.unloaded(w, header, of.Selection); err != nil {
				return nil, err
			}
		}
	}
	found.sort()
	return found, nil
}

// unmeasurable tells why no report has a file, where that needs no report to tell.
func unmeasurable(w *Wanted, inside bool) (report.Why, bool) {
	switch {
	case w.Gone:
		return report.Gone, true
	case w.Template:
		return report.IsTemplate, true
	case !inside:
		return report.OutsideRoot, true
	}
	return 0, false
}

func (r *Report) unloaded(w *Wanted, run report.Header, by report.Selection) error {
	why, measured, err := by.Why(w.Path, run)
	switch {
	case err != nil:
		return err
	case !measured:
		if w.changed() || why.Undecided() {
			r.Unmeasured = append(r.Unmeasured, Unmeasured{Path: w.Path, Why: why, changed: w.changed()})
		}
		return nil
	}
	one := Unloaded{Path: w.Path, Whole: w.Extent != touched.Parts, Lines: texts(w.Lines), Gaps: w.Gaps}
	for _, user := range w.Users {
		if !slices.Contains(one.Uses, user.Of) {
			one.Uses = append(one.Uses, user.Of)
		}
	}
	if w.changed() || len(one.Uses) > 0 {
		r.Unloaded = append(r.Unloaded, one)
	}
	return nil
}

func texts(lines []touched.Lines) []string {
	all := make([]string, len(lines))
	for i, l := range lines {
		all[i] = l.String()
	}
	return all
}

// Evaluate lays what a report has of a file over its code, for all functions of it. It leaves out what ran each line,
// which the file of the report has.
func Evaluate(path string, code *Code, ran *report.File, tests report.Tests) (*File, error) {
	e, err := evaluating(path, code, ran, tests, nil)
	if err != nil {
		return nil, err
	}
	file := &File{Path: path, Untyped: !code.typed, Functions: make([]Function, len(code.Branches.Units))}
	for unit := range file.Functions {
		f, err := e.function(unit)
		if err != nil {
			return nil, err
		}
		file.Functions[unit] = *f
	}
	return file, nil
}

func check(w *Wanted, ran *report.File, tests report.Tests, code *Code, rule *PathRule) (*File, error) {
	e, err := evaluating(w.Path, code, ran, tests, rule)
	if err != nil {
		return nil, err
	}
	file := &File{Path: w.Path, Untyped: !code.typed}
	for unit, why := range code.selected(w) {
		if len(why) == 0 {
			continue
		}
		f, err := e.function(unit)
		if err != nil {
			return nil, err
		}
		f.Why, f.Ran = why, e.ranIn(unit)
		file.Functions = append(file.Functions, *f)
	}
	return file, nil
}
