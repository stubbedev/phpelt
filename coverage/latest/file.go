package latest

import (
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/format"

	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
)

// State is what the tests did of a line.
type State uint8

const (
	// Ran is of a line that ran, and Partly of one that did with something left open on it.
	Ran State = iota
	Partly
	// Unrun is of a line that no test ran, and Impossible of one that cannot run.
	Unrun
	Impossible
)

var states = [...]string{Ran: "ran", Partly: "partly", Unrun: "unrun", Impossible: "impossible"}

func (s State) String() string { return states[s] }

// MarshalText writes it as String does.
func (s State) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// Line is a line that can run, by its number now.
type Line struct {
	Number uint32
	State  State
	hits   report.Hits
}

// Function is a function that the report has.
type Function struct {
	// Name is as code names it.
	Name string
	// Changed tells that it is not as it was when the tests ran, so that what they do of it now is not known.
	Changed bool
	hits    report.Hits
}

// File is what the report says of a file with the text that it has now.
type File struct {
	// Older tells that the report is of another text, of which nothing is known. Nothing else is there then.
	Older bool
	// Open are what no test did, where all lines of it are as they were.
	Open []gate.Open
	// Lines are those that are as they were, in order.
	Lines     []Line
	Functions []Function
	tests     report.Tests
}

// Line gives a line by its number now.
func (f *File) Line(number uint32) (Line, bool) {
	at, is := slices.BinarySearchFunc(f.Lines, number, func(l Line, number uint32) int { return int(int64(l.Number) - int64(number)) })
	if !is {
		return Line{}, false
	}
	return f.Lines[at], true
}

// Function gives a function by its name.
func (f *File) Function(name string) (Function, bool) {
	at := slices.IndexFunc(f.Functions, func(fn Function) bool { return fn.Name == name })
	if at < 0 {
		return Function{}, false
	}
	return f.Functions[at], true
}

// RanBy are the tests that ran something, and what did so outside of every test.
type RanBy struct {
	tests report.Tests
	hits  report.Hits
}

// By tells what ran a line.
func (f *File) By(l Line) RanBy { return RanBy{f.tests, l.hits} }

// Through tells what ran any line of a function.
func (f *File) Through(fn Function) RanBy { return RanBy{f.tests, fn.hits} }

// Tests counts the tests.
func (r RanBy) Tests() int { return r.tests.Count(r.hits) }

// Names gives the names of the first tests, up to a number of them.
func (r RanBy) Names(most int) []string { return r.named(r.hits[:min(r.Tests(), most)]) }

// Outside gives what is no test.
func (r RanBy) Outside() []string { return r.named(r.tests.Outside(r.hits)) }

func (r RanBy) named(hits report.Hits) []string {
	names := make([]string, len(hits))
	for i, hit := range hits {
		names[i] = r.tests.At(hit).String()
	}
	return names
}

// known is what is held of a file that was asked for.
type known struct {
	lock sync.Mutex
	// read tells that the report was asked for the file, and ran is nil where it does not have it.
	read bool
	ran  *report.File
	// searched tells that the text of the report was looked for where it may be besides in the editor.
	searched  bool
	evaluated *evaluated
	// last is what was told of the text that was asked for last.
	last *File
	text string
}

// evaluated is a file as it was when the tests ran, with what they did.
type evaluated struct {
	src       string
	tests     report.Tests
	open      []gate.Open
	lines     []Line
	functions []placed
}

type placed struct {
	Function
	lines touched.Lines
}

func (k *known) evaluate(path, src string, tests report.Tests, project Project) error {
	return project.Code(path, src, func(code *gate.Code) error {
		found, err := gate.Evaluate(path, code, k.ran, tests)
		if err != nil {
			return &Unsound{path, err}
		}
		e := &evaluated{src: src, tests: tests}
		impossible, partly := map[uint32]bool{}, map[uint32]bool{}
		for i := range found.Functions {
			f := &found.Functions[i]
			for _, line := range f.Unreachable {
				impossible[line.Number] = true
			}
			for _, open := range f.Untested() {
				partly[open.First] = true
				if found.Untyped && open.Known() {
					open.Text += "; no types rule anything out, as the file was changed before it was looked at"
				}
				e.open = append(e.open, open)
			}
		}
		for _, line := range k.ran.Lines() {
			one := Line{Number: line.Number, hits: line.Hits}
			switch {
			case impossible[line.Number]:
				one.State = Impossible
			case len(line.Hits) == 0:
				one.State = Unrun
			case partly[line.Number]:
				one.State = Partly
			}
			e.lines = append(e.lines, one)
		}
		for i := range found.Functions {
			f := &found.Functions[i]
			if f.Key.Kind() != report.FunctionKey && f.Key.Kind() != report.MethodKey {
				continue
			}
			at := touched.Lines{First: f.Span.StartLine, Last: f.Span.EndLine}
			e.functions = append(e.functions, placed{Function{Name: f.Name, hits: e.through(at)}, at})
		}
		k.evaluated = e
		return nil
	})
}

// through gives all that ran any of some lines.
func (e *evaluated) through(lines touched.Lines) (all report.Hits) {
	for _, l := range e.lines {
		if l.Number >= lines.First && l.Number <= lines.Last {
			all = append(all, l.hits...)
		}
	}
	slices.Sort(all)
	return slices.Clip(slices.Compact(all))
}

// moves tell where the lines of a text are in another. It is nil for the same text.
type moves []uint32

// lines gives where some lines are now, if all of them are still there with nothing between them.
func (m moves) lines(at touched.Lines) (touched.Lines, bool) {
	if m == nil {
		return at, true
	}
	if at.First == 0 || int(at.Last) > len(m) {
		return at, false
	}
	first := m[at.First-1]
	for i := at.First; i <= at.Last; i++ {
		if m[i-1] == 0 || m[i-1]-first != i-at.First {
			return at, false
		}
	}
	return touched.Lines{First: first, Last: first + at.Last - at.First}, true
}

// in moves what is known to where it is in another text.
func (e *evaluated) in(now string) *File {
	var moved moves
	if now != e.src {
		moved = format.Moved(e.src, now)
	}
	f := &File{tests: e.tests, Open: make([]gate.Open, 0, len(e.open)), Lines: make([]Line, 0, len(e.lines)), Functions: make([]Function, len(e.functions))}
	for _, open := range e.open {
		at, still := moved.lines(open.Lines)
		if !still {
			continue
		}
		if open.Known() {
			open.StartLine += at.First - open.First
			open.EndLine += at.First - open.First
		}
		open.Lines = at
		f.Open = append(f.Open, open)
	}
	for _, line := range e.lines {
		if at, still := moved.lines(touched.Lines{First: line.Number, Last: line.Number}); still {
			line.Number = at.First
			f.Lines = append(f.Lines, line)
		}
	}
	for i, fn := range e.functions {
		_, still := moved.lines(fn.lines)
		f.Functions[i] = fn.Function
		f.Functions[i].Changed = !still
	}
	return f
}
