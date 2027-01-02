package convert

import (
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// placed is a file of which the parts are put aside.
type placed struct {
	disk             string
	lines, functions span
}

// parts are what is put aside of a file.
type parts struct{ lines, functions pieces }

// codeCoverage writes what php-code-coverage itself would have written of the run.
func (c *conversion) codeCoverage(from *report.Reader, to io.Writer) error {
	aside := spool{Scratch: c.Scratch}
	var files []placed
	err := sheets(c, from, func(f *report.File, p *sheet[parts]) error {
		p.of.lines.reset()
		appendCounted(&p.of.lines, p.counted)
		return c.functions(f, p)
	}, func(p *sheet[parts]) error {
		lines, err := aside.put(p.of.lines.end())
		if err != nil {
			return err
		}
		functions, err := aside.put(p.of.functions.end())
		files = append(files, placed{p.disk, lines, functions})
		return err
	})
	if err != nil {
		return err
	}
	slices.SortFunc(files, func(a, b placed) int { return strings.Compare(a.disk, b.disk) })
	cov := &cov{conversion: c, aside: aside, files: files}
	cov.number()
	return cov.write(to)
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

// functions puts those that have branches aside.
func (c *conversion) functions(f *report.File, p *sheet[parts]) error {
	out := &p.of.functions
	out.reset()
	branched := c.branched(f, &p.found)
	if branched == 0 {
		return nil
	}
	out.array(branched)
	err := c.eachBranched(f, &p.found, func(fn *report.Function, kept int) error { return c.function(out, &p.found, fn, kept) })
	out.close()
	return err
}

func (c *conversion) function(out *pieces, p *found, fn *report.Function, kept int) error {
	out.key(functionName(fn.Key, p.disk))
	out.object(classFunction, 2)
	out.text("branches")
	out.array(kept)
	properties := 7
	if c.serial.tellsSource() {
		properties++
	}
	for _, w := range p.ways {
		if w.left {
			continue
		}
		out.integer(uint64(w.id))
		out.object(classBranch, properties)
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
		if c.serial.tellsSource() {
			out.text("source")
			out.null()
		}
		out.close()
	}
	out.close()
	out.text("paths")
	if !c.Paths {
		out.array(0)
	} else {
		list, err := c.paths(p, fn)
		if err != nil {
			return err
		}
		appendPaths(out, list)
	}
	out.close()
	out.close()
	return nil
}

func appendPaths(out *pieces, list []report.ListedPath) {
	out.array(len(list))
	for _, listed := range list {
		out.integer(listed.Number)
		out.object(classPath, 2)
		out.text("path")
		out.array(len(listed.Outcomes))
		for i, outcome := range listed.Outcomes {
			out.integer(uint64(i))
			out.integer(uint64(outcome))
		}
		out.close()
		out.text(propertyHit)
		out.hits(listed.Hits)
		out.close()
	}
}

// cov writes the parts of a .cov together.
type cov struct {
	*conversion
	aside spool
	files []placed
	// tests are those that ran, and position where each is among them.
	tests    []uint32
	position []uint32
}

func (c *cov) number() {
	c.position = make([]uint32, len(c.ran))
	for test, has := range c.ran {
		if has {
			c.position[test] = uint32(len(c.tests))
			c.tests = append(c.tests, uint32(test))
		}
	}
}

func (c *cov) name(test uint32) string { return c.header.Tests.At(test).Name }

// hit writes one of the hits on something.
func (c *cov) hit(to []byte, i int, test uint32) []byte {
	if c.release == codecoverage.Release12 {
		return appendText(appendInteger(to, uint64(i)), c.name(test))
	}
	return appendInteger(appendInteger(to, uint64(c.position[test])), 1)
}

func (c *cov) write(to io.Writer) error {
	out := &php{to: to, hit: c.hit}
	const opening, closing = "\nreturn \\unserialize(<<<'END_OF_COVERAGE_SERIALIZATION'\n", "\nEND_OF_COVERAGE_SERIALIZATION\n);"
	if c.release == codecoverage.Release12 {
		out.raw("<?php" + opening)
		c.release12(out)
	} else {
		out.raw("<?php // phpunit/php-code-coverage serialization format " + strconv.Itoa(c.serial.number) + opening)
		c.release14(out)
	}
	out.raw(closing)
	return out.flush()
}

const (
	// rulesVersion is the php-code-coverage whose rules these are.
	rulesVersion = "14.5.2"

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

// serialization is how a release of php-code-coverage writes its data. It reads that of no other number.
type serialization struct {
	number  int
	version string
}

// The releases 14.3.5 to 14.5, 14.6 and 14.7 each have their own.
var (
	serial4 = serialization{4, rulesVersion}
	serial5 = serialization{5, "14.6.0"}
	serial6 = serialization{6, "14.7.3"}
)

// tellsSource tells whether a branch has a place for how its line was found.
func (s serialization) tellsSource() bool { return s.number >= serial6.number }

func (c *cov) release14(out *php) {
	root, below := rootOf(c.files, func(f *placed) string { return f.disk })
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
	out.pair("version", c.serial.version)
	out.text("serializationFormat")
	out.integer(uint64(c.serial.number))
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
