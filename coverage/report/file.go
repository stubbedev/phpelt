package report

import (
	"iter"
	"slices"
	"strconv"
	"strings"
)

// Hits are what ran something, as positions in the table of tests: ascending, each once.
type Hits []uint32

// File is what a run did in one file. Reading into a file again reuses its memory, and with it what
// was taken from it before.
type File struct {
	path      string
	digest    Digest
	lines     []Line
	functions []Function
	place     extent

	// outcomes, loops and hits are the memory that the functions and lines share.
	outcomes []Outcome
	loops    []Loop
	hits     []uint32
	// text has the keys while they are read, and ends where each one ends.
	text []byte
	ends []int
}

// Line is a line that can run, and what ran it.
type Line struct {
	Number uint32
	Hits   Hits
}

// Function is a function of a file, with its branches and loops.
type Function struct {
	Key Key
	// Span is zero where the report does not say it.
	Span     Span
	Outcomes []Outcome
	Loops    []Loop
	// Paths is nil where the run did not record them.
	Paths *Paths
}

// Lines gives the first and last line of a function, where the report tells.
func (f *Function) Lines() (start, end uint32, known bool) {
	if f.Span.Known() {
		return f.Span.StartLine, f.Span.EndLine, true
	}
	return f.Key.at.start, f.Key.at.end, f.Key.kind == ClosureKey
}

// Span is a range of the source, with lines and columns from 1, columns in bytes, and an end that is
// not in it.
type Span struct{ StartLine, StartColumn, EndLine, EndColumn uint32 }

// Known tells whether there is a range at all.
func (s Span) Known() bool { return s.StartLine != 0 }

func (s Span) sound() bool {
	return s.StartLine > 0 && s.StartColumn > 0 && s.EndColumn > 0 &&
		(s.StartLine < s.EndLine || s.StartLine == s.EndLine && s.StartColumn < s.EndColumn)
}

// Kind is what kind of outcome a branch had.
type Kind uint8

const (
	IfTrue Kind = iota
	IfFalse
	ShortCircuit
	Evaluate
	CoalesceValue
	CoalesceFallback
	TernaryValue
	TernaryFallback
	NullsafeNull
	NullsafeValue
	// MatchArm and SwitchCase have a number, that of the arm or case.
	MatchArm
	MatchNoArm
	SwitchCase
	SwitchDefault
	LoopEnter
	LoopSkip
	LoopBack
	LoopExit
	Catch
	Finally
	FinallyException
	// Engine is a jump of the engine itself, and Jump one that the extension could not tell.
	Engine
	Jump
)

var kindNames = []string{
	IfTrue: "IfTrue", IfFalse: "IfFalse", ShortCircuit: "ShortCircuit", Evaluate: "Evaluate",
	CoalesceValue: "CoalesceValue", CoalesceFallback: "CoalesceFallback",
	TernaryValue: "TernaryValue", TernaryFallback: "TernaryFallback",
	NullsafeNull: "NullsafeNull", NullsafeValue: "NullsafeValue",
	MatchArm: "MatchArm", MatchNoArm: "MatchNoArm", SwitchCase: "SwitchCase", SwitchDefault: "SwitchDefault",
	LoopEnter: "LoopEnter", LoopSkip: "LoopSkip", LoopBack: "LoopBack", LoopExit: "LoopExit",
	Catch: "Catch", Finally: "Finally", FinallyException: "FinallyException", Engine: "Engine", Jump: "Jump",
}

func (k Kind) String() string { return kindNames[k] }

func (k Kind) numbered() bool { return k == MatchArm || k == SwitchCase }

// Counts tells whether code is only covered once a test had this outcome. What the engine does of
// its own does not count, nor whether foreach had something to go over, which its loop tells.
func (k Kind) Counts() bool { return k != Engine && k != LoopEnter && k != LoopSkip }

// Outcome is one way out of a branch.
type Outcome struct {
	ID uint32
	// Site is the place in the compiled function. Outcomes of one site are those of one branch.
	Site uint32
	Line uint32
	Kind Kind
	// Arm is the number of the arm or case, from 0, for a kind that has one.
	Arm uint32
	// Span is zero where the report does not say it.
	Span Span
	Hits Hits
}

// Name gives the outcome as the report names it within its function.
func (o *Outcome) Name() string { return outcomeMark + strconv.FormatUint(uint64(o.ID), 10) }

// LoopKind is the shape of a loop in compiled code.
type LoopKind uint8

const (
	Foreach LoopKind = iota
	// PreTest is for and while.
	PreTest
	// PostTest is do.
	PostTest
)

var loopNames = []string{Foreach: "Foreach", PreTest: "PreTest", PostTest: "PostTest"}

func (k LoopKind) String() string { return loopNames[k] }

// Loop is a loop of a function.
type Loop struct {
	ID, Site, Line uint32
	Kind           LoopKind
	// MaySkip tells whether the loop can run zero times, and Zero is what had it do so.
	MaySkip bool
	Zero    Hits
	// Second is what had the loop run twice or more.
	Second Hits
}

// Path gives the path of the file as the report has it. See Base for where that is.
func (f *File) Path() string { return f.path }

// Digest gives that of the source that ran.
func (f *File) Digest() Digest { return f.digest }

// Lines gives the lines that can run, in order.
func (f *File) Lines() []Line { return f.lines }

// Functions gives the functions, sorted by key.
func (f *File) Functions() []Function { return f.functions }

// Ran gives what ran each thing in the file.
func (f *File) Ran() iter.Seq[Hits] {
	return func(yield func(Hits) bool) {
		for hits := range f.allHits() {
			if !yield(*hits) {
				return
			}
		}
	}
}

func (f *File) allHits() iter.Seq[*Hits] {
	return func(yield func(*Hits) bool) {
		for i := range f.lines {
			if !yield(&f.lines[i].Hits) {
				return
			}
		}
		for i := range f.functions {
			if !f.functions[i].allHits(yield) {
				return
			}
		}
	}
}

func (f *Function) allHits(yield func(*Hits) bool) bool {
	for i := range f.Outcomes {
		if !yield(&f.Outcomes[i].Hits) {
			return false
		}
	}
	for i := range f.Loops {
		if !yield(&f.Loops[i].Zero) || !yield(&f.Loops[i].Second) {
			return false
		}
	}
	if f.Paths != nil {
		for i := range f.Paths.Taken {
			if !yield(&f.Paths.Taken[i].Hits) {
				return false
			}
		}
	}
	return true
}

// dropped stands in place of a new number for what is left out.
const dropped = ^uint32(0)

// renumber gives hits their numbers in another table, which has them in the same order. Paths that
// nothing took any more go.
func (f *File) renumber(to []uint32) {
	for hits := range f.allHits() {
		kept := (*hits)[:0]
		for _, hit := range *hits {
			if n := to[hit]; n != dropped {
				kept = append(kept, n)
			}
		}
		*hits = kept
	}
	for i := range f.functions {
		if p := f.functions[i].Paths; p != nil {
			p.Taken = slices.DeleteFunc(p.Taken, func(t TakenPath) bool { return len(t.Hits) == 0 })
		}
	}
}

func (f *File) reset(path string) {
	f.path, f.lines, f.functions, f.outcomes, f.loops, f.hits = path, f.lines[:0], f.functions[:0], f.outcomes[:0], f.loops[:0], f.hits[:0]
	f.text, f.ends = f.text[:0], f.ends[:0]
}

// Without takes lines out of the file, with the branches and loops on them and the functions that
// begin there.
func (f *File) Without(line func(uint32) bool) {
	f.lines = slices.DeleteFunc(f.lines, func(l Line) bool { return line(l.Number) })
	f.functions = slices.DeleteFunc(f.functions, func(fn Function) bool {
		start, _, known := fn.Lines()
		return known && line(start)
	})
	for i := range f.functions {
		fn := &f.functions[i]
		fn.Outcomes = slices.DeleteFunc(fn.Outcomes, func(o Outcome) bool { return line(o.Line) })
		fn.Loops = slices.DeleteFunc(fn.Loops, func(l Loop) bool { return line(l.Line) })
	}
}

// Keep leaves only those hits of lines, branches and loops that count. It is not told of ways through
// functions, which have many lines.
func (f *File) Keep(counts func(ran, line uint32) bool) {
	of := func(hits Hits, line uint32) Hits {
		return slices.DeleteFunc(hits, func(ran uint32) bool { return !counts(ran, line) })
	}
	for i := range f.lines {
		f.lines[i].Hits = of(f.lines[i].Hits, f.lines[i].Number)
	}
	for i := range f.functions {
		fn := &f.functions[i]
		for j := range fn.Outcomes {
			fn.Outcomes[j].Hits = of(fn.Outcomes[j].Hits, fn.Outcomes[j].Line)
		}
		for j := range fn.Loops {
			l := &fn.Loops[j]
			l.Zero, l.Second = of(l.Zero, l.Line), of(l.Second, l.Line)
		}
	}
}

// EvalHost gives the file whose code compiled the code of a path, for code that has no file of its
// own: what eval ran.
func EvalHost(path string) (string, bool) {
	host, found := compiledIn(path)
	for next := found; next; {
		var outer string
		if outer, next = compiledIn(host); next {
			host = outer
		}
	}
	return host, found
}

// compiledIn takes the name that PHP gives to code from a string apart: file(line) : what.
func compiledIn(path string) (string, bool) {
	at, what, found := strings.CutLast(path, ") : ")
	file, line, opened := strings.CutLast(at, "(")
	if !found || !opened || what == "" || file == "" || line == "" {
		return "", false
	}
	return file, strings.Trim(line, "0123456789") == ""
}
