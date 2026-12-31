package convert

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/ui"
)

// Detail is how much Text tells.
type Detail uint8

const (
	// DetailCovered lists the classes that a test ran below the summary, and DetailAll the others too.
	DetailCovered Detail = iota
	DetailAll
	DetailSummary
)

// Bounds are the shares of a hundred up to which coverage is low, and from which on it is high.
type Bounds struct{ low, high int }

// The bounds that PHPUnit has where nobody gives any.
const (
	DefaultLow  = 50
	DefaultHigh = 90
)

// NewBounds gives bounds that are in order.
func NewBounds(low, high int) (Bounds, error) {
	if low < 0 || high > 100 || low > high {
		return Bounds{}, fmt.Errorf("the bounds %d and %d are not in order from 0 to 100", low, high)
	}
	return Bounds{low, high}, nil
}

// named is a class that Text lists.
type named struct {
	name    string
	methods tally
	scored
}

// texted is what Text has of a file.
type texted struct {
	sum     summed
	classes []named
}

// text writes the summary of php-code-coverage for people.
func (c *conversion) text(from *report.Reader, to io.Writer) error {
	files, _, err := accounts(c, from, func(p *sheet[account[texted]]) error {
		p.of.kept = texted{sum: p.of.summed}
		if c.Detail != DetailSummary {
			p.of.kept.classes = p.of.named()
		}
		return nil
	})
	if err != nil {
		return err
	}
	var all summed
	var classes []named
	for i := range files {
		all.add(&files[i].kept.sum)
		classes = append(classes, files[i].kept.classes...)
	}
	w := texter{conversion: c, branches: all.branches.total > 0, paths: all.paths.total > 0}
	w.summary(&all)
	for _, class := range lastOfEach(classes) {
		if c.Detail == DetailAll || class.lines.covered > 0 {
			w.class(&class)
		}
	}
	_, err = to.Write(append(w.buf, '\n'))
	return err
}

func (o *outline) named() (list []named) {
	for i := range o.units {
		n := named{name: o.units[i].Name}
		for j := range o.units[i].methods {
			if m := &o.units[i].methods[j]; m.lines.total > 0 {
				n.methods.count(m.tested())
				n.include(&m.scored)
			}
		}
		list = append(list, n)
	}
	return list
}

// lastOfEach sorts classes, and leaves the last one of those with the same name.
func lastOfEach(classes []named) []named {
	slices.Reverse(classes)
	slices.SortStableFunc(classes, func(a, b named) int { return strings.Compare(a.name, b.name) })
	return slices.CompactFunc(classes, func(a, b named) bool { return a.name == b.name })
}

type texter struct {
	*conversion
	buf             []byte
	branches, paths bool
}

func (w *texter) colours(of tally) []ui.Attr {
	covered := 100.0
	if of.total > 0 {
		covered = of.hundred()
	}
	switch {
	case covered >= float64(w.Bounds.high):
		return []ui.Attr{ui.Black, ui.OnGreen}
	case covered > float64(w.Bounds.low):
		return []ui.Attr{ui.Black, ui.OnYellow}
	}
	return []ui.Attr{ui.White, ui.OnRed}
}

func (w *texter) summary(all *summed) {
	type row struct {
		text string
		of   tally
	}
	sized := func(label string, of tally) row {
		share := of.truncated("")
		if share != "" {
			share += "%"
		}
		return row{fmt.Sprintf("  %-9s %7s (%d/%d)", label, share, of.covered, of.total), of}
	}
	rows := []row{sized("Classes:", all.units()), sized("Methods:", all.methods)}
	if w.paths {
		rows = append(rows, sized("Paths:", all.paths))
	}
	if w.branches {
		rows = append(rows, sized("Branches:", all.branches))
	}
	rows = append(rows, sized("Lines:", all.lines))
	head := []string{"Code Coverage Report:", "  1970-01-01 00:00:00", "", " Summary:"}
	width := 0
	if w.Detail == DetailSummary {
		head = []string{"Code Coverage Report Summary:"}
		width = len(head[0])
	}
	for _, r := range rows {
		width = max(width, len(r.text))
	}
	bar := func(text string, attrs ...ui.Attr) {
		w.buf = append(append(w.buf, w.Style.Bar(text, width, attrs...)...), '\n')
	}
	w.buf = append(w.buf, "\n\n"...)
	for _, text := range head {
		bar(text, ui.Bold, ui.White, ui.OnBlack)
	}
	for i, r := range rows {
		if i == len(rows)-1 && w.branches && all.unbranched > 0 {
			files, them := "files were", "them"
			if all.unbranched == 1 {
				files, them = "file was", "it"
			}
			w.buf = fmt.Appendf(w.buf, "  * %d %s not loaded during test execution and no branch/path data is available for %s\n", all.unbranched, files, them)
		}
		bar(r.text, w.colours(r.of)...)
	}
}

func (w *texter) class(class *named) {
	const methodDigits, otherDigits = 2, 3
	w.buf = append(append(append(w.buf, '\n'), class.name...), "\n"...)
	part := func(label string, digits int, of tally) {
		share := of.truncated("")
		if share != "" {
			share = fmt.Sprintf("%6s%%", share)
		}
		text := fmt.Sprintf("%s: %s (%*d/%*d)", label, share, digits, of.covered, digits, of.total)
		w.buf = append(append(w.buf, "  "...), w.Style.Paint(text, w.colours(of)...)...)
	}
	part("Methods", methodDigits, class.methods)
	if w.paths {
		w.buf = append(w.buf, ' ')
		part("Paths", otherDigits, class.paths)
	}
	if w.branches {
		w.buf = append(w.buf, ' ')
		part("Branches", otherDigits, class.branches)
	}
	w.buf = append(w.buf, ' ')
	part("Lines", otherDigits, class.lines)
}
