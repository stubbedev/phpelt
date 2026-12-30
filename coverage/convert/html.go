package convert

import (
	_ "embed"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/stubbedev/phpelt/coverage/report"
)

//go:embed head.html
var htmlHead string

const (
	htmlIntro   = "<h1>opcov coverage</h1><p>Lines %s, branches %s, functions %s. Counts are numbers of tests; what ran outside every test (the bootstrap, data providers, class setup, between tests) is named beside its line and is not counted.</p>\n"
	htmlSummary = "<table class=\"summary\"><thead><tr><th>File</th><th>Lines</th><th>Branches</th><th>Functions</th></tr></thead><tbody>\n"
	htmlRow     = "<tr><td><a href=\"#f%d\">%s</a></td><td>%s</td><td>%s</td><td>%s</td></tr>\n"
	htmlEnd     = "</body></html>\n"
)

func share(t tally) string { return fmt.Sprintf("%d/%d (%s)", t.covered, t.total, t.percent()) }

// html writes one page with a summary and every source, line by line.
func (c *conversion) html(from *report.Reader, to io.Writer) error {
	type row struct {
		path string
		totals
		at span
	}
	var rows []row
	var all totals
	aside := spool{Scratch: c.Scratch}
	err := each(c, from, func(p *page[totals], src []byte) error {
		p.of = p.view.totals()
		p.text = appendSource(p.text, &p.view, src)
		return nil
	}, func(p *page[totals]) error {
		all.add(p.of)
		at, err := aside.put(p.text)
		rows = append(rows, row{p.view.path, p.of, at})
		return err
	})
	if err != nil {
		return err
	}
	head := fmt.Appendf([]byte(htmlHead), htmlIntro, share(all.lines), share(all.branches), share(all.functions))
	head = append(head, htmlSummary...)
	for i, r := range rows {
		head = fmt.Appendf(head, htmlRow, i, htmlText(r.path), share(r.lines), share(r.branches), share(r.functions))
	}
	if _, err := to.Write(append(head, "</tbody></table>\n"...)); err != nil {
		return err
	}
	for i, r := range rows {
		if _, err := fmt.Fprintf(to, "<section id=\"f%d\">", i); err != nil {
			return err
		}
		if err := aside.copy(to, r.at); err != nil {
			return err
		}
	}
	_, err = io.WriteString(to, htmlEnd)
	return err
}

var htmlEscapes = strings.NewReplacer("&", entityAmpersand, "<", entityLess, ">", entityGreater, `"`, entityQuote)

func htmlText(text string) string { return htmlEscapes.Replace(text) }

// appendSource writes the section of a file but for its start, which has its number.
func appendSource(buf []byte, v *view, src []byte) []byte {
	buf = append(append(append(buf, "<h2>"...), htmlText(v.path)...), "</h2><table class=\"source\">\n"...)
	left, number := v.lines, uint32(0)
	for text := range strings.Lines(utf8Text(src)) {
		number++
		var l line
		if len(left) > 0 && left[0].number == number {
			l, left = left[0], left[1:]
		}
		if line, ended := strings.CutSuffix(text, "\n"); ended {
			text = strings.TrimSuffix(line, "\r")
		}
		buf = append(append(append(buf, "<tr class=\""...), l.class()...), "\"><td class=\"n\">"...)
		buf = append(strconv.AppendUint(buf, uint64(number), 10), "</td><td class=\"t\">"...)
		if l.executable {
			buf = strconv.AppendInt(buf, int64(l.tests), 10)
		}
		buf = append(buf, "</td><td class=\"b\">"...)
		if l.branches.total > 0 {
			buf = fmt.Appendf(buf, "%d/%d", l.branches.covered, l.branches.total)
		}
		buf = append(buf, "</td><td class=\"o\">"...)
		for i, bucket := range l.outside {
			if i > 0 {
				buf = append(buf, ", "...)
			}
			buf = append(buf, htmlText(v.tests.At(bucket).String())...)
		}
		buf = append(append(append(buf, "</td><td class=\"s\">"...), htmlText(text)...), "</td></tr>\n"...)
	}
	return append(buf, "</table></section>\n"...)
}

// class gives the class of the row of a line, by which it is coloured.
func (l *line) class() string {
	switch {
	case !l.executable && l.branches.total == 0:
		return "plain"
	case l.tests == 0 && len(l.outside) > 0:
		return "outside"
	case l.tests == 0:
		return "uncovered"
	case l.branches.covered < l.branches.total:
		return "partial"
	}
	return "covered"
}

// utf8Text puts the replacement character in the place of what is not UTF-8: one for each start of a
// character that goes on wrongly, as browsers do.
func utf8Text(src []byte) string {
	if utf8.Valid(src) {
		return string(src)
	}
	out := make([]byte, 0, len(src)+utf8.UTFMax)
	for len(src) > 0 {
		r, size := utf8.DecodeRune(src)
		if r == utf8.RuneError && size == 1 {
			for size < len(src) && !utf8.FullRune(src[:size+1]) {
				size++
			}
		}
		out, src = utf8.AppendRune(out, r), src[size:]
	}
	return string(out)
}
