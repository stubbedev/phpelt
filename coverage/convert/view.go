package convert

import (
	"cmp"
	"math/bits"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpelt/coverage/report"
)

// tally is how many of something there are, and how many of these a test ran.
type tally struct{ total, covered int }

func (t *tally) count(covered bool) {
	t.total++
	if covered {
		t.covered++
	}
}

func (t *tally) add(other tally) {
	t.total += other.total
	t.covered += other.covered
}

// scaled gives the covered share of a scale, rounded down. All of nothing is covered.
func (t tally) scaled(scale uint64) uint64 {
	if t.total == 0 {
		return scale
	}
	high, low := bits.Mul64(uint64(t.covered), scale)
	share, _ := bits.Div64(high, low, uint64(t.total))
	return share
}

// ratio gives the share from 0 to 1 with at most four decimals.
func (t tally) ratio() string {
	const scale, digits = 10_000, 4
	share := t.scaled(scale)
	whole, rest := strconv.FormatUint(share/scale, 10), share%scale
	if rest == 0 {
		return whole
	}
	decimals := strconv.FormatUint(rest+scale, 10)[1:]
	return whole + "." + strings.TrimRight(decimals[:digits], "0")
}

func (t tally) percent() string { return strconv.FormatUint(t.scaled(100), 10) + "%" }

type totals struct{ lines, branches, functions tally }

func (t *totals) add(other totals) {
	t.lines.add(other.lines)
	t.branches.add(other.branches)
	t.functions.add(other.functions)
}

func (t *totals) line(l *line) {
	if l.executable {
		t.lines.count(l.tests > 0)
	}
	t.branches.add(l.branches)
}

// branch is one way out of a branch or loop, numbered as lcov has it.
type branch struct {
	line, block uint32
	number      uint64
	tests       int
	// reached tells whether a test came by the branch at all.
	reached bool
}

func (b branch) compare(other branch) int {
	return cmp.Or(cmp.Compare(b.line, other.line), cmp.Compare(b.block, other.block), cmp.Compare(b.number, other.number))
}

// line is one that can run, or that has a branch.
type line struct {
	number     uint32
	executable bool
	tests      int
	// outside are the buckets that ran it.
	outside  report.Hits
	branches tally
	// owner is the innermost function around it, and next another line of the same.
	owner, next int
}

// function is one of the file, with its lines if they are known.
type function struct {
	key        report.Key
	start, end uint32
	known      bool
	// unit is the class that it belongs to, or none for the file.
	unit  report.Class
	tests int
	// first is the first of its lines.
	first int
}

// entry gives the line that a function begins to run at.
func (v *view) entry(f *function) uint32 {
	for i := f.first; i != none; i = v.lines[i].next {
		if v.lines[i].executable {
			return v.lines[i].number
		}
	}
	return f.start
}

// none is for a line outside every function, and after the last one of a function.
const none = -1

// view is a file as the formats show it.
type view struct {
	path      string
	tests     report.Tests
	lines     []line
	functions []function
	branches  []branch

	units []report.Class
	// nested has the functions by where they begin, those that are in others last.
	nested []int
	// open has the functions around a line while the lines are given to them.
	open []int
	// seen has for each test the last round in which it was counted.
	seen  []uint32
	round uint32
}

func (v *view) of(f *report.File, tests report.Tests) {
	v.path, v.tests = f.Path(), tests
	v.lines, v.functions, v.branches, v.units, v.nested = v.lines[:0], v.functions[:0], v.branches[:0], v.units[:0], v.nested[:0]
	for i := range f.Functions() {
		fn := &f.Functions()[i]
		start, end, known := fn.Lines()
		v.functions = append(v.functions, function{key: fn.Key, start: start, end: end, known: known, unit: fn.Key.Class(), first: none})
		v.branch(fn, uint32(i))
	}
	v.place()
	slices.SortFunc(v.branches, branch.compare)
	v.list(f.Lines())
	v.own()
	v.count(f.Lines())
	v.classes()
}

func (v *view) branch(fn *report.Function, ordinal uint32) {
	block := 2 * ordinal
	for i := range fn.Outcomes {
		if o := &fn.Outcomes[i]; o.Kind.Counts() {
			v.branches = append(v.branches, branch{line: o.Line, block: block, number: uint64(o.ID), tests: v.tests.Count(o.Hits)})
		}
	}
	for i := range fn.Loops {
		l := &fn.Loops[i]
		zero := branch{line: l.Line, block: block + 1, number: 2 * uint64(l.ID), tests: v.tests.Count(l.Zero)}
		if l.MaySkip {
			v.branches = append(v.branches, zero)
		}
		zero.number, zero.tests = zero.number+1, v.tests.Count(l.Second)
		v.branches = append(v.branches, zero)
	}
}

// place finds which functions are in others, and puts closures into the class of what they are in.
func (v *view) place() {
	for i := range v.functions {
		if v.functions[i].known {
			v.nested = append(v.nested, i)
		}
	}
	slices.SortFunc(v.nested, func(a, b int) int {
		f, g := &v.functions[a], &v.functions[b]
		return cmp.Or(cmp.Compare(f.start, g.start), cmp.Compare(g.end, f.end), cmp.Compare(b, a))
	})
	for at, i := range v.nested {
		inner := &v.functions[i]
		if inner.key.Kind() != report.ClosureKey {
			continue
		}
		// A function of the same lines may come after the closure.
		for at+1 < len(v.nested) && v.functions[v.nested[at+1]].start == inner.start && v.functions[v.nested[at+1]].end == inner.end {
			at++
		}
		for ; at >= 0; at-- {
			outer := &v.functions[v.nested[at]]
			if outer.key.Kind() != report.ClosureKey && outer.end >= inner.end {
				inner.unit = outer.key.Class()
				break
			}
		}
	}
}

// list lays the lines that can run and those with branches together.
func (v *view) list(ran []report.Line) {
	for left := v.branches; len(ran) > 0 || len(left) > 0; {
		l := line{owner: none, next: none}
		if len(ran) == 0 || len(left) > 0 && left[0].line < ran[0].Number {
			l.number = left[0].line
		} else {
			l.number, l.executable = ran[0].Number, true
			l.tests, l.outside = v.tests.Count(ran[0].Hits), v.tests.Outside(ran[0].Hits)
			ran = ran[1:]
		}
		for ; len(left) > 0 && left[0].line == l.number; left = left[1:] {
			left[0].reached = l.tests > 0 || left[0].tests > 0
			l.branches.count(left[0].tests > 0)
		}
		v.lines = append(v.lines, l)
	}
}

// own gives each line to the innermost function around it.
func (v *view) own() {
	open, left := v.open[:0], v.nested
	for i := range v.lines {
		l := &v.lines[i]
		for len(left) > 0 && v.functions[left[0]].start <= l.number {
			open, left = append(open, left[0]), left[1:]
		}
		for len(open) > 0 && v.functions[open[len(open)-1]].end < l.number {
			open = open[:len(open)-1]
		}
		if len(open) > 0 {
			l.owner = open[len(open)-1]
		}
	}
	v.open = open
	for i := len(v.lines) - 1; i >= 0; i-- {
		if owner := v.lines[i].owner; owner != none {
			v.lines[i].next, v.functions[owner].first = v.functions[owner].first, i
		}
	}
}

// count finds how many tests ran a line of each function.
func (v *view) count(ran []report.Line) {
	if tests := len(v.tests.Names()); len(v.seen) < tests {
		v.seen, v.round = make([]uint32, tests), 0
	}
	for i := range v.functions {
		if v.round++; v.round == 0 {
			clear(v.seen)
			v.round = 1
		}
		f := &v.functions[i]
		for at := f.first; at != none; at = v.lines[at].next {
			if !v.lines[at].executable {
				continue
			}
			on, _ := slices.BinarySearchFunc(ran, v.lines[at].number, func(l report.Line, n uint32) int { return cmp.Compare(l.Number, n) })
			for _, test := range ran[on].Hits[:v.lines[at].tests] {
				if v.seen[test] != v.round {
					v.seen[test] = v.round
					f.tests++
				}
			}
		}
	}
}

// classes lists the units of the file, the file itself first.
func (v *view) classes() {
	for i := range v.functions {
		v.units = append(v.units, v.functions[i].unit)
	}
	for i := range v.lines {
		v.units = append(v.units, v.unit(&v.lines[i]))
	}
	slices.SortFunc(v.units, report.Class.Compare)
	v.units = slices.Compact(v.units)
}

func (v *view) unit(l *line) report.Class {
	if l.owner == none {
		return report.Class{}
	}
	return v.functions[l.owner].unit
}

func (v *view) totals() (all totals) {
	for i := range v.lines {
		all.line(&v.lines[i])
	}
	for i := range v.functions {
		if f := &v.functions[i]; f.known {
			all.functions.count(f.tests > 0)
		}
	}
	return all
}

func (v *view) totalsOf(unit report.Class) (all totals) {
	for i := range v.lines {
		if v.unit(&v.lines[i]) == unit {
			all.line(&v.lines[i])
		}
	}
	for i := range v.functions {
		if f := &v.functions[i]; f.known && f.unit == unit {
			all.functions.count(f.tests > 0)
		}
	}
	return all
}
