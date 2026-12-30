package report

import (
	"cmp"
	"errors"
	"fmt"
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

// check checks what was read. Paths that nothing took any more were taken out before if they had
// hits.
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
