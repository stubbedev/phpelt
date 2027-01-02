// Package impact selects the tests that a change can reach, from the report of a run before it and from
// what the code says. It leaves out a test only where one of these shows that the test is not
// reached: what is not known makes it select more, up to every test.
package impact

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/parallel"
	"github.com/stubbedev/phpelt/review"
)

// Baseline is what a report says of the tests that ran before a change.
type Baseline struct {
	report *report.Index
	header report.Header
	// project is the directory of the project, and elsewhere tells that the report was made of it in another one.
	project   string
	elsewhere bool
	// changed are the files that changed, by their paths here, and of which more was asked for.
	changed map[string]*ran
}

// ran is what ran of a file, by its lines and functions.
type ran struct {
	lines []report.Line
	funcs []report.Function
}

// Disk is where the files that a change did not touch are read from.
type Disk struct {
	fs.FS
	// Same tells of files that are known to have the text that the report is of, and Found is told the others that have it.
	Same  func(path string) bool
	Found func(path string)
}

// Anew is a Disk of which nothing is known, with the files that a change is of.
func Anew(of *change.Change) Disk {
	return Disk{of.Before(), func(string) bool { return false }, func(string) {}}
}

// Read takes what a report says, by an index of what ran, and checks that it is of the code before a change to a project.
// It is Stale where that is not so.
func Read(ctx context.Context, from *report.Index, project string, of *change.Change, disk Disk) (*Baseline, error) {
	b := &Baseline{report: from, header: from.Header(), project: project, changed: map[string]*ran{}}
	b.elsewhere = b.header.Base.Elsewhere(project)
	if err := b.check(ctx, of, disk); err != nil {
		return nil, err
	}
	for _, f := range of.Files {
		if err := b.keep(change.Path(f)); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// Test reads a report as Read does, and adds what it says to what a change reaches.
func Test(ctx context.Context, graph *review.Graph, from *report.Index, project string, of *change.Change, disk Disk) error {
	baseline, err := Read(ctx, from, project, of, disk)
	if err != nil {
		return err
	}
	for path := range graph.Former() {
		if err := baseline.keep(filepath.Join(project, filepath.FromSlash(path))); err != nil {
			return err
		}
	}
	graph.Test(baseline.tested())
	return nil
}

// keep reads the lines and functions of a file, if the report has it.
func (b *Baseline) keep(path string) error {
	name, has := b.name(path)
	if !has || b.changed[path] != nil || !b.report.Has(name) {
		return nil
	}
	var f report.File
	if err := b.report.Read(name, &f); err != nil {
		return err
	}
	b.changed[path] = &ran{f.Lines(), f.Functions()}
	return nil
}

// check compares the files of the report with those before the change.
func (b *Baseline) check(ctx context.Context, of *change.Change, disk Disk) error {
	before := map[string]*string{}
	for _, f := range of.Files {
		if f.Before != nil {
			before[f.Before.Path] = &f.Before.Src
		} else {
			before[f.After.Path] = nil
		}
	}
	earlier := of.Before()
	type compared struct {
		path    string
		digest  report.Digest
		differs string
		failed  error
	}
	var all []compared
	for name, digest := range b.report.Digests() {
		if path := b.disk(name); !of.Kept(path) || !disk.Same(path) {
			all = append(all, compared{path: path, digest: digest})
		}
	}
	if err := parallel.Each(ctx, len(all), func(i int) {
		one, from := &all[i], earlier
		if of.Kept(one.path) {
			from = disk.FS
		}
		one.differs, one.failed = differs(from, before, one.path, one.digest)
	}); err != nil {
		return err
	}
	var stale Stale
	for _, one := range all {
		if one.failed != nil {
			return one.failed
		}
		if one.differs != "" {
			stale.Files = append(stale.Files, one.path+" "+one.differs)
		}
	}
	if len(stale.Files) > 0 {
		return &stale
	}
	for _, one := range all {
		if of.Kept(one.path) {
			disk.Found(one.path)
		}
	}
	return nil
}

// united gives what is in one of two sorted lists, in the memory of the first where nothing is new.
func united(all, more report.Hits) report.Hits {
	for _, hit := range more {
		if at, has := slices.BinarySearch(all, hit); !has {
			all = slices.Insert(all, at, hit)
		}
	}
	return all
}

// by gives what ran a file, and tells whether the report has anything of it.
func (b *Baseline) by(path string) (report.Hits, bool) {
	name, inside := b.name(path)
	if !inside {
		return nil, false
	}
	return b.report.RanIn(name)
}

// differs tells how a file of the report is not what it was before the change.
func differs(earlier fs.FS, before map[string]*string, path string, digest report.Digest) (string, error) {
	src, changed := before[path]
	if !changed {
		read, err := hostfs.ReadString(earlier, path)
		if errors.Is(err, fs.ErrNotExist) {
			return "is not there", nil
		}
		if err != nil {
			return "", fmt.Errorf("reading %s: %w", path, err)
		}
		src = &read
	}
	if src == nil {
		return "is new since", nil
	}
	if report.DigestOfText(*src) != digest {
		return "has another text", nil
	}
	return "", nil
}

// Stale tells that a report is not of the code before a change.
type Stale struct{ Files []string }

func (s *Stale) Error() string {
	const shown = 10
	files := s.Files
	more := ""
	if len(files) > shown {
		more = fmt.Sprintf("\n  and %d more", len(files)-shown)
		files = files[:shown]
	}
	return "the report is not of the code before the change, so it does not tell which tests that reaches:\n  " + strings.Join(files, "\n  ") + more +
		"\ntake the change from the commit that the report was made of, or make a new report"
}

// disk gives the path of a file here. A report that another machine made is of the same files below
// another directory.
func (b *Baseline) disk(path string) string {
	if b.elsewhere {
		return filepath.Join(b.project, filepath.FromSlash(path))
	}
	return b.header.Base.Disk(path)
}

// name gives the path that the report has for a file here, as disk does the other way.
func (b *Baseline) name(path string) (name string, inside bool) {
	if b.elsewhere {
		name, err := filepath.Rel(b.project, path)
		return filepath.ToSlash(name), err == nil
	}
	return b.header.Base.Name(path)
}

func within(dir, path string) bool {
	_, is := hostfs.Within(dir, path)
	return is || dir == path
}

// measures tells whether the run looked at a file, and is false where that is not known.
func (b *Baseline) measures(path string) bool {
	if b.header.Settings.ExcludePattern != nil {
		return false
	}
	root, _ := b.header.Base.Directory()
	under := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(dir string) bool {
			dir = b.header.Base.Measured(dir)
			if b.elsewhere {
				below, err := filepath.Rel(root, dir)
				if err != nil {
					return false
				}
				dir = filepath.Join(b.project, below)
			}
			return within(dir, path)
		})
	}
	return under(b.header.Settings.CollectPaths) && !under(b.header.Settings.ExcludePaths)
}

// Count is how much of something the tests ran.
type Count struct {
	Covered int `json:"covered"`
	Total   int `json:"total"`
}

func (c *Count) add(hits report.Hits) {
	c.Total++
	if len(hits) > 0 {
		c.Covered++
	}
}

// between gives what ran the lines from the first to the last, and how much of these and of the outcomes there it was.
// The file is one that is kept, and there is nothing of any other.
func (b *Baseline) between(path string, first, last uint32) (by report.Hits, lines, outcomes Count) {
	r := b.changed[path]
	if r == nil {
		return nil, lines, outcomes
	}
	for _, line := range r.lines {
		if line.Number >= first && line.Number <= last {
			by = united(by, line.Hits)
			lines.add(line.Hits)
		}
	}
	for i := range r.funcs {
		for _, o := range r.funcs[i].Outcomes {
			if o.Line < first || o.Line > last {
				continue
			}
			by = united(by, o.Hits)
			if o.Kind.Counts() {
				outcomes.add(o.Hits)
			}
		}
		for _, l := range r.funcs[i].Loops {
			if l.Line >= first && l.Line <= last {
				by = united(united(by, l.Zero), l.Second)
			}
		}
	}
	return by, lines, outcomes
}

// tested tells what the tests ran, by the paths of the project and the lines before the change.
func (b *Baseline) tested() review.Tested {
	return func(path string, first, last int) (review.Ran, bool) {
		path = filepath.Join(b.project, filepath.FromSlash(path))
		ran := review.Ran{Tests: []string{}}
		if _, known := b.by(path); !known {
			ran.Unloaded = b.measures(path)
			return ran, ran.Unloaded
		}
		by, lines, _ := b.between(path, uint32(first), uint32(last))
		ran.Covered, ran.Total = lines.Covered, lines.Total
		for _, hit := range by {
			ran.Tests = append(ran.Tests, b.header.Tests.At(hit).String())
		}
		return ran, true
	}
}
