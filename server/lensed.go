package server

import (
	"context"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// lensed keeps where the symbols of documents are used. A client asks for one lens after the other, and they are all
// searched for at the first.
type lensed struct {
	lock sync.Mutex
	of   map[protocol.DocumentURI]*usedSymbols
}

// usedSymbols are those of a document that have a lens, with what is found of them in one state of a project.
type usedSymbols struct {
	project *workspace.Project
	applied uint64
	symbols []session.Symbol
	// turn is full while somebody searches or looks at what was found.
	turn  chan struct{}
	found map[session.Symbol]usedAt
}

// usedAt are the places that use a symbol, or why they cannot be shown.
type usedAt struct {
	places protocol.Locations
	err    error
}

// show notes which symbols a document has a lens for. What is known of them is kept if nothing changed.
func (l *lensed) show(uri protocol.DocumentURI, project *workspace.Project, applied uint64, symbols []session.Symbol) {
	l.lock.Lock()
	defer l.lock.Unlock()
	if was := l.of[uri]; was != nil && was.project == project && was.applied == applied && slices.Equal(was.symbols, symbols) {
		return
	}
	l.put(uri, project, applied, symbols)
}

func (l *lensed) put(uri protocol.DocumentURI, project *workspace.Project, applied uint64, symbols []session.Symbol) *usedSymbols {
	if l.of == nil {
		l.of = map[protocol.DocumentURI]*usedSymbols{}
	}
	now := &usedSymbols{project: project, applied: applied, symbols: symbols, turn: make(chan struct{}, 1)}
	l.of[uri] = now
	return now
}

// with gives the symbols of a document that are searched for along with one, in a state of the project.
func (l *lensed) with(of session.Symbol, uri protocol.DocumentURI, project *workspace.Project, applied uint64) *usedSymbols {
	l.lock.Lock()
	defer l.lock.Unlock()
	symbols := []session.Symbol{of}
	if was := l.of[uri]; was != nil && was.project == project && slices.Contains(was.symbols, of) {
		if was.applied == applied {
			return was
		}
		symbols = was.symbols
	}
	return l.put(uri, project, applied, symbols)
}

func (l *lensed) drop(uri protocol.DocumentURI) {
	l.lock.Lock()
	defer l.lock.Unlock()
	delete(l.of, uri)
}

// at gives where a symbol is used. Who asks first searches for all of them, and the others wait for that.
func (u *usedSymbols) at(ctx context.Context, of session.Symbol, search func(context.Context, []session.Symbol) ([]usedAt, error)) (protocol.Locations, error) {
	select {
	case u.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	}
	defer func() { <-u.turn }()
	if u.found == nil {
		each, err := search(ctx, u.symbols)
		if err != nil {
			return nil, err
		}
		u.found = make(map[session.Symbol]usedAt, len(each))
		for i, symbol := range u.symbols {
			u.found[symbol] = each[i]
		}
	}
	return u.found[of].places, u.found[of].err
}

// usesOfEach gives where each of some symbols is used.
func (v *view) usesOfEach(ctx context.Context, of []session.Symbol) ([]usedAt, error) {
	found, err := v.ReferencesEach(ctx, session.SearchNaming, of...)
	if err != nil {
		return nil, err
	}
	at, each := v.places(), make([]usedAt, len(of))
	for i, references := range found {
		each[i].places, each[i].err = at.referred(references, false)
	}
	return each, v.stable()
}
