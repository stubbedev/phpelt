package workspace

import (
	"context"
	"maps"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/session"
)

// graphed is a session with what uses what in it. The graph takes in what changed when it is asked the next time.
type graphed struct {
	*session.Session
	graph *session.Graph
	// turn is full while somebody asks with Ask.
	turn chan struct{}

	lock sync.Mutex
	// files and declares are of all that changed since the graph took something in, if anything did.
	files             map[string]struct{}
	declares, changed bool
}

func graphedBy(s *session.Session, graph *session.Graph) *graphed {
	return &graphed{Session: s, graph: graph, turn: make(chan struct{}, 1), files: map[string]struct{}{}}
}

func (g *graphed) In(path string) []session.Code { return g.graph.In(path) }

func (g *graphed) To(ctx context.Context, limit session.Limit, of ...session.Code) (session.Callers, error) {
	return g.graph.To(ctx, limit, of...)
}

func (g *graphed) note(c session.Change) {
	g.lock.Lock()
	defer g.lock.Unlock()
	for _, path := range c.Files {
		g.files[path] = struct{}{}
	}
	g.declares, g.changed = g.declares || c.Declares, true
}

func (g *graphed) takeIn() {
	g.lock.Lock()
	since, changed := session.Change{Files: slices.Collect(maps.Keys(g.files)), Declares: g.declares}, g.changed
	clear(g.files)
	g.declares, g.changed = false, false
	g.lock.Unlock()
	if changed {
		g.graph.Update(since)
	}
}

// Ask has one at a time ask what uses what, by Graph and Known, with all that changed until then. Who shares a project that
// changes asks only in this way.
func (o *Opened) Ask(ctx context.Context, ask func() error) error {
	select {
	case o.turn <- struct{}{}:
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	defer func() { <-o.turn }()
	o.takeIn()
	return ask()
}

// Graph gives what tells what uses what, which one goroutine is to ask at a time.
func (o *Opened) Graph() *session.Graph { return o.graph }

// Known gives the project as what it knows of its code and of what uses that.
func (o *Opened) Known() *Known { return &Known{o.Layout, o.graphed} }
