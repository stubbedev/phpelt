package report

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"slices"
)

// Paths are the ways through a function.
type Paths struct {
	// Graph is nil where it could not be drawn, for a reason that is among the gaps.
	Graph *PathGraph
	// Taken are the ways that were gone, sorted.
	Taken []TakenPath
	Gaps  Gaps
}

// PathGraph has every way that the compiled code allows. It has no cycles.
type PathGraph struct {
	// Entries are the nodes that ways start at: that of the function, then those of its handlers.
	Entries []uint32
	Nodes   []PathNode
}

// PathNode is a place in a function where ways part or end.
type PathNode struct {
	Ends bool
	// Next are the ways on, sorted by outcome.
	Next []PathStep
}

// PathStep is the outcome that leads to a node, always a later one.
type PathStep struct{ Outcome, Node uint32 }

// TakenPath is a way that was gone, and what went it.
type TakenPath struct {
	// Entry is a position in the entries of the graph.
	Entry    uint32
	Outcomes []uint32
	Hits     Hits
}

func (t *TakenPath) compare(other *TakenPath) int {
	return cmp.Or(cmp.Compare(t.Entry, other.Entry), slices.Compare(t.Outcomes, other.Outcomes))
}

// Gaps are the reasons for which paths may be missing.
type Gaps uint8

const (
	AmbiguousOutcomes Gaps = 1 << iota
	EntryInLoop
	GraphTooLarge
	IrreducibleLoop
	NotRecorded
	TooManyActivations
	TooManyPaths
	UnresolvedOutcome
)

// gapNames are sorted, so gaps are written in the order of their bits.
var gapNames = []string{
	"ambiguous_outcomes", "entry_in_loop", "graph_too_large", "irreducible_loop",
	"not_recorded", "too_many_activations", "too_many_paths", "unresolved_outcome",
}

// Names gives the gaps as the report names them.
func (g Gaps) Names() []string {
	names := make([]string, 0, bits.OnesCount8(uint8(g)))
	for i, name := range gapNames {
		if g&(1<<i) != 0 {
			names = append(names, name)
		}
	}
	return names
}

func (g *PathGraph) check() error {
	if len(g.Entries) == 0 {
		return errors.New("the graph of paths has no entry")
	}
	for from, node := range g.Nodes {
		for i, step := range node.Next {
			if int(step.Node) <= from || int(step.Node) >= len(g.Nodes) {
				return fmt.Errorf("node %d leads to %d, which is no later node", from, step.Node)
			}
			if i > 0 && node.Next[i-1].Outcome >= step.Outcome {
				return fmt.Errorf("the outcomes of node %d are not in order", from)
			}
		}
	}
	for _, entry := range g.Entries {
		if int(entry) >= len(g.Nodes) {
			return fmt.Errorf("the entry %d is no node", entry)
		}
	}
	return nil
}

func (g *PathGraph) allows(t *TakenPath) bool {
	if int(t.Entry) >= len(g.Entries) {
		return false
	}
	at := &g.Nodes[g.Entries[t.Entry]]
	for _, outcome := range t.Outcomes {
		i, found := slices.BinarySearchFunc(at.Next, outcome, func(s PathStep, o uint32) int { return cmp.Compare(s.Outcome, o) })
		if !found {
			return false
		}
		at = &g.Nodes[at.Next[i].Node]
	}
	return at.Ends
}

func (g *PathGraph) equal(other *PathGraph) bool {
	if g == nil || other == nil {
		return g == other
	}
	return slices.Equal(g.Entries, other.Entries) && slices.EqualFunc(g.Nodes, other.Nodes, func(a, b PathNode) bool {
		return a.Ends == b.Ends && slices.Equal(a.Next, b.Next)
	})
}

func (p *Paths) check() error {
	if p.Graph == nil && p.Gaps == 0 {
		return errors.New("the paths have no graph, and no gap that says why")
	}
	for i := range p.Taken {
		t := &p.Taken[i]
		if p.Graph == nil || !p.Graph.allows(t) {
			return fmt.Errorf("the graph does not allow the taken path %s", t)
		}
		if i > 0 && p.Taken[i-1].compare(t) >= 0 {
			return fmt.Errorf("the taken path %s is not in order", t)
		}
	}
	return nil
}

func (t *TakenPath) String() string {
	text := append(appendUint(nil, t.Entry), ':')
	for i, outcome := range t.Outcomes {
		if i > 0 {
			text = append(text, ',')
		}
		text = appendUint(append(text, outcomeMark...), outcome)
	}
	return string(text)
}

// ListedPath is one of all the ways through a function.
type ListedPath struct {
	// Number is its position among all of them.
	Number   uint64
	Outcomes []uint32
	// Hits is empty where nothing went it.
	Hits Hits
}

var errTooManyPaths = errors.New("it has more paths than can be listed")

// List gives the ways that the graph has, but for those with an outcome that is left out. It is an
// error if there are more than a limit.
func (p *Paths) List(limit uint64, left func(outcome uint32) bool) ([]ListedPath, error) {
	l := lister{paths: p, left: left, all: p.Graph.count(func(uint32) bool { return false }), listed: p.Graph.count(left)}
	total := uint64(0)
	for _, entry := range p.Graph.Entries {
		if total = plus(total, l.listed[entry]); total > limit {
			return nil, fmt.Errorf("%w: at most %d are", errTooManyPaths, limit)
		}
	}
	l.found = make([]ListedPath, 0, total)
	for i, entry := range p.Graph.Entries {
		l.path.Entry = uint32(i)
		l.from(entry)
	}
	if n := len(l.found); n > 0 && l.found[n-1].Number > math.MaxInt64 {
		return nil, errTooManyPaths
	}
	return l.found, nil
}

// plus adds, and stays at the most that there is.
func plus(a, b uint64) uint64 {
	if sum, carry := bits.Add64(a, b, 0); carry == 0 {
		return sum
	}
	return math.MaxUint64
}

// count gives for each node how many ways go on from it.
func (g *PathGraph) count(left func(outcome uint32) bool) []uint64 {
	counts := make([]uint64, len(g.Nodes))
	for i, node := range slices.Backward(g.Nodes) {
		if node.Ends {
			counts[i] = 1
		}
		for _, step := range node.Next {
			if !left(step.Outcome) {
				counts[i] = plus(counts[i], counts[step.Node])
			}
		}
	}
	return counts
}

type lister struct {
	paths *Paths
	left  func(outcome uint32) bool
	// all and listed are how many ways go on from each node, with and without those that are left out.
	all, listed []uint64
	number      uint64
	path        TakenPath
	found       []ListedPath
}

func (l *lister) from(at uint32) {
	if l.listed[at] == 0 {
		l.number = plus(l.number, l.all[at])
		return
	}
	node := &l.paths.Graph.Nodes[at]
	if node.Ends {
		path := ListedPath{Number: l.number, Outcomes: slices.Clone(l.path.Outcomes)}
		if i, taken := slices.BinarySearchFunc(l.paths.Taken, &l.path, func(t TakenPath, p *TakenPath) int { return t.compare(p) }); taken {
			path.Hits = l.paths.Taken[i].Hits
		}
		l.found = append(l.found, path)
		l.number = plus(l.number, 1)
	}
	for _, step := range node.Next {
		if l.left(step.Outcome) {
			l.number = plus(l.number, l.all[step.Node])
			continue
		}
		l.path.Outcomes = append(l.path.Outcomes, step.Outcome)
		l.from(step.Node)
		l.path.Outcomes = l.path.Outcomes[:len(l.path.Outcomes)-1]
	}
}
