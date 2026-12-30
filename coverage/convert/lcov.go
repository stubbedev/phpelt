package convert

import (
	"io"
	"strconv"

	"github.com/stubbedev/phpelt/coverage/report"
)

func (c *conversion) lcov(from *report.Reader, to io.Writer) error {
	return each(c, from, func(p *page[struct{}], _ []byte) error {
		p.text = appendLcov(p.text, &p.view, c.header.Base.Disk(p.view.path))
		return nil
	}, func(p *page[struct{}]) error {
		_, err := to.Write(p.text)
		return err
	})
}

func appendLcov(buf []byte, v *view, path string) []byte {
	number := func(before string, n int) { buf = strconv.AppendInt(append(buf, before...), int64(n), 10) }
	buf = append(append(append(buf, "TN:\nSF:"...), path...), '\n')
	for i := range v.functions {
		if f := &v.functions[i]; f.known {
			number("FN:", int(v.entry(f)))
			buf = append(append(append(buf, ','), f.key.String()...), '\n')
		}
	}
	for i := range v.functions {
		if f := &v.functions[i]; f.known {
			number("FNDA:", f.tests)
			buf = append(append(append(buf, ','), f.key.String()...), '\n')
		}
	}
	all := v.totals()
	number("FNF:", all.functions.total)
	number("\nFNH:", all.functions.covered)
	buf = append(buf, '\n')
	for _, b := range v.branches {
		number("BRDA:", int(b.line))
		number(",", int(b.block))
		buf = append(strconv.AppendUint(append(buf, ','), b.number, 10), ',')
		if b.reached {
			number("", b.tests)
		} else {
			buf = append(buf, '-')
		}
		buf = append(buf, '\n')
	}
	number("BRF:", all.branches.total)
	number("\nBRH:", all.branches.covered)
	buf = append(buf, '\n')
	for i := range v.lines {
		if l := &v.lines[i]; l.executable {
			number("DA:", int(l.number))
			number(",", l.tests)
			buf = append(buf, '\n')
		}
	}
	number("LF:", all.lines.total)
	number("\nLH:", all.lines.covered)
	return append(buf, "\nend_of_record\n"...)
}
