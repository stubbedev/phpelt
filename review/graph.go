package review

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/workspace"
)

// Node is a member that changed, or that leads to one that did, on the sides that have it.
type Node struct {
	Code
	How How `json:"change"`
	// Depth is how many uses lead to a member that changed, on the side where these are fewer.
	Depth     int    `json:"depth"`
	Certainty string `json:"certainty"`
	Before    *Lines `json:"before"`
	After     *Lines `json:"after"`
	// Entries are what a framework runs it as, without the code of the project.
	Entries []Outer `json:"entries,omitzero"`
	// Reach is how much leads to a member that changed.
	Reach *Reach `json:"reach,omitzero"`
	// Ran is what the tests ran of a member before the change, where a report has it.
	Ran *Ran `json:"ran,omitzero"`

	was, is session.Code
	sure    session.Certainty
}

// Reach counts what leads to a member: all code, that of which it is certain, and what has an entry.
type Reach struct {
	Users   int `json:"users"`
	Certain int `json:"certain"`
	Entries int `json:"entries"`
}

// Compare orders what has the most entries and users first.
func (r Reach) Compare(other Reach) int {
	return cmp.Or(cmp.Compare(other.Entries, r.Entries), cmp.Compare(other.Certain, r.Certain), cmp.Compare(other.Users, r.Users))
}

// Ran is what the tests ran of a member before the change.
type Ran struct {
	// Unloaded tells that no test loaded the file, though the run measures it. How many lines there
	// are is not known then.
	Unloaded bool     `json:"unloaded,omitzero"`
	Covered  int      `json:"covered"`
	Total    int      `json:"total"`
	Tests    []string `json:"tests"`
}

// Turn is what a change does to a use.
type Turn uint8

const (
	// Kept is of a use on both sides.
	Kept Turn = iota
	// Began and Ended are of uses that the code around them has only after or before the change.
	Began
	Ended
	// Lands and Leaves are of uses in code that is the same on both sides, and that lead somewhere else now.
	Lands
	Leaves
	turns
)

var turnTexts = [turns]string{Kept: "kept", Began: "added", Ended: "removed", Lands: "lands here now", Leaves: "led here before"}

func (t Turn) String() string { return turnTexts[t] }

// MarshalText writes it as it is shown.
func (t Turn) MarshalText() ([]byte, error) { return []byte(t.String()), nil }

// Edge is the uses of one member by another, on the lines of each side.
type Edge struct {
	From      Code   `json:"from"`
	To        Code   `json:"to"`
	Turn      Turn   `json:"change"`
	Certainty string `json:"certainty"`
	By        string `json:"by"`
	Before    []int  `json:"before"`
	After     []int  `json:"after"`

	sure session.Certainty
}

// Graph is a change with what leads to it, before and after.
type Graph struct {
	Base string `json:"base,omitzero"`
	Head string `json:"head,omitzero"`
	// Depth is how many uses were followed one after the other, or 0 for all.
	Depth   int       `json:"depth"`
	Nodes   []Node    `json:"nodes"`
	Edges   []Edge    `json:"edges"`
	Risks   Risks     `json:"risks"`
	Unknown []Unknown `json:"unknown"`
}

// Risks are what deserves the eye of a reviewer.
type Risks struct {
	// Lands and Leaves are the uses that lead somewhere else though nobody changed them.
	Lands  []Edge `json:"lands"`
	Leaves []Edge `json:"leaves"`
	// Untouched are uses, in code that did not change, of a member that declares something else, has another name or is gone.
	Untouched []Edge `json:"untouched"`
	// ByName are uses of a member that changed of which only the name tells.
	ByName []Edge `json:"by_name"`
	// Broken are what a framework is told to run and that is gone, as a route to an action.
	Broken []Outer `json:"broken"`
	// Open are uses after the change that may be of a member that changed.
	Open []Open `json:"open"`
	// Untested are members that changed, or that lead to these, and that no test of the report ran. It is null without one.
	Untested []Code `json:"untested"`
}

// Tested tells what the tests ran of a member by its lines before the change, if the report has it.
type Tested func(path string, first, last int) (Ran, bool)

// Draw finds what leads to the members that a change is of, on both sides of it.
func Draw(ctx context.Context, before, after func() (*workspace.Opened, error), of *change.Change, depth int) (*Graph, error) {
	var was, is *workspace.Opened
	err := bothSides(func() (err error) { was, err = before(); return err }, func() (err error) { is, err = after(); return err })
	if err != nil {
		return nil, err
	}
	return draw(ctx, was, is, of, depth)
}

// bothSides does the same for each side of a change, at once.
func bothSides(before, after func() error) error {
	var failed error
	var other sync.WaitGroup
	other.Go(func() { failed = before() })
	err := after()
	other.Wait()
	return cmp.Or(failed, err)
}

func draw(ctx context.Context, before, after *workspace.Opened, of *change.Change, depth int) (*Graph, error) {
	found, err := changes.Of(of.Files, after.Templates(), after.Version)
	if err != nil {
		return nil, err
	}
	configured, err := changes.Configured(after.Session, of.Files, after.Templates())
	if err != nil {
		return nil, err
	}
	was, is := before.Graph(), after.Graph()
	now := looked(after.Known())
	d := drawing{Graph: &Graph{Risks: Risks{Open: []Open{}}, Base: of.Base, Head: of.Head, Depth: depth, Nodes: []Node{}, Edges: []Edge{}, Unknown: unknownOf(now, of, configured)}, before: looked(before.Known()), after: now, at: map[Code]int{}, edges: map[edgeKey]int{}, changed: map[session.Code]How{}, renamed: map[session.Code]session.Code{}}
	var level []int
	for _, c := range found {
		if !c.Added() && !c.Removed() {
			d.renamed[c.Before.Code] = c.After.Code
		}
		d.changed[c.Now().Code] = howOf(c)
		at := d.node(d.after, c.Now().Code)
		n := &d.Nodes[at]
		n.is, n.was = c.Now().Code, c.Now().Code
		if !c.Added() {
			n.was = c.Before.Code
		}
		n.Certainty = session.Certain.String()
		level = append(level, at)
	}
	for step := 1; len(level) > 0 && (depth == 0 || step <= depth); step++ {
		if level, err = d.leading(ctx, level, step); err != nil {
			return nil, err
		}
	}
	if err := d.lines(); err != nil {
		return nil, err
	}
	if err := d.broken(ctx, was, is); err != nil {
		return nil, err
	}
	d.finish()
	return d.Graph, nil
}

type edgeKey struct {
	from, to int
	by       string
}

type drawing struct {
	*Graph
	before, after *project
	at            map[Code]int
	edges         map[edgeKey]int
	// changed has what the change did to a member as it is now, or was, and renamed what it is now.
	changed map[session.Code]How
	renamed map[session.Code]session.Code
}

// node gives that of some code, by what it is called now.
func (d *drawing) node(p *project, code session.Code) int {
	name := p.code(code)
	at, known := d.at[name]
	if !known {
		at = len(d.Nodes)
		d.at[name] = at
		d.Nodes = append(d.Nodes, Node{Code: name, How: d.changed[code], is: code, was: code})
	}
	return at
}

// leading adds what uses some members, on both sides of the change: what is only found on one is looked
// for on the other as well. It gives what is to be followed in turn, which a use by name only is not.
func (d *drawing) leading(ctx context.Context, of []int, depth int) (next []int, err error) {
	added := map[int]bool{}
	add := func(at int) {
		if !added[at] {
			added[at] = true
			next = append(next, at)
		}
	}
	was, is := &arrived{project: d.before}, &arrived{project: d.after}
	for _, at := range of {
		n := d.Nodes[at]
		is.ask(at, n.is)
		if n.How != Added {
			was.ask(at, n.was)
		}
	}
	if err := bothSides(func() error { return was.find(ctx) }, func() error { return is.find(ctx) }); err != nil {
		return nil, err
	}
	for _, side := range []*arrived{was, is} {
		p, found, asked, after := side.project, side.found, side.nodes, side == is
		nodes := make([]int, len(found.Steps))
		names := make([]Code, len(found.Steps))
		for i, step := range found.Steps {
			if i < len(asked) {
				nodes[i] = asked[i]
			} else {
				code := step.Code
				if now, is := d.renamed[code]; is && !after {
					code = now
				}
				known := len(d.Nodes)
				if nodes[i] = d.node(p, code); nodes[i] == known {
					d.Nodes[known].Depth, d.Nodes[known].was = depth, step.Code
				}
			}
			names[i] = d.Nodes[nodes[i]].Code
		}
		for _, use := range side.outside {
			to := &d.Nodes[nodes[use.To]]
			if entry := (Outer{use.Path, wayOf(use.Arrival, to.Name, use.Line)}); !slices.Contains(to.Entries, entry) {
				to.Entries = append(to.Entries, entry)
			}
		}
		for _, use := range side.uses {
			to := &d.Nodes[nodes[use.to]]
			d.edge(nodes[use.from], nodes[use.to], use, after)
			from := &d.Nodes[nodes[use.from]]
			if sure := max(use.sure, to.sure); from.Certainty == "" || sure < from.sure {
				from.sure, from.Certainty = sure, sure.String()
				if sure < session.ByName {
					add(nodes[use.from])
				}
			}
		}
		if after && depth == 1 {
			open := Uses{Open: []Open{}}
			if err := p.unresolved(&open, found, names); err != nil {
				return nil, err
			}
			d.Risks.Open = slices.DeleteFunc(open.Open, func(o Open) bool { return d.Nodes[d.at[o.Of]].Depth > 0 })
		}
	}
	return next, nil
}

// arrived are the uses of some members on one side of a change, which are nodes.
type arrived struct {
	*project
	nodes []int
	codes []session.Code
	found session.Callers
	// uses are those by code, and outside those that a framework makes without any.
	uses    []codeUse
	outside []outsideUse
}

// codeUse is on a line of one step and of another one that was asked for.
type codeUse struct {
	from, to, line int
	by             string
	sure           session.Certainty
}

type outsideUse struct {
	session.Arrival
	Place
}

func (a *arrived) ask(node int, code session.Code) {
	a.nodes, a.codes = append(a.nodes, node), append(a.codes, code)
}

func (a *arrived) find(ctx context.Context) (err error) {
	if len(a.codes) == 0 {
		return nil
	}
	if a.found, err = a.To(ctx, session.Limit{Depth: 1}, a.codes...); err != nil {
		return err
	}
	for use := range a.found.Arrivals() {
		place, err := a.place(use.Location)
		if err != nil {
			return err
		}
		if use.From == session.Outside {
			a.outside = append(a.outside, outsideUse{use, place})
		} else if use.To < len(a.nodes) {
			a.uses = append(a.uses, codeUse{use.From, use.To, place.Line, wayOf(use, "", place.Line).By, use.Certainty})
		}
	}
	return nil
}

func (d *drawing) edge(from, to int, use codeUse, after bool) {
	if from == to {
		return
	}
	key := edgeKey{from, to, use.by}
	at, known := d.edges[key]
	if !known {
		at = len(d.Edges)
		d.edges[key] = at
		d.Edges = append(d.Edges, Edge{From: d.Nodes[from].Code, To: d.Nodes[to].Code, By: use.by, Certainty: use.sure.String(), Before: []int{}, After: []int{}, sure: use.sure})
	}
	e := &d.Edges[at]
	if use.sure < e.sure {
		e.sure, e.Certainty = use.sure, use.sure.String()
	}
	lines := &e.Before
	if after {
		lines = &e.After
	}
	if !slices.Contains(*lines, use.line) {
		*lines = append(*lines, use.line)
	}
}

// lines gives each node its place on both sides, also on one where nothing leads from it.
func (d *drawing) lines() error {
	for i := range d.Nodes {
		n := &d.Nodes[i]
		for _, side := range []struct {
			p    *project
			code session.Code
			into **Lines
		}{{d.before, cmp.Or(n.was, n.is), &n.Before}, {d.after, cmp.Or(n.is, n.was), &n.After}} {
			if side.code.Symbol != (session.Symbol{}) {
				if _, there := side.p.Whole(side.code.Symbol); !there {
					continue
				}
			}
			at, err := side.p.whole(side.code)
			if err != nil {
				return err
			}
			if at.Last > 0 {
				*side.into = &at
			}
		}
	}
	return nil
}

// broken finds what the project lacks of all that frameworks are told to run, and had before.
func (d *drawing) broken(ctx context.Context, before, after *session.Graph) error {
	missing := func(p *project, graph *session.Graph) ([]Outer, error) {
		calls, err := graph.Broken(ctx)
		if err != nil {
			return nil, err
		}
		var all []Outer
		known := map[Outer]bool{}
		for _, call := range calls {
			place, err := p.place(call.Location)
			if err != nil {
				return nil, err
			}
			by, on := run(call.Kind, call.On)
			if one := (Outer{place.Path, Way{Of: call.Runs.Symbol.Qualified(), Line: place.Line, Certainty: call.Certainty.String(), By: by, On: on}}); !known[one] {
				known[one] = true
				all = append(all, one)
			}
		}
		return all, nil
	}
	var was, is []Outer
	if err := bothSides(func() (err error) {
		was, err = missing(d.before, before)
		return err
	}, func() (err error) {
		is, err = missing(d.after, after)
		return err
	}); err != nil {
		return err
	}
	lacked := make(map[Outer]struct{}, len(was))
	for _, o := range was {
		o.Line = 0
		lacked[o] = struct{}{}
	}
	d.Risks.Broken = slices.DeleteFunc(append([]Outer{}, is...), func(o Outer) bool {
		o.Line = 0
		_, before := lacked[o]
		return before
	})
	return nil
}

// finish tells what the change does to each use, what leads to each member that changed, and what of that
// deserves to be looked at.
func (d *drawing) finish() {
	how := make(map[Code]How, len(d.Nodes))
	for _, n := range d.Nodes {
		how[n.Code] = n.How
	}
	r := &d.Risks
	r.Lands, r.Leaves, r.Untouched, r.ByName = []Edge{}, []Edge{}, []Edge{}, []Edge{}
	for i := range d.Edges {
		e := &d.Edges[i]
		e.Turn = turnOf(*e, how[e.From])
		slices.Sort(e.Before)
		slices.Sort(e.After)
	}
	slices.SortFunc(d.Edges, func(x, y Edge) int {
		return cmp.Or(x.From.compare(y.From), x.To.compare(y.To), cmp.Compare(x.By, y.By))
	})
	for _, e := range d.Edges {
		gone := how[e.To] == Removed
		switch {
		case how[e.From] == Unchanged && (gone || how[e.To] == Redeclared && len(e.After) > 0 || how[e.To] == Moved && e.Turn == Leaves):
			r.Untouched = append(r.Untouched, e)
		case e.Turn == Lands:
			r.Lands = append(r.Lands, e)
		case e.Turn == Leaves:
			r.Leaves = append(r.Leaves, e)
		}
		if e.sure == session.ByName && how[e.To] != Unchanged && len(e.After) > 0 {
			r.ByName = append(r.ByName, e)
		}
	}
	slices.SortFunc(d.Nodes, func(x, y Node) int { return cmp.Or(cmp.Compare(x.Depth, y.Depth), x.compare(y.Code)) })
	from := map[Code][]Edge{}
	for _, e := range d.Edges {
		from[e.To] = append(from[e.To], e)
	}
	entered := map[Code]bool{}
	for _, n := range d.Nodes {
		entered[n.Code] = len(n.Entries) > 0
	}
	for i := range d.Nodes {
		n := &d.Nodes[i]
		if n.How != Unchanged {
			n.Reach = reachOf(n.Code, from, entered)
		}
	}
}

// Former gives the files that the members were in before the change, by their paths below the project.
func (g *Graph) Former() map[string]bool {
	files := map[string]bool{}
	for _, n := range g.Nodes {
		if n.Before != nil {
			files[n.Before.Path] = true
		}
	}
	return files
}

// Test adds what the tests ran of each member.
func (g *Graph) Test(tested Tested) {
	g.Risks.Untested = []Code{}
	for i := range g.Nodes {
		n := &g.Nodes[i]
		if n.Before == nil {
			continue
		}
		ran, has := tested(n.Before.Path, n.Before.First, n.Before.Last)
		if !has || ran.Total == 0 && (!ran.Unloaded || !n.runs()) {
			continue
		}
		n.Ran = &ran
		if len(ran.Tests) == 0 {
			g.Risks.Untested = append(g.Risks.Untested, n.Code)
		}
	}
}

// runs tells whether a member is code to run, and no declaration of something.
func (n *Node) runs() bool {
	kind := cmp.Or(n.was, n.is).Symbol.Kind
	return kind == session.SymbolMethod || kind == session.SymbolFunction
}

func turnOf(e Edge, around How) Turn {
	switch {
	case len(e.Before) > 0 && len(e.After) > 0:
		return Kept
	case len(e.After) > 0 && around != Unchanged:
		return Began
	case len(e.After) > 0:
		return Lands
	case around != Unchanged:
		return Ended
	}
	return Leaves
}

// reachOf counts what leads to a member, by the uses that lead to each.
func reachOf(of Code, from map[Code][]Edge, entered map[Code]bool) *Reach {
	count := func(least session.Certainty) (users, entries int) {
		seen, next := map[Code]struct{}{of: {}}, []Code{of}
		for len(next) > 0 {
			code := next[0]
			next = next[1:]
			if entered[code] {
				entries++
			}
			for _, e := range from[code] {
				if _, twice := seen[e.From]; !twice && e.sure <= least {
					seen[e.From] = struct{}{}
					next = append(next, e.From)
				}
			}
		}
		return len(seen) - 1, entries
	}
	reach := &Reach{}
	reach.Users, reach.Entries = count(session.ByName)
	reach.Certain, _ = count(session.Certain)
	return reach
}
