package convert

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Statements tells what php-code-coverage knows of a source.
type Statements interface {
	Statements(path string, src []byte, release codecoverage.Release) (codecoverage.File, error)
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
	size := max(is.Lines, bytes.Count(src, []byte("\n"))+1, int(last)) + 1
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

// measured is a file as the .cov formats have it.
type measured struct {
	statements statements
	covered    covered
	lines      []counted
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
	slices.SortFunc(m.saw, func(a, b saw) int { return cmp.Or(cmp.Compare(a.test, b.test), cmp.Compare(a.line, b.line)) })
	m.covered.apply(m.ran, notRun, &m.statements)
	m.at, m.lines = resized(m.at, len(m.statements.group)), m.lines[:0]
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
			on := &m.lines[m.at[line]-1]
			on.hits = append(on.hits, test)
		}
	}
}

func (m *measured) line(number uint32, isDead bool) {
	if len(m.lines) < cap(m.lines) {
		m.lines = m.lines[:len(m.lines)+1]
	} else {
		m.lines = append(m.lines, counted{})
	}
	on := &m.lines[len(m.lines)-1]
	on.number, on.dead, on.hits = number, isDead, on.hits[:0]
	m.at[number] = len(m.lines)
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

// found is what a file adds to the whole of a .cov.
type found struct {
	disk string
	measured
	counted bool
	// lines and functions are what is put aside of it.
	lines, functions pieces
	ways             []way
	warnings         []string
}

// placed is a file of which the parts are put aside.
type placed struct {
	disk             string
	lines, functions span
}

// Release gives the release of php-code-coverage that a format goes by.
func (c *Options) Release() codecoverage.Release {
	if c.Format == CodeCoverage12 {
		return codecoverage.Release12
	}
	return codecoverage.Release14
}

// codeCoverage writes what php-code-coverage itself would have written of the run.
func (c *conversion) codeCoverage(from *report.Reader, to io.Writer) error {
	aside := spool{Scratch: c.Scratch}
	var files []placed
	var loaded []string
	ran := make([]bool, len(c.header.Tests.Names()))
	err := report.Each(from, func(f *report.File, p *found) error {
		p.disk = c.header.Base.Disk(f.Path())
		p.counted, p.warnings = len(f.Lines()) > 0, p.warnings[:0]
		if !c.wants(f, p.disk) {
			p.disk = ""
			return nil
		}
		if !p.counted {
			return nil
		}
		return c.find(f, p)
	}, func(p *found) error {
		if p.disk == "" {
			return nil
		}
		loaded = append(loaded, p.disk)
		if !p.counted {
			return nil
		}
		for _, warning := range p.warnings {
			c.Warn(warning)
		}
		for _, test := range p.tests {
			ran[test] = true
		}
		lines, err := aside.put(p.lines.end())
		if err != nil {
			return err
		}
		functions, err := aside.put(p.functions.end())
		files = append(files, placed{p.disk, lines, functions})
		return err
	})
	if err != nil {
		return err
	}
	slices.SortFunc(files, func(a, b placed) int { return strings.Compare(a.disk, b.disk) })
	cov := &cov{conversion: c, aside: aside, files: files, loaded: loaded}
	cov.number(ran)
	return cov.write(to)
}

func (c *conversion) find(f *report.File, p *found) error {
	if err := c.measure(f, p); err != nil {
		return err
	}
	p.lines.reset()
	appendCounted(&p.lines, p.measured.lines)
	return c.branches(f, p)
}

// measure finds the lines of a file that php-code-coverage counts, and what ran them.
func (c *conversion) measure(f *report.File, p *found) error {
	src, err := c.unchanged(f, p.disk)
	if err != nil {
		return err
	}
	release := c.Release()
	is, err := c.Statements.Statements(p.disk, src, release)
	if err != nil {
		return err
	}
	var left [][]uint32
	if c.Annotations != nil {
		left = append(left, is.Uncoverable, is.Ignored)
		if c.Deprecated {
			left = append(left, is.Deprecated)
		}
	}
	last := f.Lines()[len(f.Lines())-1].Number
	p.statements.of(src, is, last, release, left...)
	c.target(f, p.disk)
	p.of(f, c.header.Tests)
	return nil
}

func appendCounted(to *pieces, lines []counted) {
	to.array(len(lines))
	for _, line := range lines {
		to.integer(uint64(line.number))
		if line.dead {
			to.null()
			continue
		}
		to.hits(line.hits)
	}
	to.close()
}

// branches adds the functions of a file that have branches, and the tests that took them.
func (c *conversion) branches(f *report.File, p *found) error {
	p.functions.reset()
	branched := 0
	for i := range f.Functions() {
		if p.ways = ways(p.ways[:0], &f.Functions()[i], c.header.Tests); len(p.ways) > 0 {
			branched++
		}
	}
	if branched == 0 {
		return nil
	}
	p.functions.array(branched)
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
		if err := c.function(p, fn, kept); err != nil {
			return fmt.Errorf("%s: %s: %w", p.disk, fn.Key, err)
		}
	}
	p.functions.close()
	slices.Sort(p.tests)
	p.tests = slices.Compact(p.tests)
	return nil
}

func (c *conversion) function(p *found, fn *report.Function, kept int) error {
	out := &p.functions
	out.key(functionName(fn.Key, p.disk))
	out.object(classFunction, 2)
	out.text("branches")
	out.array(kept)
	for _, w := range p.ways {
		if w.left {
			continue
		}
		out.integer(uint64(w.id))
		out.object(classBranch, 7)
		for _, of := range []struct {
			name  string
			value uint32
		}{{"op_start", w.site}, {"op_end", w.site}, {"line_start", w.line}, {"line_end", w.line}} {
			out.text(of.name)
			out.integer(uint64(of.value))
		}
		out.text(propertyHit)
		out.hits(w.hits)
		for _, name := range []string{"out", "out_hit"} {
			out.text(name)
			out.array(0)
			out.close()
		}
		out.close()
	}
	out.close()
	out.text("paths")
	if !c.Paths {
		out.array(0)
	} else if err := c.paths(p, fn); err != nil {
		return err
	}
	out.close()
	out.close()
	return nil
}

func (c *conversion) paths(p *found, fn *report.Function) error {
	if fn.Paths == nil {
		return errors.New("the report has no paths: run the tests with opcov.path_coverage=1")
	}
	gaps := strings.Join(fn.Paths.Gaps.Names(), ", ")
	if fn.Paths.Graph == nil {
		return fmt.Errorf("its paths are not known (%s)", gaps)
	}
	if gaps != "" {
		p.warnings = append(p.warnings, fmt.Sprintf("%s: some paths of %s may be missing as taken: %s", p.disk, fn.Key, gaps))
	}
	branch := func(outcome uint32) *way {
		if i := slices.IndexFunc(p.ways, func(w way) bool { return w.id == outcome }); i >= 0 {
			return &p.ways[i]
		}
		return nil
	}
	list, err := fn.Paths.List(maxPaths, func(outcome uint32) bool {
		w := branch(outcome)
		return w != nil && w.left
	})
	if err != nil {
		return err
	}
	p.functions.array(len(list))
	for _, listed := range list {
		p.functions.integer(listed.Number)
		p.functions.object(classPath, 2)
		p.functions.text("path")
		hits := listed.Hits[:c.header.Tests.Count(listed.Hits)]
		through := slices.DeleteFunc(listed.Outcomes, func(outcome uint32) bool { return branch(outcome) == nil })
		p.functions.array(len(through))
		for i, outcome := range through {
			p.functions.integer(uint64(i))
			p.functions.integer(uint64(outcome))
		}
		p.functions.close()
		p.functions.text(propertyHit)
		if c.Targets != nil {
			hits = slices.DeleteFunc(slices.Clone(hits), func(test uint32) bool {
				return slices.ContainsFunc(through, func(outcome uint32) bool { return !c.Targets.counts(test, p.disk, branch(outcome).line) })
			})
		}
		p.functions.hits(hits)
		p.functions.close()
	}
	return nil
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

// commonRoot gives the directory that all of the sorted paths are in, and what of each is below it.
func commonRoot(files []placed) (root string, below func(disk string) string) {
	switch len(files) {
	case 0:
		return "", nil
	case 1:
		return path.Dir(files[0].disk), path.Base
	}
	first, last := files[0].disk, files[len(files)-1].disk
	end := 0
	for i := 0; i < min(len(first), len(last)) && first[i] == last[i]; i++ {
		if first[i] == '/' {
			end = i + 1
		}
	}
	return cmp.Or(strings.TrimSuffix(first[:end], "/"), "."), func(disk string) string { return disk[end:] }
}

// cov writes the parts of a .cov together.
type cov struct {
	*conversion
	aside  spool
	files  []placed
	loaded []string
	// tests are those that ran, and position where each is among them.
	tests    []uint32
	position []uint32
}

func (c *cov) number(ran []bool) {
	c.position = make([]uint32, len(ran))
	for test, has := range ran {
		if has {
			c.position[test] = uint32(len(c.tests))
			c.tests = append(c.tests, uint32(test))
		}
	}
}

func (c *cov) name(test uint32) string { return c.header.Tests.At(test).Name }

// hit writes one of the hits on something.
func (c *cov) hit(to []byte, i int, test uint32) []byte {
	if c.Format == CodeCoverage12 {
		return appendText(appendInteger(to, uint64(i)), c.name(test))
	}
	return appendInteger(appendInteger(to, uint64(c.position[test])), 1)
}

func (c *cov) write(to io.Writer) error {
	out := &php{to: to, hit: c.hit}
	const opening, closing = "\nreturn \\unserialize(<<<'END_OF_COVERAGE_SERIALIZATION'\n", "\nEND_OF_COVERAGE_SERIALIZATION\n);"
	if c.Format == CodeCoverage12 {
		out.raw("<?php" + opening)
		c.release12(out)
	} else {
		out.raw("<?php // phpunit/php-code-coverage serialization format " + strconv.Itoa(serialFormat) + opening)
		c.release14(out)
	}
	out.raw(closing)
	return out.flush()
}

const (
	serialFormat = 4
	// serialVersion is the php-code-coverage whose format and rules these are.
	serialVersion = "14.5.2"

	classData       = `SebastianBergmann\CodeCoverage\Data\ProcessedCodeCoverageData`
	classFunction   = `SebastianBergmann\CodeCoverage\Data\ProcessedFunctionCoverageData`
	classBranch     = `SebastianBergmann\CodeCoverage\Data\ProcessedBranchCoverageData`
	classPath       = `SebastianBergmann\CodeCoverage\Data\ProcessedPathCoverageData`
	classCoverage   = `SebastianBergmann\CodeCoverage\CodeCoverage`
	classFilter     = `SebastianBergmann\CodeCoverage\Filter`
	classComparator = `SebastianBergmann\Comparator\Comparator`

	propertyHit       = "hit"
	propertyLines     = "lineCoverage"
	propertyFunctions = "functionCoverage"
)

func (c *cov) release14(out *php) {
	root, below := commonRoot(c.files)
	out.array(4)
	out.text("buildInformation")
	out.array(3)
	out.pair("timestamp", "Thu Jan 1 0:00:00 UTC 1970")
	out.text("runtime")
	out.array(3)
	out.pair("name", "PHP")
	out.pair("version", c.header.Generator.PHP)
	out.pair("vendorUrl", "https://www.php.net/")
	out.close()
	out.text("phpCodeCoverage")
	out.array(3)
	out.pair("version", serialVersion)
	out.text("serializationFormat")
	out.integer(serialFormat)
	out.text("driverInformation")
	out.array(2)
	out.pair("name", "opcov")
	out.pair("version", c.header.Generator.Opcov)
	out.close()
	out.close()
	out.close()
	out.pair("basePath", root)

	out.text("codeCoverage")
	out.object(classData, 8)
	out.private(classData, propertyLines)
	c.parts(out, below, func(f placed) span { return f.lines })
	out.private(classData, "testIdToIndex")
	out.array(len(c.tests))
	for i, test := range c.tests {
		out.key(c.name(test))
		out.integer(uint64(i))
		out.spill()
	}
	out.close()
	out.private(classData, "nextTestIndex")
	out.integer(uint64(len(c.tests)))
	out.private(classData, propertyFunctions)
	c.parts(out, below, func(f placed) span { return f.functions })
	out.private(classData, "filesSeededFromStaticAnalysis")
	out.array(0)
	out.close()
	out.flag(classData, "collectsHitCounts", false)
	// Making paths relative leaves the order for the reader to find.
	out.flag(classData, "lineCoverageSorted", len(c.files) == 0)
	out.flag(classData, "functionCoverageSorted", len(c.files) == 0)
	out.close()

	out.text("testResults")
	c.results(out)
	out.close()
}

func (c *cov) release12(out *php) {
	whole := func(disk string) string { return disk }
	out.object(classCoverage, 9)
	out.private(classCoverage, "cacheDirectory")
	out.null()
	out.flag(classCoverage, "checkForUnintentionallyCoveredCode", c.Targets.isStrict())
	out.flag(classCoverage, "includeUncoveredFiles", true)
	out.flag(classCoverage, "ignoreDeprecatedCode", c.Deprecated)
	out.private(classCoverage, "parentClassesExcludedFromUnintentionallyCoveredCodeCheck")
	out.array(1)
	out.integer(0)
	out.text(classComparator)
	out.close()
	out.flag(classCoverage, "useAnnotationsForIgnoringCode", c.Annotations != nil)
	out.private(classCoverage, "filter")
	out.object(classFilter, 2)
	out.private(classFilter, "files")
	out.array(len(c.loaded))
	for _, disk := range c.loaded {
		out.key(disk)
		out.boolean(true)
	}
	out.close()
	out.private(classFilter, "isFileCache")
	out.array(len(c.files))
	for _, f := range c.files {
		out.key(f.disk)
		out.boolean(true)
	}
	out.close()
	out.close()
	out.private(classCoverage, "data")
	out.object(classData, 2)
	out.private(classData, propertyLines)
	c.parts(out, whole, func(f placed) span { return f.lines })
	out.private(classData, propertyFunctions)
	c.parts(out, whole, func(f placed) span { return f.functions })
	out.close()
	out.private(classCoverage, "tests")
	c.results(out)
	out.close()
}

// parts writes what was put aside of each file that has it.
func (c *cov) parts(out *php, name func(disk string) string, part func(f placed) span) {
	size := 0
	for _, f := range c.files {
		if part(f).size > 0 {
			size++
		}
	}
	out.array(size)
	for _, f := range c.files {
		if at := part(f); at.size > 0 {
			out.key(name(f.disk))
			out.pieces(c.aside.open(at))
		}
	}
	out.close()
}

func (c *cov) results(out *php) {
	out.array(len(c.tests))
	for _, test := range c.tests {
		out.key(c.name(test))
		out.array(3)
		out.pair("size", "unknown")
		out.pair("status", "unknown")
		out.text("time")
		out.raw("d:0;")
		out.close()
		out.spill()
	}
	out.close()
}
