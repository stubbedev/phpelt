package convert

import (
	"fmt"
	"io"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	coberturaType = "<!DOCTYPE coverage SYSTEM \"http://cobertura.sourceforge.net/xml/coverage-04.dtd\">\n"

	tagSources  = "sources"
	tagPackages = "packages"
	tagClasses  = "classes"
	tagMethods  = "methods"
	tagMethod   = "method"
	tagLines    = "lines"
	attrBranch  = "branch"
)

// cobertura writes a package for each file, with a class for each class and one for what is in none.
func (c *conversion) cobertura(from *report.Reader, to io.Writer) error {
	var all totals
	aside := spool{Scratch: c.Scratch}
	err := each(c, from, func(p *page[totals], _ []byte) (err error) {
		p.of = p.view.totals()
		p.text, err = appendCobertura(p.text, &p.view, p.of)
		return err
	}, func(p *page[totals]) error {
		all.add(p.of)
		_, err := aside.put(p.text)
		return err
	})
	if err != nil {
		return err
	}
	x := &xml{buf: []byte(xmlStart + coberturaType)}
	x.open(tagCoverage, append(rates(all),
		count("lines-covered", all.lines.covered),
		count("lines-valid", all.lines.total),
		count("branches-covered", all.branches.covered),
		count("branches-valid", all.branches.total),
		attribute{attrComplexity, noComplexity},
		attribute{"version", c.Version},
		attribute{attrTimestamp, noTimestamp})...)
	if root, relative := c.header.Base.Root(); relative {
		x.open(tagSources)
		x.text("source", root)
		x.close(tagSources)
	}
	x.open(tagPackages)
	if x.err != nil {
		return x.err
	}
	if _, err := to.Write(x.buf); err != nil {
		return err
	}
	if err := aside.copy(to, span{0, aside.end}); err != nil {
		return err
	}
	x.buf = x.buf[:0]
	x.close(tagPackages)
	x.close(tagCoverage)
	_, err = to.Write(x.buf)
	return err
}

func rates(of totals) []attribute {
	return []attribute{{"line-rate", of.lines.ratio()}, {"branch-rate", of.branches.ratio()}}
}

func rated(of totals, before ...attribute) []attribute {
	return append(append(before, rates(of)...), attribute{attrComplexity, noComplexity})
}

func appendCobertura(buf []byte, v *view, all totals) ([]byte, error) {
	const packageDepth = 2
	x := &xml{buf: buf, depth: packageDepth}
	x.open(tagPackage, rated(all, attribute{attrName, v.path})...)
	x.open(tagClasses)
	for _, unit := range v.units {
		name := unit.String()
		if unit == (report.Class{}) {
			name = v.path
		}
		x.open(tagClass, rated(v.totalsOf(unit), attribute{attrName, name}, attribute{"filename", v.path})...)
		x.open(tagMethods)
		for i := range v.functions {
			if f := &v.functions[i]; f.known && f.unit == unit {
				coberturaMethod(x, v, f)
			}
		}
		x.close(tagMethods)
		x.open(tagLines)
		for i := range v.lines {
			if v.unit(&v.lines[i]) == unit {
				coberturaLine(x, &v.lines[i])
			}
		}
		x.close(tagLines)
		x.close(tagClass)
	}
	x.close(tagClasses)
	x.close(tagPackage)
	return x.buf, x.err
}

func coberturaMethod(x *xml, v *view, f *function) {
	var own totals
	for i := f.first; i != none; i = v.lines[i].next {
		own.line(&v.lines[i])
	}
	x.open(tagMethod, rated(own, attribute{attrName, f.key.Member()}, attribute{attrSignature, ""})...)
	x.open(tagLines)
	for i := f.first; i != none; i = v.lines[i].next {
		coberturaLine(x, &v.lines[i])
	}
	x.close(tagLines)
	x.close(tagMethod)
}

func coberturaLine(x *xml, l *line) {
	number, hits := count("number", int(l.number)), count("hits", l.tests)
	if l.branches.total == 0 {
		x.empty(tagLine, number, hits, attribute{attrBranch, "false"})
		return
	}
	x.empty(tagLine, number, hits, attribute{attrBranch, "true"},
		attribute{"condition-coverage", fmt.Sprintf("%s (%d/%d)", l.branches.percent(), l.branches.covered, l.branches.total)})
}
