// Package impact selects the tests that a change can reach, from the report of a run before it and from
// what the code says. It leaves out a test only where one of these shows that the test is not
// reached: what is not known makes it select more, up to every test.
package impact

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/review"
)

// Baseline is what a report says of the tests that ran before a change.
type Baseline struct {
	settings report.Settings
	base     report.Base
	tests    report.Tests
	files    map[string]*ran
}

// ran is what ran in a file. The functions and lines are only kept of the files that they are asked of.
type ran struct {
	digest report.Digest
	by     report.Hits
	lines  []report.Line
	funcs  []report.Function
}

// Read reads a report, and checks that it is of the code before a change to a project.
// It is Stale where that is not so.
func Read(from io.Reader, project string, of *change.Change) (*Baseline, error) {
	return read(from, project, of, nil)
}

// Test reads a report as Read does, and adds what it says to what a change reaches.
func Test(graph *review.Graph, from io.Reader, project string, of *change.Change) error {
	files := map[string]bool{}
	for path := range graph.Former() {
		files[filepath.Join(project, filepath.FromSlash(path))] = true
	}
	baseline, err := read(from, project, of, files)
	if err != nil {
		return err
	}
	graph.Test(baseline.tested(project))
	return nil
}

// read keeps the lines and functions of the files that changed, and of those that are asked for.
func read(from io.Reader, project string, of *change.Change, asked map[string]bool) (*Baseline, error) {
	r, err := report.Open(from)
	if err != nil {
		return nil, err
	}
	header := r.Header()
	b := &Baseline{header.Settings, header.Base, header.Tests, map[string]*ran{}}
	before := map[string]*string{}
	for _, f := range of.Files {
		if f.Before != nil {
			before[f.Before.Path] = &f.Before.Src
		} else {
			before[f.After.Path] = nil
		}
	}
	earlier := of.Before()
	type entry struct {
		path string
		ran  ran
		eval bool
		// differs tells how the file is not what it was before the change.
		differs string
	}
	var stale Stale
	err = report.Each(r, func(f *report.File, into *entry) (err error) {
		path := f.Path()
		host, eval := report.EvalHost(path)
		if eval {
			path = host
		}
		*into = entry{path: b.disk(path, project), eval: eval, ran: ran{digest: f.Digest()}}
		for hits := range f.Ran() {
			into.ran.by = united(into.ran.by, hits)
		}
		if _, changed := before[into.path]; (changed || asked[into.path]) && !eval {
			into.ran.keep(f)
		}
		if !eval {
			into.differs, err = differs(earlier, before, into.path, f.Digest())
		}
		return err
	}, func(f *entry) error {
		if f.eval {
			b.evaluated(f.path, f.ran.by)
			return nil
		}
		ran := f.ran
		if known := b.files[f.path]; known != nil {
			ran.by = united(ran.by, known.by)
		}
		b.files[f.path] = &ran
		if f.differs != "" {
			stale.Files = append(stale.Files, f.path+" "+f.differs)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(stale.Files) > 0 {
		return nil, &stale
	}
	return b, nil
}

// evaluated adds what ran code that a file made at run time, which comes from its text.
func (b *Baseline) evaluated(path string, by report.Hits) {
	if b.files[path] == nil {
		b.files[path] = &ran{}
	}
	b.files[path].by = united(b.files[path].by, by)
}

// keep takes the lines and functions, whose memory the report uses again.
func (r *ran) keep(f *report.File) {
	for _, line := range f.Lines() {
		r.lines = append(r.lines, report.Line{Number: line.Number, Hits: slices.Clone(line.Hits)})
	}
	for _, fn := range f.Functions() {
		fn.Paths = nil
		fn.Outcomes, fn.Loops = slices.Clone(fn.Outcomes), slices.Clone(fn.Loops)
		for i := range fn.Outcomes {
			fn.Outcomes[i].Hits = slices.Clone(fn.Outcomes[i].Hits)
		}
		for i := range fn.Loops {
			fn.Loops[i].Zero, fn.Loops[i].Second = slices.Clone(fn.Loops[i].Zero), slices.Clone(fn.Loops[i].Second)
		}
		r.funcs = append(r.funcs, fn)
	}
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
func (b *Baseline) disk(path, project string) string {
	if b.base.Elsewhere(project) {
		return filepath.Join(project, filepath.FromSlash(path))
	}
	return b.base.Disk(path)
}

func within(dir, path string) bool {
	_, is := hostfs.Within(dir, path)
	return is || dir == path
}

// measures tells whether the run looked at a file, and is false where that is not known.
func (b *Baseline) measures(path, project string) bool {
	if b.settings.ExcludePattern != nil {
		return false
	}
	root, relative := b.base.Root()
	under := func(dirs []string) bool {
		return slices.ContainsFunc(dirs, func(dir string) bool {
			dir = filepath.FromSlash(dir)
			if relative && !filepath.IsAbs(dir) {
				dir = filepath.Join(root, dir)
			}
			if b.base.Elsewhere(project) {
				below, err := filepath.Rel(root, dir)
				if err != nil {
					return false
				}
				dir = filepath.Join(project, below)
			}
			return within(dir, path)
		})
	}
	return under(b.settings.CollectPaths) && !under(b.settings.ExcludePaths)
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
func (r *ran) between(first, last uint32) (by report.Hits, lines, outcomes Count) {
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
func (b *Baseline) tested(project string) review.Tested {
	return func(path string, first, last int) (review.Ran, bool) {
		path = filepath.Join(project, filepath.FromSlash(path))
		ran := review.Ran{Tests: []string{}}
		known := b.files[path]
		if known == nil {
			ran.Unloaded = b.measures(path, project)
			return ran, ran.Unloaded
		}
		by, lines, _ := known.between(uint32(first), uint32(last))
		ran.Covered, ran.Total = lines.Covered, lines.Total
		for _, hit := range by {
			ran.Tests = append(ran.Tests, b.tests.At(hit).String())
		}
		return ran, true
	}
}
