package gate

import (
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
)

// Open is something in a function that no test did, and where it is.
type Open struct {
	touched.Lines
	// Span is where on the lines it is, or zero where only these are known.
	report.Span
	// Text says what it is, without the place.
	Text string
}

// Untested gives what no test did of the function: the lines that none ran, the outcomes that none had, and the loops
// that none ran zero times or more than once.
func (f *Function) Untested() []Open {
	var all []Open
	for _, lines := range runs(f.Uncovered) {
		text := "uncovered line"
		if lines.Last > lines.First {
			text += "s"
		}
		all = append(all, Open{Lines: lines, Text: text})
	}
	at := func(line uint32) touched.Lines { return touched.Lines{First: line, Last: line} }
	for i := range f.Unseen {
		o := &f.Unseen[i]
		one := Open{Lines: at(o.Line), Span: o.Span.Span, Text: o.unseen("")}
		if o.Span.Known() {
			one.Lines = touched.Lines{First: o.Span.StartLine, Last: o.Span.EndLine}
		}
		all = append(all, one)
	}
	for i := range f.NeverZero {
		l := &f.NeverZero[i]
		all = append(all, Open{Lines: at(l.Line), Text: l.neverZero(l.placeless())})
	}
	for i := range f.NeverTwice {
		l := &f.NeverTwice[i]
		all = append(all, Open{Lines: at(l.Line), Text: l.neverTwice(l.placeless())})
	}
	return all
}

func (l *Loop) placeless() string { return "loop " + l.ID + " (" + l.Kind + ")" }

// runs gathers lines that follow each other.
func runs(lines []uint32) []touched.Lines {
	var out []touched.Lines
	for _, line := range lines {
		if n := len(out); n > 0 && out[n-1].Last+1 == line {
			out[n-1].Last = line
		} else {
			out = append(out, touched.Lines{First: line, Last: line})
		}
	}
	return out
}
