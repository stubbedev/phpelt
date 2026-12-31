package gate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/branches/ruledout"
	"github.com/stubbedev/phpkit/compiled"

	"github.com/stubbedev/phpelt/coverage/report"
)

// evaluation lays the report of a file over its code.
type evaluation struct {
	*Code
	path   string
	ran    *report.File
	tests  report.Tests
	rule   *PathRule
	marked marked
	paths  pathReader
}

// evaluating begins an evaluation of the code that ran.
func evaluating(path string, code *Code, ran *report.File, tests report.Tests, rule *PathRule) (*evaluation, error) {
	if report.DigestOf([]byte(code.Text)) != ran.Digest() {
		return nil, fmt.Errorf("%s changed since the report was written", path)
	}
	e := &evaluation{Code: code, ran: ran, tests: tests, rule: rule, path: path}
	e.markers()
	return e, nil
}

func (e *evaluation) function(unit int) (*Function, error) {
	key, err := e.key(e.ran.Path(), unit)
	if err != nil {
		return nil, err
	}
	f := &Function{
		Key: key, Name: key.String(), Span: Span{e.span(e.Branches.Units[unit].Span)}, Uncovered: []uint32{}, Unseen: []Outcome{}, NeverZero: []Loop{}, NeverTwice: []Loop{}, Markers: []Stray{},
		Unreachable: []Line{}, Impossible: []Outcome{}, NeverEmpty: []Loop{}, NeverRepeated: []Loop{}, OnlyOutside: []Outside{},
	}
	f.Markers = append(f.Markers, e.marked.stray[unit]...)
	e.lines(f, unit)
	if ran := e.functionOf(key, unit); ran != nil {
		f.InReport = true
		places := e.located(unit, ran.Outcomes)
		loops := e.loops(unit, ran.Loops)
		e.outcomes(f, ran, places)
		e.eachLoop(f, ran, loops)
		if f.Paths, err = e.through(f, unit, ran, places); err != nil {
			return nil, err
		}
	}
	slices.SortStableFunc(f.Markers, compareStrays)
	return f, nil
}

// functionOf finds a function of the code in the report. Of several of one name, which a condition
// chooses from, the report has the one that was compiled.
func (e *evaluation) functionOf(key report.Key, unit int) *report.Function {
	all := e.ran.Functions()
	for i := range all {
		if all[i].Key.String() != key.String() {
			continue
		}
		if start, _, known := all[i].Lines(); known && unit > 0 {
			if span := e.Branches.Units[unit].Span; start < e.line(span.Start) || start > e.ends(span) {
				continue
			}
		}
		return &all[i]
	}
	return nil
}

func (e *evaluation) lines(f *Function, unit int) {
	last := e.ends(e.Branches.Units[unit].Span)
	for _, l := range e.ran.Lines() {
		if e.owner(l.Number) != unit {
			continue
		}
		ends, marked := e.marked.ends[unit]
		marked = marked && l.Number == last
		because := e.whyUnreached(l.Number)
		if len(l.Hits) > 0 {
			if marked {
				f.Markers = append(f.Markers, Stray{ends.line, fmt.Sprintf("the marker is stale: line %d ran in %s", l.Number, e.listed(l.Hits))})
			}
			continue
		}
		switch {
		case because != nil:
			f.Unreachable = append(f.Unreachable, Line{l.Number, *because})
			if marked {
				f.Markers = append(f.Markers, Stray{ends.line, fmt.Sprintf("the marker is redundant: line %d cannot run: %s", l.Number, because)})
			}
		case marked:
			f.Unreachable = append(f.Unreachable, Line{l.Number, *byMarker(ends)})
		default:
			f.Uncovered = append(f.Uncovered, l.Number)
		}
	}
}

// ranIn gives the lines of a unit with what ran them.
func (e *evaluation) ranIn(unit int) []Ran {
	all := []Ran{}
	for _, l := range e.ran.Lines() {
		if e.owner(l.Number) != unit {
			continue
		}
		one := Ran{Number: l.Number, Tests: e.names(l.Hits[:e.tests.Count(l.Hits)])}
		if len(l.Hits) > 0 {
			one.Outside = e.names(e.tests.Outside(l.Hits))
		}
		all = append(all, one)
	}
	return all
}

// whyUnreached tells why a line cannot run, if that is proven.
func (e *evaluation) whyUnreached(line uint32) *Because {
	for _, l := range e.unreached {
		if l.Grounds != ruledout.Proven || line < l.First || line > l.Last {
			continue
		}
		b := &Because{By: ByType, Is: facts[ruledout.Unreached].name, text: facts[ruledout.Unreached].text}
		if st, is := ast.As[ast.ExprStmt](e.Tree.Node(l.By)); is && e.ends(st.Span()) < line {
			b.Type = e.typeOf(st.Expr().ID())
			b.text = "the statement before it has type " + b.Type
		}
		return b
	}
	return nil
}

func (e *evaluation) names(hits report.Hits) []string {
	names := make([]string, len(hits))
	for i, hit := range hits {
		names[i] = e.tests.At(hit).String()
	}
	return names
}

func (e *evaluation) listed(hits report.Hits) string { return strings.Join(e.names(hits), ", ") }

func (e *evaluation) shown(o *report.Outcome) Outcome {
	kind := o.Kind.String()
	if kinds[o.Kind].numbered {
		kind = fmt.Sprintf("%s(%d)", kind, o.Arm)
	}
	return Outcome{ID: o.Name(), Kind: kind, Line: o.Line, Span: Span{o.Span}}
}

func shownLoop(l *report.Loop) Loop {
	return Loop{ID: fmt.Sprintf("l%d", l.ID), Kind: l.Kind.String(), Line: l.Line}
}

func (o *Outcome) named() string { return "outcome " + o.ID + " " + o.Kind }

// proof gives what rules an outcome of the table out, and whether that is proven.
func (e *evaluation) proof(place uint32) (because *Because, proven bool) {
	if one, is := e.ruled[place]; is {
		return e.byType(one), one.Grounds == ruledout.Proven
	}
	return nil, false
}

// outcomes looks at what no test had. PHP compiles some branches to several instructions, as one
// for each condition of an arm, and one of them is enough.
func (e *evaluation) outcomes(f *Function, ran *report.Function, places []uint32) {
	hits := map[uint32]report.Hits{}
	for i, place := range places {
		if place != compiled.None {
			hits[place] = united(hits[place], ran.Outcomes[i].Hits)
		}
	}
	done := map[uint32]bool{}
	for i := range ran.Outcomes {
		o, place := &ran.Outcomes[i], places[i]
		if !o.Kind.Counts() {
			continue
		}
		had := o.Hits
		// A finally block has an instruction for each way into it, and each is one to test.
		if place != compiled.None && o.Kind != report.Finally {
			if done[place] {
				continue
			}
			done[place], had = true, hits[place]
		}
		shown := e.shown(o)
		_, decides := kinds[o.Kind]
		shown.Unlocated = decides && place == compiled.None
		e.outcome(f, shown, place, had)
	}
}

func (e *evaluation) outcome(f *Function, o Outcome, place uint32, had report.Hits) {
	m, marked := e.marked.outcomes[place]
	if len(had) > 0 {
		if marked {
			f.Markers = append(f.Markers, Stray{m.line, fmt.Sprintf("the marker is stale: %s was taken in %s", o.named(), e.listed(had))})
		}
		if e.tests.Count(had) == 0 {
			f.OnlyOutside = append(f.OnlyOutside, Outside{o.ID, o.Kind, o.Line, e.names(had)})
		}
		return
	}
	because, proven := e.proof(place)
	switch {
	case proven:
		o.Because = because
		if marked {
			f.Markers = append(f.Markers, Stray{m.line, fmt.Sprintf("the marker is redundant: %s cannot be taken: %s", o.named(), because)})
		}
	case marked:
		o.Because = byMarker(m)
	default:
		o.Unproven = because
		f.Unseen = append(f.Unseen, o)
		return
	}
	f.Impossible = append(f.Impossible, o)
}

func united(x, y report.Hits) report.Hits {
	all := slices.Concat(x, y)
	slices.Sort(all)
	return slices.Compact(all)
}

func (e *evaluation) eachLoop(f *Function, ran *report.Function, places []uint32) {
	for i := range ran.Loops {
		l := &ran.Loops[i]
		shown := shownLoop(l)
		shown.Unlocated = places[i] == compiled.None
		zero, again := compiled.None, compiled.None
		if places[i] != compiled.None {
			zero, again = e.outcomeOf(places[i], branches.LoopZero), e.outcomeOf(places[i], branches.LoopAgain)
			if each, is := ast.As[ast.Foreach](e.Tree.Node(e.Branches.Branches[places[i]].Node)); is && e.typed {
				shown.Iterates = e.typeOf(each.Subject().ID())
			}
		}
		if l.MaySkip {
			e.neverZero(f, l, shown, places[i], zero)
		}
		shown.Iterates = ""
		if e.outside(f, shown, "ran two or more times", l.Second) {
			continue
		}
		because, proven := e.proof(again)
		if proven {
			shown.Because = because
			f.NeverRepeated = append(f.NeverRepeated, shown)
			continue
		}
		shown.Unproven = because
		f.NeverTwice = append(f.NeverTwice, shown)
	}
}

// outside notes what only ran outside of tests, and tells whether anything did run it.
func (e *evaluation) outside(f *Function, l Loop, what string, had report.Hits) bool {
	if len(had) > 0 && e.tests.Count(had) == 0 {
		f.OnlyOutside = append(f.OnlyOutside, Outside{l.ID, what, l.Line, e.names(had)})
	}
	return len(had) > 0
}

func (e *evaluation) neverZero(f *Function, l *report.Loop, shown Loop, branch, zero uint32) {
	m, marked := e.marked.loops[branch]
	if e.outside(f, shown, "ran zero times", l.Zero) {
		if marked {
			f.Markers = append(f.Markers, Stray{m.line, fmt.Sprintf("the marker is stale: loop %s ran zero times in %s", shown.ID, e.listed(l.Zero))})
		}
		return
	}
	because, proven := e.proof(zero)
	switch {
	case proven:
		shown.Because, shown.Iterates = because, ""
		if marked {
			f.Markers = append(f.Markers, Stray{m.line, fmt.Sprintf("the marker is redundant: loop %s cannot run zero times: %s", shown.ID, because)})
		}
	case marked:
		shown.Because, shown.Iterates = byMarker(m), ""
	default:
		shown.Unproven = because
		f.NeverZero = append(f.NeverZero, shown)
		return
	}
	f.NeverEmpty = append(f.NeverEmpty, shown)
}

func (e *evaluation) outcomeOf(branch uint32, kind branches.OutcomeKind) uint32 {
	from, to := e.Branches.Range(int(branch))
	for i := from; i < to; i++ {
		if e.Branches.Outcomes[i].Kind == kind {
			return uint32(i)
		}
	}
	return compiled.None
}
