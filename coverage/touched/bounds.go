package touched

import (
	"fmt"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Tests are the classes of the tests that a project has now, by the file that a test is written in. A
// class that inherits tests is there with their file.
type Tests map[string][]string

// Add takes the classes of some tests.
func (t Tests) Add(found tests.Table) {
	for i := range found.Tests {
		one := &found.Tests[i]
		if of := t[one.File]; !slices.Contains(of, one.Class) {
			t[one.File] = append(of, one.Class)
		}
	}
}

// Run is how the tests ran for the report of before the change.
type Run struct {
	report.Header
	Selection report.Selection
}

// Disk gives the digest of a file as it is now, if it is there.
type Disk func(path string) (d report.Digest, there bool, err error)

// Bounds are what a change can reach, as far as a report of before it tells: code in the bodies of
// functions that it measured, and test classes.
type Bounds struct {
	disk Disk
	// was has the files that changed as they were, by where they were.
	was map[string]report.Digest
	// refused has why a file that changed is not bounded, which does not matter when nothing loaded it.
	refused map[string]error
	// gone has the classes of the tests that changed, and whether the report has tests of them.
	gone map[string]bool
	// runs has the classes that there are tests of now.
	runs  map[string]bool
	tests []testFile
}

// testFile is a file that changed and may have nothing but tests, which only the report tells: that
// has them of all classes that it declares, or of one that a runner made up for it.
type testFile struct {
	path             string
	declares, madeUp []string
}

// Within tells what a change can reach, by the project as it is after it, or is a Refusal where only a
// run of every test tells. What it cannot tell without the files of the report, Was and Settle do.
// Changes of files that are ignored are left out.
func (s *Set) Within(project Project, run Run, ignored func(path string) bool) (*Bounds, error) {
	all, err := changes.Of(s.Versions, project.Templates, project.Version)
	if err != nil {
		return nil, err
	}
	b := &Bounds{disk: project.Disk, was: map[string]report.Digest{}, refused: map[string]error{}, gone: map[string]bool{}, runs: map[string]bool{}}
	project.Tests = sync.OnceValues(project.Tests)
	before := map[string]string{}
	for _, v := range s.Versions {
		if v.Before != nil {
			before[v.Before.Path] = v.Before.Src
			b.was[v.Before.Path] = report.DigestOf([]byte(v.Before.Src))
		}
	}
	for i := range s.Files {
		f := &s.Files[i]
		if f.Was == "" || ignored(f.Was) && ignored(f.Path) {
			continue
		}
		if f.Extent == Opaque {
			return nil, unbounded(f.Was, "it changed and is no text")
		}
		why, measured, err := run.Selection.Why(f.Was, run.Header)
		if err != nil {
			return nil, err
		}
		switch {
		case project.Templates.Of(f.Was) != nil:
			err = unbounded(f.Was, "it changed and is a template")
		case measured:
			b.refused[f.Was] = measuredOnly(f, all)
		case why == report.NoPHP || why.Undecided():
			err = unbounded(f.Was, "it changed and is not measured")
		default:
			err = b.test(f, before[f.Was], project)
		}
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func unbounded(path, why string) error {
	return report.Refuse("%s: %s, so nothing but a run of every test tells what it does", path, why)
}

// touching gives the changes of what is or was in a file.
func touching(f *File, all []changes.Change) (of []changes.Change) {
	for _, c := range all {
		if !c.Added() && c.Before.Path == f.Was || !c.Removed() && c.After.Path == f.Path {
			of = append(of, c)
		}
	}
	return of
}

// measuredOnly refuses a change that does more to a file than to run other code in its functions. What
// ran a file that is gone had to run again anyway, and so tells the rest.
func measuredOnly(f *File, all []changes.Change) error {
	if f.Gone || f.Path != f.Was {
		return nil
	}
	for _, c := range touching(f, all) {
		name := c.Now().Symbol.Qualified()
		switch {
		case c.Added():
			return unbounded(f.Path, name+" is new")
		case c.Removed():
			return unbounded(f.Path, name+" is gone")
		case name == "":
			return unbounded(f.Path, "the code outside of its functions changed")
		case c.Parts != changes.Body:
			return unbounded(f.Path, fmt.Sprintf("the %s of %s changed", c.Parts, name))
		}
	}
	return nil
}

func (b *Bounds) test(f *File, before string, project Project) error {
	tree, err := parser.Parse(before, project.Version)
	if err != nil {
		return fmt.Errorf("reading %s as it was: %w", f.Was, err)
	}
	table := symbols.Build(tree, before, names.Resolve(tree, before))
	if table.NumFunctions() > 0 {
		return unbounded(f.Was, "it changed and has functions besides its tests")
	}
	now, err := project.Tests()
	if err != nil {
		return err
	}
	for _, classes := range now {
		for _, class := range classes {
			b.runs[class] = true
		}
	}
	t := testFile{path: f.Was, madeUp: now[f.Path]}
	for class := range table.Classes() {
		if name := class.Name(); name != "" {
			t.declares = append(t.declares, name)
		}
	}
	for _, class := range slices.Concat(t.declares, t.madeUp) {
		b.gone[class] = false
	}
	b.tests = append(b.tests, t)
	return nil
}

// Gone tells whether the tests of a class changed, so that no result of them holds.
func (b *Bounds) Gone(class string) bool {
	_, is := b.gone[class]
	if is {
		b.gone[class] = true
	}
	return is
}

// Runs tells whether the project has tests of a class.
func (b *Bounds) Runs(class string) bool { return b.runs[class] }

// Digest gives that of a file as it is now.
func (b *Bounds) Digest(path string) (report.Digest, bool, error) { return b.disk(path) }

// Was checks that the report is of the code from before the change, and that what changed of a file that
// the report has is bounded.
func (b *Bounds) Was(path string, recorded report.Digest) error {
	was, changed := b.was[path]
	if !changed {
		var err error
		if was, _, err = b.disk(path); err != nil {
			return err
		}
	}
	if was != recorded {
		return fmt.Errorf("the baseline is not of what the diff begins from: it has another %s", path)
	}
	return b.refused[path]
}

// Settle is a Refusal where a file that changed was taken for one of tests, and the report that Gone
// was asked for has none of them.
func (b *Bounds) Settle() error {
	met := func(class string) bool { return b.gone[class] }
	for _, t := range b.tests {
		if len(t.declares) == 0 && slices.ContainsFunc(t.madeUp, met) {
			continue
		}
		if len(t.declares) == 0 {
			return unbounded(t.path, "it changed and the baseline has no test of it")
		}
		for _, class := range t.declares {
			if !met(class) {
				return unbounded(t.path, "it changed and has "+class+", of which the baseline has no test")
			}
		}
	}
	return nil
}
