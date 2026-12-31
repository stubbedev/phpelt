package gate

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	directiveNonEmpty   = "non-empty"
	directiveImpossible = "impossible"
)

// spellings are what a marker may start with.
var spellings = [...]string{"phpelt:", "opcov:"}

// marker is a comment that states a fact about the data, which rules something out.
type marker struct {
	line      uint32
	reason    string
	directive string
	// text is the directive as it is written.
	text string
}

// marked is what the markers of a file are about: places in the tables of its branches.
type marked struct {
	outcomes map[uint32]marker
	loops    map[uint32]marker
	ends     map[int]marker
	stray    map[int][]Stray
}

func (e *evaluation) markers() {
	e.marked = marked{outcomes: map[uint32]marker{}, loops: map[uint32]marker{}, ends: map[int]marker{}, stray: map[int][]Stray{}}
	for _, t := range lexer.Lex(e.Text, e.Tree.Version) {
		if t.Kind != token.Comment {
			continue
		}
		text, short := strings.CutPrefix(t.Text(e.Text), "//")
		if !short {
			if text, short = strings.CutPrefix(text, "#"); !short {
				continue
			}
		}
		text = strings.TrimSpace(text)
		for _, spelling := range spellings {
			if directive, is := strings.CutPrefix(text, spelling); is {
				line := e.line(t.Start)
				if problem := e.mark(spelling, strings.TrimSpace(directive), line); problem != "" {
					owner := e.owner(line)
					e.marked.stray[owner] = append(e.marked.stray[owner], Stray{Line: line, Problem: problem})
				}
			}
		}
	}
}

// mark takes a marker, or tells what is wrong with it.
func (e *evaluation) mark(spelling, directive string, line uint32) string {
	word, rest, _ := strings.Cut(directive, " ")
	m := marker{line: line, reason: strings.TrimSpace(rest), directive: word, text: spelling + " " + word}
	switch word {
	case directiveNonEmpty:
		return e.markLoop(m)
	case directiveImpossible:
		return e.markImpossible(m)
	}
	return fmt.Sprintf("`%s %s` is not a known marker", spelling, directive)
}

func needsReason(m marker) string { return "`" + m.text + "` needs a reason after it" }

func (e *evaluation) markLoop(m marker) string {
	if m.reason == "" {
		return needsReason(m)
	}
	var loops []uint32
	for i, b := range e.Branches.Branches {
		if b.Kind.Loops() && e.line(b.Span.Start) == m.line {
			loops = append(loops, uint32(i))
		}
	}
	switch len(loops) {
	case 0:
		return "no loop starts on this line"
	case 1:
		e.marked.loops[loops[0]] = m
		return ""
	}
	return fmt.Sprintf("%d loops start on this line, so the marker names none of them", len(loops))
}

func (e *evaluation) markImpossible(m marker) string {
	word, reason, _ := strings.Cut(m.reason, " ")
	kind, arm, named := outcomeNamed(word)
	if !named {
		return e.markEnd(m)
	}
	if kind.loops() {
		return fmt.Sprintf("%s is a loop outcome: a loop that cannot run zero times takes `%s`", word, strings.Replace(m.text, directiveImpossible, directiveNonEmpty, 1))
	}
	if m.reason = strings.TrimSpace(reason); m.reason == "" {
		return needsReason(m)
	}
	var found []uint32
	for i, o := range e.Branches.Outcomes {
		if o.Kind == kind.source && (!kind.numbered || o.Arm == arm) && e.line(e.Branches.Branches[o.Branch].Span.Start) == m.line {
			found = append(found, uint32(i))
		}
	}
	switch len(found) {
	case 0:
		return "no construct starting on this line has a " + word + " outcome"
	case 1:
		e.marked.outcomes[found[0]] = m
		return ""
	}
	return fmt.Sprintf("%d constructs starting on this line have a %s outcome, so the marker names none of them", len(found), word)
}

func (e *evaluation) markEnd(m marker) string {
	unit := e.owner(m.line)
	closes := unit > 0 && e.Branches.Units[unit].Kind != branches.UnitArrowFunction && e.ends(e.Branches.Units[unit].Span) == m.line
	switch {
	case m.reason == "":
		return needsReason(m)
	case !closes:
		return fmt.Sprintf("`%[1]s` names the outcome it rules out, such as `%[1]s IfFalse <reason>`, except on a function's closing line", m.text)
	}
	e.marked.ends[unit] = m
	return ""
}

// kindOf is what an outcome of a report is in the code.
type kindOf struct {
	source   branches.OutcomeKind
	numbered bool
}

func (k kindOf) loops() bool {
	switch k.source {
	case branches.LoopEnter, branches.LoopSkip, branches.LoopBack, branches.LoopExit, branches.LoopZero, branches.LoopAgain:
		return true
	}
	return false
}

// kinds has the kinds of outcomes that are decided in the code: what the engine does of its own,
// and what the extension could not tell, are not.
var kinds = map[report.Kind]kindOf{
	report.IfTrue: {source: branches.IfTrue}, report.IfFalse: {source: branches.IfFalse},
	report.ShortCircuit: {source: branches.ShortCircuit}, report.Evaluate: {source: branches.Evaluate},
	report.CoalesceValue: {source: branches.CoalesceValue}, report.CoalesceFallback: {source: branches.CoalesceFallback},
	report.TernaryValue: {source: branches.TernaryValue}, report.TernaryFallback: {source: branches.TernaryFallback},
	report.NullsafeNull: {source: branches.NullsafeNull}, report.NullsafeValue: {source: branches.NullsafeValue},
	report.MatchArm: {source: branches.MatchArm, numbered: true}, report.MatchNoArm: {source: branches.MatchNoArm},
	report.SwitchCase: {source: branches.SwitchCase, numbered: true}, report.SwitchDefault: {source: branches.SwitchDefault},
	report.LoopEnter: {source: branches.LoopEnter}, report.LoopSkip: {source: branches.LoopSkip},
	report.LoopBack: {source: branches.LoopBack}, report.LoopExit: {source: branches.LoopExit},
	report.Catch: {source: branches.Catch}, report.Finally: {source: branches.Finally}, report.FinallyException: {source: branches.FinallyException},
}

// outcomeNamed reads the name of an outcome as the gate writes it, as IfTrue or MatchArm(1).
func outcomeNamed(word string) (kind kindOf, arm uint32, ok bool) {
	name, number, numbered := strings.Cut(strings.TrimSuffix(word, ")"), "(")
	if numbered {
		n, err := strconv.ParseUint(number, 10, 32)
		if err != nil || !strings.HasSuffix(word, ")") {
			return kind, 0, false
		}
		arm = uint32(n)
	}
	for of, is := range kinds {
		if of.String() == name && is.numbered == numbered {
			return is, arm, true
		}
	}
	return kind, 0, false
}

// located gives for each outcome of a function of the report its place in the table, or None.
func (e *evaluation) located(unit int, of []report.Outcome) []uint32 {
	seen := make([]compiled.Seen, 0, len(of))
	for _, o := range of {
		if kind, is := kinds[o.Kind]; is {
			seen = append(seen, compiled.Seen{At: o.Site, Line: o.Line, Kind: kind.source, Arm: o.Arm})
		}
	}
	places := e.compiled.Locate(make([]uint32, 0, len(seen)), e.Branches, uint32(unit), seen)
	all := make([]uint32, len(of))
	for i, o := range of {
		all[i] = compiled.None
		if _, is := kinds[o.Kind]; is {
			all[i], places = places[0], places[1:]
		}
	}
	return all
}

var shapes = [...]compiled.Shape{report.Foreach: compiled.ShapeForeach, report.PreTest: compiled.ShapeBefore, report.PostTest: compiled.ShapeAfter}

// loops gives for each loop of a function of the report its branch, or None.
func (e *evaluation) loops(unit int, of []report.Loop) []uint32 {
	seen := make([]compiled.Loop, len(of))
	for i, l := range of {
		seen[i] = compiled.Loop{At: l.Site, Line: l.Line, Shape: shapes[l.Kind]}
	}
	return e.compiled.LocateLoops(nil, e.Branches, uint32(unit), seen)
}
