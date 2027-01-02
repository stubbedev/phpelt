package convert

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"iter"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Code tells what php-code-coverage knows of a source.
type Code interface {
	Statements(release codecoverage.Release) codecoverage.File
	Declared() codecoverage.Units
	Tokens() iter.Seq[codecoverage.SourceToken]
}

// maxPaths is how many paths of one function are listed at most.
const maxPaths = 1 << 16

// status is what php-code-coverage has of a line in one run.
type status uint8

const (
	unknown status = iota
	notRun
	run
	// dead lines stay so whatever ran them.
	dead
)

// statements are the lines of a file as php-code-coverage finds them.
type statements struct {
	release codecoverage.Release
	is      codecoverage.File
	// group is that of each line, and none where a line cannot run or is blank.
	group   []uint32
	blank   []bool
	ignored []bool
}

func resized[T any](list []T, size int) []T {
	list = slices.Grow(list[:0], size)[:size]
	clear(list)
	return list
}

func (s *statements) of(src []byte, is codecoverage.File, last uint32, release codecoverage.Release, left ...[]uint32) {
	size := max(bytes.Count(src, []byte("\n"))+bytes.Count(src, []byte("\r"))+1, int(last)) + 1
	s.release, s.is = release, is
	s.group, s.blank, s.ignored = resized(s.group, size), resized(s.blank, size), resized(s.ignored, size)
	for _, line := range is.Executable {
		s.group[line.Number] = line.Group
	}
	number := 0
	for text := range bytes.Lines(src) {
		number++
		s.blank[number] = len(bytes.Trim(text, " \t\n\r\x00\x0B")) == 0
	}
	for _, lines := range left {
		for _, line := range lines {
			s.ignored[line] = true
		}
	}
}

func (s *statements) ignores(line uint32) bool { return int(line) < len(s.ignored) && s.ignored[line] }

// covered are lines with what a run did on them, in the order in which php-code-coverage comes to
// have them.
type covered struct {
	order  []uint32
	status []status
	// groups has the status of each group of lines.
	groups map[uint32]status
	was    []status
}

func (c *covered) set(line uint32, to status) {
	if c.status[line] == unknown {
		c.order = append(c.order, line)
	}
	c.status[line] = to
}

func (c *covered) keep(wanted func(line uint32) bool) {
	c.order = slices.DeleteFunc(c.order, func(line uint32) bool {
		if wanted(line) {
			return false
		}
		c.status[line] = unknown
		return true
	})
}

// apply makes of the lines that a driver saw what php-code-coverage makes of them.
func (c *covered) apply(ran []uint32, as status, s *statements) {
	c.order, c.status = c.order[:0], resized(c.status, len(s.group))
	for _, line := range ran {
		c.set(line, as)
	}
	c.keep(func(line uint32) bool { return !s.blank[line] && s.group[line] != 0 })
	for _, line := range s.is.Operators {
		if c.status[line] == unknown {
			c.set(line, notRun)
		}
	}
	if c.groups == nil {
		c.groups = map[uint32]status{}
	}
	clear(c.groups)
	if s.release == codecoverage.Release12 {
		c.spread12(s)
	} else {
		c.spread(s)
	}
	for _, line := range s.is.Dead {
		c.set(line, dead)
	}
	c.keep(func(line uint32) bool { return !s.ignored[line] })
}

// spread gives the lines of a group what one of them has.
func (c *covered) spread(s *statements) {
	for _, line := range c.order {
		if group := s.group[line]; c.groups[group] != run {
			c.groups[group] = c.status[line]
		}
	}
	for _, line := range s.is.Executable {
		if of := c.groups[line.Group]; of != unknown && c.status[line.Number] != run {
			c.set(line.Number, of)
		}
	}
}

// spread12 does so in the order of the older releases, which take lines in one after the other.
func (c *covered) spread12(s *statements) {
	c.was = c.was[:0]
	for _, line := range c.order {
		c.was = append(c.was, c.status[line])
	}
	for i, was := range c.was {
		group := s.group[c.order[i]]
		if c.groups[group] == run {
			continue
		}
		if _, met := c.groups[group]; !met || was == run {
			for _, line := range s.is.Executable {
				if line.Group == group {
					c.set(line.Number, was)
				}
			}
		}
		c.groups[group] = was
	}
}

// counted is a line of the result.
type counted struct {
	number uint32
	dead   bool
	hits   report.Hits
}

// saw is that a test ran a line.
type saw struct{ test, line uint32 }

func (s saw) compare(other saw) int {
	return cmp.Or(cmp.Compare(s.test, other.test), cmp.Compare(s.line, other.line))
}

// measured is a file as the .cov formats have it.
type measured struct {
	statements statements
	covered    covered
	counted    []counted
	saw        []saw
	ran        []uint32
	// tests are those that ran anything in the file, sorted.
	tests []uint32
	at    []int
}

func (m *measured) of(f *report.File, tests report.Tests) {
	m.saw, m.ran, m.tests = m.saw[:0], m.ran[:0], m.tests[:0]
	for _, line := range f.Lines() {
		m.ran = append(m.ran, line.Number)
		for _, test := range line.Hits[:tests.Count(line.Hits)] {
			m.saw = append(m.saw, saw{test, line.Number})
		}
	}
	slices.SortFunc(m.saw, saw.compare)
	m.covered.apply(m.ran, notRun, &m.statements)
	m.at, m.counted = resized(m.at, len(m.statements.group)), m.counted[:0]
	for _, line := range m.covered.order {
		m.line(line, m.covered.status[line] == dead)
	}
	for left := m.saw; len(left) > 0; {
		test := left[0].test
		m.tests, m.ran = append(m.tests, test), m.ran[:0]
		for ; len(left) > 0 && left[0].test == test; left = left[1:] {
			m.ran = append(m.ran, left[0].line)
		}
		m.covered.apply(m.ran, run, &m.statements)
		for _, line := range m.covered.order {
			if m.covered.status[line] != run {
				continue
			}
			if m.at[line] == 0 {
				m.line(line, false)
			}
			on := &m.counted[m.at[line]-1]
			on.hits = append(on.hits, test)
		}
	}
}

func (m *measured) line(number uint32, isDead bool) {
	if len(m.counted) < cap(m.counted) {
		m.counted = m.counted[:len(m.counted)+1]
	} else {
		m.counted = append(m.counted, counted{})
	}
	on := &m.counted[len(m.counted)-1]
	on.number, on.dead, on.hits = number, isDead, on.hits[:0]
	m.at[number] = len(m.counted)
}

// way is a branch as the .cov formats have it: one way out, with a number in its function.
type way struct {
	id, site, line uint32
	hits           report.Hits
	left           bool
}

func ways(all []way, fn *report.Function, tests report.Tests) []way {
	first := uint32(0)
	add := func(id, site, line uint32, hits report.Hits) {
		all = append(all, way{id: id, site: site, line: line, hits: hits[:tests.Count(hits)]})
	}
	for i := range fn.Outcomes {
		o := &fn.Outcomes[i]
		first = max(first, o.ID+1)
		if o.Kind.Counts() {
			add(o.ID, o.Site, o.Line, o.Hits)
		}
	}
	for i := range fn.Loops {
		l := &fn.Loops[i]
		if l.MaySkip {
			add(first+2*l.ID, l.Site, l.Line, l.Zero)
		}
		add(first+2*l.ID+1, l.Site, l.Line, l.Second)
	}
	return all
}

// found is a file as php-code-coverage has it.
type found struct {
	measured
	disk     string
	src      []byte
	code     Code
	ways     []way
	warnings []string
}

// sheet is what a format of php-code-coverage makes of a file.
type sheet[T any] struct {
	found
	has  bool
	text []byte
	of   T
}

// sheets works on each file that has lines, and takes the results in the order of the report.
func sheets[T any](c *conversion, from *report.Reader, work func(f *report.File, p *sheet[T]) error, take func(p *sheet[T]) error) error {
	return report.Each(from, func(f *report.File, p *sheet[T]) error {
		p.disk = c.header.Base.Disk(f.Path())
		p.has, p.warnings, p.text = false, p.warnings[:0], p.text[:0]
		if !c.wants(f, p.disk) {
			p.disk = ""
			return nil
		}
		if p.has = len(f.Lines()) > 0; !p.has {
			return nil
		}
		if err := c.measure(f, &p.found); err != nil {
			return err
		}
		return work(f, p)
	}, func(p *sheet[T]) error {
		if p.disk != "" && c.release == codecoverage.Release12 {
			c.loaded = append(c.loaded, p.disk)
		}
		if !p.has {
			return nil
		}
		for _, warning := range p.warnings {
			c.Warn(warning)
		}
		for _, test := range p.tests {
			c.ran[test] = true
		}
		return take(p)
	})
}

// measure finds the lines of a file that php-code-coverage counts, and what ran them.
func (c *conversion) measure(f *report.File, p *found) error {
	src, err := c.unchanged(f, p.disk)
	if err != nil {
		return err
	}
	if p.code, err = c.Code(p.disk, src); err != nil {
		return err
	}
	p.src = src
	is := p.code.Statements(c.release)
	var left [][]uint32
	if c.Annotations != nil {
		left = append(left, is.Uncoverable, is.Ignored)
		if c.Deprecated {
			left = append(left, is.Deprecated)
		}
	}
	last := f.Lines()[len(f.Lines())-1].Number
	p.statements.of(src, is, last, c.release, left...)
	c.target(f, p.disk)
	p.of(f, c.header.Tests)
	return nil
}

// branched counts the functions of a file that have branches.
func (c *conversion) branched(f *report.File, p *found) (n int) {
	for i := range f.Functions() {
		if p.ways = ways(p.ways[:0], &f.Functions()[i], c.header.Tests); len(p.ways) > 0 {
			n++
		}
	}
	return n
}

// eachBranched goes over the functions of a file that have branches, with how many of these are not
// ignored, and adds the tests that took them.
func (c *conversion) eachBranched(f *report.File, p *found, do func(fn *report.Function, kept int) error) error {
	for i := range f.Functions() {
		fn := &f.Functions()[i]
		if p.ways = ways(p.ways[:0], fn, c.header.Tests); len(p.ways) == 0 {
			continue
		}
		kept := 0
		for i := range p.ways {
			w := &p.ways[i]
			p.tests = append(p.tests, w.hits...)
			if w.left = p.statements.ignores(w.line); !w.left {
				kept++
			}
		}
		if err := do(fn, kept); err != nil {
			return fmt.Errorf("%s: %s: %w", p.disk, fn.Key, err)
		}
	}
	slices.Sort(p.tests)
	p.tests = slices.Compact(p.tests)
	return nil
}

func (p *found) way(outcome uint32) *way {
	if i := slices.IndexFunc(p.ways, func(w way) bool { return w.id == outcome }); i >= 0 {
		return &p.ways[i]
	}
	return nil
}

// paths lists the ways through a function, each with the branches that it takes and the tests that
// count for it.
func (c *conversion) paths(p *found, fn *report.Function) ([]report.ListedPath, error) {
	if fn.Paths == nil {
		return nil, errors.New("the report has no paths: run the tests with opcov.path_coverage=1")
	}
	gaps := strings.Join(fn.Paths.Gaps.Names(), ", ")
	if fn.Paths.Graph == nil {
		return nil, fmt.Errorf("its paths are not known (%s)", gaps)
	}
	if gaps != "" {
		p.warnings = append(p.warnings, fmt.Sprintf("%s: some paths of %s may be missing as taken: %s", p.disk, fn.Key, gaps))
	}
	list, err := fn.Paths.List(maxPaths, func(outcome uint32) bool {
		w := p.way(outcome)
		return w != nil && w.left
	})
	for i := range list {
		listed := &list[i]
		listed.Hits = listed.Hits[:c.header.Tests.Count(listed.Hits)]
		listed.Outcomes = slices.DeleteFunc(listed.Outcomes, func(outcome uint32) bool { return p.way(outcome) == nil })
		if c.Targets != nil {
			listed.Hits = slices.DeleteFunc(slices.Clone(listed.Hits), func(test uint32) bool {
				return slices.ContainsFunc(listed.Outcomes, func(outcome uint32) bool { return !c.Targets.counts(test, p.disk, p.way(outcome).line) })
			})
		}
	}
	return list, err
}

// functionName gives the name that Xdebug has for a function, which php-code-coverage goes by.
func functionName(key report.Key, disk string) string {
	class := report.Bytes(key.Class().String())
	if place, unnamed := key.Class().Place(); unnamed {
		class = "class@anonymous@" + disk + ":" + place.String()
	}
	switch key.Kind() {
	case report.MainKey:
		return "{main}"
	case report.MethodKey, report.HookKey:
		return class + "->" + report.Bytes(key.Member())
	case report.ClosureKey:
		place, _ := key.Place()
		lines, rank, ranked := strings.Cut(place.String(), "#")
		if ranked {
			rank = "#" + rank
		}
		return "{closure:" + disk + ":" + lines + "}" + rank
	case report.FunctionKey:
	}
	return report.Bytes(key.String())
}

// rootOf gives the directory that all files are in, which are in the order of their paths, and what
// of each path is below it.
func rootOf[T any](files []T, disk func(*T) string) (root string, below func(disk string) string) {
	switch len(files) {
	case 0:
		return "", nil
	case 1:
		return filepath.Dir(disk(&files[0])), filepath.Base
	}
	first, last := disk(&files[0]), disk(&files[len(files)-1])
	end := 0
	for i := 0; i < min(len(first), len(last)) && first[i] == last[i]; i++ {
		if first[i] == filepath.Separator {
			end = i + 1
		}
	}
	return cmp.Or(strings.TrimSuffix(first[:end], string(filepath.Separator)), "."), func(disk string) string { return disk[end:] }
}
