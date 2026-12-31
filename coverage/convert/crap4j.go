package convert

import (
	"io"
	"strconv"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	// DefaultThreshold is the CRAP index from which PHPUnit takes a method for crap.
	DefaultThreshold = 30

	// globalPackage is where php-code-coverage puts what is in no namespace.
	globalPackage = "global"

	attrCrap = "crap"
)

// crap is what Crap4J sums up of methods.
type crap struct {
	methods, crappy int
	load, total     float64
}

// crap4j writes the CRAP index of every method, which grows with its complexity and shrinks with
// what the tests cover of it.
func (c *conversion) crap4j(from *report.Reader, to io.Writer) error {
	files, aside, err := accounts(c, from, func(p *sheet[account[crap]]) error {
		p.text, p.of.kept = c.appendCrap(p.text, &p.of.outline)
		return nil
	})
	if err != nil {
		return err
	}
	var all crap
	for _, f := range files {
		all.methods += f.kept.methods
		all.crappy += f.kept.crappy
		all.load += f.kept.load
		all.total += f.kept.total
	}
	share := "0"
	if all.methods > 0 {
		share = shownFloat(rounded(float64(100*all.crappy)/float64(all.methods), 2))
	}
	const result, stats, methods = "crap_result", "stats", "methods"
	x := &xml{buf: []byte(xmlStart), as: document}
	x.open(result)
	x.empty(tagProject)
	x.text(attrTimestamp, "1970-01-01 00:00:00")
	x.open(stats)
	x.text(attrName, "Method Crap Stats")
	x.text("methodCount", strconv.Itoa(all.methods))
	x.text("crapMethodCount", strconv.Itoa(all.crappy))
	x.text("crapLoad", shownFloat(rounded(all.load, 0)))
	x.text("totalCrap", shownFloat(all.total))
	x.text("crapMethodPercent", share)
	x.close(stats)
	if all.methods == 0 {
		x.empty(methods)
		x.close(result)
		return x.flush(to)
	}
	x.open(methods)
	if err := x.flush(to); err != nil {
		return err
	}
	for _, f := range files {
		if err := aside.copy(to, f.at); err != nil {
			return err
		}
	}
	x.close(methods)
	x.close(result)
	return x.flush(to)
}

func (c *conversion) appendCrap(buf []byte, o *outline) ([]byte, crap) {
	const depth, method = 2, "method"
	x := &xml{buf: buf, depth: depth, as: document}
	var sum crap
	namespace := globalPackage
	for i := range o.units {
		u := &o.units[i]
		if u.Namespace != "" {
			namespace = u.Namespace
		}
		for j := range u.methods {
			m := &u.methods[j]
			index, coverage, load := numberOf(m.crap()), m.coverage(), 0.0
			if index >= float64(c.Threshold) {
				sum.crappy++
				load = float64(m.complexity)*(1-coverage/100) + float64(m.complexity)/float64(c.Threshold)
			}
			sum.methods++
			sum.total += index
			sum.load += load
			x.open(method)
			x.text(tagPackage, namespace)
			x.text("className", u.Name)
			x.text("methodName", m.Name)
			x.text("methodSignature", m.Signature)
			x.text("fullMethod", m.Signature)
			x.text(attrCrap, shownFloat(rounded(index, 2)))
			x.text(attrComplexity, strconv.Itoa(m.complexity))
			x.text(tagCoverage, shownFloat(rounded(coverage, 2)))
			x.text("crapLoad", shownFloat(rounded(load, 0)))
			x.close(method)
		}
	}
	return x.buf, sum
}
