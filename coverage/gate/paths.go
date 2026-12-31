package gate

import (
	"cmp"
	"fmt"
	"math/big"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/branches/paths"
	"github.com/stubbedev/phpkit/branches/ruledout"
	"github.com/stubbedev/phpkit/compiled"

	"github.com/stubbedev/phpelt/coverage/report"
)

// listedPaths is how many ways that no test took are told.
const listedPaths = 20

// PathRule is how many of the ways through a function tests have to take.
type PathRule struct {
	// Percent is from 1 to 100.
	Percent uint8
	// Limit is how many ways a function may have to be held to that, or 0 for any number.
	Limit uint64
}

// pathReader makes the reader of a file when the first function asks for it.
type pathReader struct{ made *paths.Reader }

func (e *evaluation) reader() *paths.Reader {
	if e.paths.made == nil {
		e.paths.made = paths.NewReader(paths.Source{Tree: e.Tree, Text: e.Text, Names: e.Names, Branches: e.Branches, Result: e.result, Known: e.known})
	}
	return e.paths.made
}

// through counts the ways through a function, and those that something took.
func (e *evaluation) through(f *Function, unit int, ran *report.Function, places []uint32) (*Through, error) {
	if e.rule == nil {
		return nil, nil
	}
	if ran.Paths == nil {
		if len(f.Ran)+len(ran.Outcomes)+len(ran.Loops) == 0 {
			return nil, nil
		}
		return nil, fmt.Errorf("%s: the report has no paths of %s: run the tests with opcov.path_coverage=1", e.path, f.Name)
	}
	t := &Through{Threshold: e.rule.Percent, Limit: e.rule.Limit, Held: true, Gaps: ran.Paths.Gaps.Names(), Untaken: [][]Outcome{}}
	unknown := func(why string) (*Through, error) {
		t.Taken, t.Feasible, t.Unknown = 0, nil, why
		return t, nil
	}
	if ran.Paths.Graph == nil {
		return unknown("the run could not follow them")
	}
	all, err := e.reader().Of(uint32(unit), e.excluded(unit))
	if err != nil {
		return unknown(err.Error())
	}
	known := map[uint32]int{}
	for i, place := range places {
		if _, is := known[place]; !is {
			known[place] = i
		}
	}
	taken := map[string]bool{}
	for i := range ran.Paths.Taken {
		way, sound := e.way(ran, ran.Paths.Taken[i].Outcomes, places)
		if !sound {
			return unknown("an outcome that was taken is not found in the code")
		}
		switch all.Judge(way) {
		case paths.Possible:
			taken[wayKey(way)] = true
		case paths.Contradictory:
			return unknown("something took " + ran.Paths.Taken[i].String() + ", which contradicts itself by the types")
		case paths.NoPath:
			return unknown("something took " + ran.Paths.Taken[i].String() + ", which is no way through the code")
		}
	}
	count := all.Possible()
	t.Taken, t.Feasible, t.Exact = len(taken), &Count{*count.Returned}, count.Exact
	if t.Limit > 0 {
		t.Held = t.Feasible.Cmp(new(big.Int).SetUint64(t.Limit)) <= 0
	}
	for path := range all.Each() {
		if len(t.Untaken) == listedPaths {
			break
		}
		if path.End == paths.Returned && !taken[wayKey(path.Outcomes)] {
			t.Untaken = append(t.Untaken, e.told(ran, path.Outcomes, known))
		}
	}
	return t, nil
}

// excluded are the outcomes of a unit that cannot come about, by types or by markers.
func (e *evaluation) excluded(unit int) []uint32 {
	var out []uint32
	for i, o := range e.Branches.Outcomes {
		at := uint32(i)
		if int(e.Branches.Branches[o.Branch].Unit) != unit {
			continue
		}
		_, marked := e.marked.outcomes[at]
		if _, loop := e.marked.loops[o.Branch]; loop && o.Kind == branches.LoopZero {
			marked = true
		}
		if one, ruled := e.ruled[at]; marked || ruled && one.Grounds == ruledout.Proven {
			out = append(out, at)
		}
	}
	return out
}

// way says a way as phpkit does: a loop is LoopZero for no run, LoopBack and LoopExit for one, and
// LoopBack and LoopAgain for more, of which phpkit leaves out what was decided after the first. The
// report has a LoopBack for each of the first two runs, and LoopExit where the loop came to its end.
// A do runs once before that.
func (e *evaluation) way(ran *report.Function, ids, places []uint32) ([]uint32, bool) {
	runs := map[uint32]int{}
	way := make([]uint32, 0, len(ids))
	var again *ast.Span
	for _, id := range ids {
		i, found := slices.BinarySearchFunc(ran.Outcomes, id, func(o report.Outcome, id uint32) int { return cmp.Compare(o.ID, id) })
		if !found || places[i] == compiled.None {
			return nil, false
		}
		place := places[i]
		branch := e.Branches.Outcomes[place].Branch
		of := e.Branches.Branches[branch]
		at := e.Tree.Node(of.Node).Span()
		if again != nil && again.Start <= at.Start && at.End <= again.End {
			continue
		}
		again = nil
		if !of.Kind.Loops() {
			way = append(way, place)
			continue
		}
		if of.Kind == branches.KindDoWhile && runs[branch] == 0 {
			runs[branch] = 1
		}
		back := e.Branches.Outcomes[place].Kind == branches.LoopBack
		if back {
			runs[branch]++
		}
		switch {
		case back && runs[branch] == 1:
			way = append(way, place)
		case back:
			way, again = append(way, e.outcomeOf(branch, branches.LoopAgain)), &at
		case runs[branch] == 0:
			way = append(way, e.outcomeOf(branch, branches.LoopZero))
		default:
			way = append(way, e.outcomeOf(branch, branches.LoopExit))
		}
		if !back {
			delete(runs, branch)
		}
	}
	return way, true
}

func wayKey(way []uint32) string { return fmt.Sprint(way) }

// told gives the outcomes of a way as the report names them.
func (e *evaluation) told(ran *report.Function, way []uint32, known map[uint32]int) []Outcome {
	all := make([]Outcome, len(way))
	for i, place := range way {
		o := e.Branches.Outcomes[place]
		if at, is := known[place]; is {
			all[i] = e.shown(&ran.Outcomes[at])
			continue
		}
		all[i] = Outcome{Kind: o.Kind.String(), Line: e.line(o.Span.Start)}
	}
	return all
}
