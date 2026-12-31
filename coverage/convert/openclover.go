package convert

import (
	"io"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// cloverComplexity is that of a class or a function, which a project counts once by its name.
type cloverComplexity struct {
	name       string
	function   bool
	complexity int
}

// openClovered is what OpenClover has of a file.
type openClovered struct {
	namespace  string
	sum        summed
	complexity []cloverComplexity
}

func (o *openClovered) total() (complexity int) {
	for _, of := range o.complexity {
		complexity += of.complexity
	}
	return complexity
}

// openMetrics writes the sums, which each kind of element has some of its own before.
func openMetrics(x *xml, complexity int, all *summed, own ...attribute) {
	x.empty(tagMetrics, append(own,
		count(attrComplexity, complexity),
		count("elements", all.methods.total+all.lines.total+all.branches.total),
		count("coveredelements", all.methods.covered+all.lines.covered+all.branches.covered),
		count("conditionals", all.branches.total),
		count("coveredconditionals", all.branches.covered),
		count("statements", all.lines.total),
		count("coveredstatements", all.lines.covered),
		count("methods", all.methods.total),
		count("coveredmethods", all.methods.covered),
	)...)
}

func sizes(all *summed, before ...attribute) []attribute {
	return append(before, count("loc", all.loc), count("ncloc", all.loc-all.comments), count("classes", all.units().total))
}

// openClover writes the reports of OpenClover, which has a package for each namespace.
func (c *conversion) openClover(from *report.Reader, to io.Writer) error {
	files, aside, err := accounts(c, from, func(p *sheet[account[openClovered]]) error {
		p.text, p.of.kept = appendOpenClover(p.text, &p.of.outline, p.disk)
		return nil
	})
	if err != nil {
		return err
	}
	type packaged struct {
		name       string
		files      []span
		sum        summed
		complexity int
	}
	var packages []*packaged
	byName := map[string]*packaged{}
	type counted struct {
		name     string
		function bool
	}
	complexities := map[counted]int{}
	var all summed
	complexity := 0
	for i := range files {
		f := &files[i]
		in := byName[f.kept.namespace]
		if in == nil {
			in = &packaged{name: f.kept.namespace}
			byName[in.name] = in
			packages = append(packages, in)
		}
		in.files = append(in.files, f.at)
		in.sum.add(&f.kept.sum)
		in.complexity += f.kept.total()
		all.add(&f.kept.sum)
		for _, of := range f.kept.complexity {
			key := counted{of.name, of.function}
			complexity += of.complexity - complexities[key]
			complexities[key] = of.complexity
		}
	}
	x := &xml{buf: []byte(xmlStart), as: document}
	x.open(tagCoverage, attribute{"clover", serialVersion}, attribute{"generated", noTimestamp})
	x.open(tagProject, attribute{attrTimestamp, noTimestamp}, attribute{attrName, "OpenClover Coverage"})
	openMetrics(x, complexity, &all, sizes(&all, count("files", all.files))...)
	for _, in := range packages {
		x.open(tagPackage, attribute{attrName, in.name})
		openMetrics(x, in.complexity, &in.sum)
		if err := x.flush(to); err != nil {
			return err
		}
		for _, at := range in.files {
			if err := aside.copy(to, at); err != nil {
				return err
			}
		}
		x.close(tagPackage)
	}
	x.close(tagProject)
	x.close(tagCoverage)
	return x.flush(to)
}

func appendOpenClover(buf []byte, o *outline, disk string) ([]byte, openClovered) {
	const depth = 3
	kept := openClovered{namespace: globalPackage, sum: o.summed, complexity: make([]cloverComplexity, 0, len(o.units)+len(o.functions))}
	for i := range o.units {
		if u := &o.units[i]; u.Namespace != "" {
			kept.namespace = u.Namespace
		}
		kept.complexity = append(kept.complexity, cloverComplexity{o.units[i].Name, false, o.units[i].complexity})
	}
	for i := range o.functions {
		kept.complexity = append(kept.complexity, cloverComplexity{o.functions[i].Name, true, o.functions[i].complexity})
	}
	x := &xml{buf: buf, depth: depth, as: document}
	x.open(tagFile, attribute{attrName, disk[strings.LastIndexByte(disk, '/')+1:]}, attribute{attrPath, disk})
	openMetrics(x, kept.total(), &o.summed, sizes(&o.summed)...)
	for i := range o.units {
		u := &o.units[i]
		of := summed{lines: u.lines, branches: u.branches}
		for j := range u.methods {
			if m := &u.methods[j]; m.lines.total > 0 {
				of.methods.count(m.tested())
			}
		}
		x.open(tagClass, attribute{attrName, strings.ReplaceAll(u.Name, u.Namespace+`\`, "")})
		openMetrics(x, u.complexity, &of)
		x.close(tagClass)
	}
	o.eachOpenLine(x)
	x.close(tagFile)
	return x.buf, kept
}

// eachOpenLine writes the lines, in which a method takes the place of the line that it begins on.
func (o *outline) eachOpenLine(x *xml) {
	starts := resized(o.owners, len(o.tests))
	for i := range o.callables[:len(o.callables)-len(o.functions)] {
		if m := &o.callables[i]; m.lines.total > 0 {
			starts[m.Start] = i + 1
		}
	}
	for number, tests := range o.tests {
		if at := starts[number]; at > 0 {
			m := &o.callables[at-1]
			x.empty(tagLine, count(attrNum, number), attribute{attrType, "method"}, count(attrComplexity, m.complexity),
				count(attrCount, o.most(m.Callable)), attribute{attrSignature, m.Signature}, attribute{"visibility", m.Visibility.String()})
		} else if tests != none {
			x.empty(tagLine, count(attrNum, number), attribute{attrType, "stmt"}, count(attrCount, tests))
		}
	}
	o.owners = starts
}

// most gives how many tests ran the line of a method that most of them ran.
func (o *outline) most(of *codecoverage.Callable) (tests int) {
	for _, n := range o.tests[of.Start : of.End+1] {
		tests = max(tests, n)
	}
	return tests
}
