package convert

import (
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	tagProject = "project"
	tagFile    = "file"
	tagMetrics = "metrics"
	attrNum    = "num"
	attrType   = "type"
	attrCount  = "count"
)

// clovered is what Clover sums up of a file, a package or a project.
type clovered struct {
	totals
	classes, files, packages int
}

func (c *clovered) add(other clovered) {
	c.totals.add(other.totals)
	c.classes += other.classes
	c.files += other.files
	c.packages += other.packages
}

// metrics writes the sums, which each kind of element has some of its own of.
func metrics(x *xml, all totals, own ...attribute) {
	x.empty(tagMetrics, append(own,
		attribute{attrComplexity, noComplexity},
		count("methods", all.functions.total),
		count("coveredmethods", all.functions.covered),
		count("conditionals", all.branches.total),
		count("coveredconditionals", all.branches.covered),
		count("statements", all.lines.total),
		count("coveredstatements", all.lines.covered),
		count("elements", all.lines.total+all.branches.total+all.functions.total),
		count("coveredelements", all.lines.covered+all.branches.covered+all.functions.covered),
	)...)
}

// cloverFile is a file that was put aside, with the namespace of its first class that has one.
type cloverFile struct {
	namespace string
	sum       clovered
	at        span
}

func namespaceOf(class report.Class) string {
	if !class.Named() {
		return ""
	}
	namespace, _, found := strings.CutLast(class.String(), `\`)
	if !found {
		return ""
	}
	return namespace
}

// clover writes the Clover of php-code-coverage, which has a package for each namespace.
func (c *conversion) clover(from *report.Reader, to io.Writer) error {
	packages := map[string][]cloverFile{}
	aside := spool{Scratch: c.Scratch}
	err := each(c, from, func(p *page[cloverFile], _ []byte) (err error) {
		p.text, p.of, err = appendClover(p.text, &p.view, c.header.Base.Location(p.view.path))
		return err
	}, func(p *page[cloverFile]) (err error) {
		p.of.at, err = aside.put(p.text)
		packages[p.of.namespace] = append(packages[p.of.namespace], p.of)
		return err
	})
	if err != nil {
		return err
	}
	var all clovered
	sums := make(map[string]clovered, len(packages))
	names := slices.Sorted(maps.Keys(packages))
	for _, name := range names {
		var sum clovered
		for _, f := range packages[name] {
			sum.add(f.sum)
		}
		if name != "" {
			sum.packages = 1
		}
		sums[name] = sum
		all.add(sum)
	}
	x := &xml{buf: []byte(xmlStart)}
	flush := func() error {
		_, err := to.Write(x.buf)
		x.buf = x.buf[:0]
		return err
	}
	x.open(tagCoverage, attribute{"clover", c.Version}, attribute{"generated", noTimestamp})
	x.open(tagProject, attribute{attrTimestamp, noTimestamp})
	metrics(x, all.totals, count("packages", all.packages), count("files", all.files), count("classes", all.classes))
	for _, name := range names {
		if name != "" {
			x.open(tagPackage, attribute{attrName, name})
			metrics(x, sums[name].totals, count("files", sums[name].files), count("classes", sums[name].classes))
		}
		if err := flush(); err != nil {
			return err
		}
		for _, f := range packages[name] {
			if err := aside.copy(to, f.at); err != nil {
				return err
			}
		}
		if name != "" {
			x.close(tagPackage)
		}
	}
	x.close(tagProject)
	x.close(tagCoverage)
	if x.err != nil {
		return x.err
	}
	return flush()
}

func appendClover(buf []byte, v *view, location string) ([]byte, cloverFile, error) {
	const alone, inPackage = 2, 3
	f := cloverFile{sum: clovered{totals: v.totals(), files: 1}}
	for _, unit := range v.units {
		if unit == (report.Class{}) {
			continue
		}
		f.sum.classes++
		if f.namespace == "" {
			f.namespace = namespaceOf(unit)
		}
	}
	x := &xml{buf: buf, depth: alone}
	if f.namespace != "" {
		x.depth = inPackage
	}
	x.open(tagFile, attribute{attrName, location}, attribute{"path", location})
	metrics(x, f.sum.totals, count("classes", f.sum.classes))
	for _, unit := range v.units {
		if unit == (report.Class{}) {
			continue
		}
		named := []attribute{{attrName, unit.String()}}
		if namespace := namespaceOf(unit); namespace != "" {
			named = append(named, attribute{"namespace", namespace})
		}
		x.open(tagClass, named...)
		metrics(x, v.totalsOf(unit))
		x.close(tagClass)
	}
	v.eachCloverLine(func(l *line, f *function) {
		switch {
		case f != nil:
			x.empty(tagLine, count(attrNum, int(f.start)), attribute{attrType, "method"}, attribute{attrName, f.key.Member()},
				attribute{attrComplexity, noComplexity}, count(attrCount, f.tests))
		case l.branches.total > 0:
			x.empty(tagLine, count(attrNum, int(l.number)), attribute{attrType, "cond"}, count(attrCount, l.tests),
				count("truecount", l.branches.covered), count("falsecount", l.branches.total-l.branches.covered))
		default:
			x.empty(tagLine, count(attrNum, int(l.number)), attribute{attrType, "stmt"}, count(attrCount, l.tests))
		}
	})
	x.close(tagFile)
	return x.buf, f, x.err
}

// eachCloverLine goes over the lines, in which a function takes the place of the line that it begins
// on. Of functions on one line the last one does.
func (v *view) eachCloverLine(do func(l *line, f *function)) {
	lines, starts := v.lines, v.nested
	for len(lines) > 0 || len(starts) > 0 {
		if len(starts) == 0 || len(lines) > 0 && lines[0].number < v.functions[starts[0]].start {
			do(&lines[0], nil)
			lines = lines[1:]
			continue
		}
		start, last := v.functions[starts[0]].start, 0
		for ; len(starts) > 0 && v.functions[starts[0]].start == start; starts = starts[1:] {
			last = max(last, starts[0])
		}
		if len(lines) > 0 && lines[0].number == start {
			lines = lines[1:]
		}
		do(nil, &v.functions[last])
	}
}
