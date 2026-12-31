package server

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/hierarchy"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/signature"

	"github.com/stubbedev/phpelt/protocol"
)

// item is a symbol of a hierarchy, for calls and for types.
type item struct {
	name, detail   string
	kind           protocol.SymbolKind
	deprecated     bool
	uri            protocol.DocumentURI
	whole, written protocol.Range
	data           protocol.LSPAny
}

func (p places) item(of session.Symbol) (item, bool) {
	at, ok := p.Declaration(of)
	if !ok {
		return item{}, false
	}
	written, err := p.location(at.Path, at.Span)
	if err != nil {
		return item{}, false
	}
	out := item{name: lexer.LastSegment(of.Name), detail: cmp.Or(of.Class, lexer.Namespace(of.Name)), uri: written.URI, whole: written.Range, written: written.Range, data: targetOf(of, at.Path)}
	p.Read(func(in session.Declarations) {
		d, ok := signature.Of(in, of)
		if ok {
			out.kind, out.deprecated = symbolKinds[d.Kind], d.Deprecated
		}
	})
	if whole, ok := p.Whole(of); ok {
		if text, err := p.in(at.Path, at.Span); err == nil {
			out.whole = text.Range(whole.Span)
		}
	}
	return out, true
}

func (i item) tags() []protocol.SymbolTag {
	if i.deprecated {
		return []protocol.SymbolTag{protocol.SymbolTagDeprecated}
	}
	return nil
}

func (i item) called() protocol.CallHierarchyItem {
	return protocol.CallHierarchyItem{Name: i.name, Detail: i.detail, Kind: i.kind, Tags: i.tags(), URI: i.uri, Range: i.whole, SelectionRange: i.written, Data: i.data}
}

func (i item) typed() protocol.TypeHierarchyItem {
	return protocol.TypeHierarchyItem{Name: i.name, Detail: i.detail, Kind: i.kind, Tags: i.tags(), URI: i.uri, Range: i.whole, SelectionRange: i.written, Data: i.data}
}

func prepareCalls(ctx context.Context, c *call, params protocol.CallHierarchyPrepareParams) ([]protocol.CallHierarchyItem, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	at, out := p.places(), []protocol.CallHierarchyItem{}
	for _, of := range found {
		if of.Kind != session.SymbolFunction && of.Kind != session.SymbolMethod {
			continue
		}
		if i, ok := at.item(of); ok {
			out = append(out, i.called())
		}
	}
	return out, nil
}

// incoming gives the code that calls a function, by the functions and methods that it is in, and
// by the file for code outside of them.
func incoming(ctx context.Context, c *call, params protocol.CallHierarchyIncomingCallsParams) ([]protocol.CallHierarchyIncomingCall, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	callers, err := hierarchy.Callers(ctx, v.Session, session.SearchNaming, t.symbol())
	if err != nil {
		return nil, err
	}
	at, out := v.places(), make([]protocol.CallHierarchyIncomingCall, len(callers))
	for i, calls := range callers {
		text, err := at.in(calls.Path, calls.At[0])
		if err != nil {
			return nil, err
		}
		from, ok := at.item(calls.Of)
		if !ok {
			from = item{name: filepath.Base(calls.Path), kind: protocol.SymbolKindFile, uri: text.uri, whole: text.All(), written: text.Range(calls.At[0])}
		}
		out[i] = protocol.CallHierarchyIncomingCall{From: from.called(), FromRanges: text.ranges(calls.At)}
	}
	return out, v.stable()
}

func outgoing(ctx context.Context, c *call, params protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	called, err := hierarchy.Called(v.Session, t.symbol())
	if err != nil {
		return nil, err
	}
	at, out := v.places(), make([]protocol.CallHierarchyOutgoingCall, 0, len(called))
	for _, calls := range called {
		to, ok := at.item(calls.Of)
		if !ok {
			continue
		}
		text, err := at.in(calls.Path, calls.At[0])
		if err != nil {
			return nil, err
		}
		out = append(out, protocol.CallHierarchyOutgoingCall{To: to.called(), FromRanges: text.ranges(calls.At)})
	}
	return out, nil
}

func (p part) ranges(of []ast.Span) []protocol.Range {
	out := make([]protocol.Range, len(of))
	for i, at := range of {
		out[i] = p.Range(at)
	}
	return out
}

func prepareTypes(ctx context.Context, c *call, params protocol.TypeHierarchyPrepareParams) ([]protocol.TypeHierarchyItem, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	return p.places().types(slices.DeleteFunc(found, func(of session.Symbol) bool { return of.Kind != session.SymbolClass })), nil
}

func (p places) types(of []session.Symbol) []protocol.TypeHierarchyItem {
	out := []protocol.TypeHierarchyItem{}
	for _, symbol := range of {
		if i, ok := p.item(symbol); ok {
			out = append(out, i.typed())
		}
	}
	return out
}

func supertypes(ctx context.Context, c *call, params protocol.TypeHierarchySupertypesParams) ([]protocol.TypeHierarchyItem, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	var above []session.Symbol
	v.Read(func(in session.Declarations) { above = hierarchy.Above(in, t.Name) })
	return v.places().types(above), nil
}

func subtypes(ctx context.Context, c *call, params protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	var under []session.Symbol
	v.Read(func(in session.Declarations) { under = hierarchy.Under(in, t.Name) })
	return v.places().types(under), nil
}
