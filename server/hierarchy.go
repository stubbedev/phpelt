package server

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"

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
	out := item{name: lexer.LastSegment(of.Name), detail: cmp.Or(of.Class, namespaceOf(of.Name)), uri: written.URI, whole: written.Range, written: written.Range, data: targetOf(of, at.Path)}
	p.Read(func(in session.Declarations) {
		d, ok := describe(in, of)
		if ok {
			out.kind, out.deprecated = d.kind, d.deprecated
		}
		if text, err := p.in(at.Path, at.Span); err == nil {
			out.whole = text.Range(wholeOf(in, of, at.Span))
		}
	})
	return out, true
}

func namespaceOf(name string) string {
	if at := len(name) - len(lexer.LastSegment(name)); at > 0 {
		return name[:at-1]
	}
	return ""
}

// wholeOf gives the declaration around the name of a symbol, as far as the file has one there.
func wholeOf(in session.Declarations, of session.Symbol, written ast.Span) ast.Span {
	var whole ast.Span
	switch of.Kind {
	case session.SymbolClass:
		if k, ok := in.Class(of.Name); ok {
			whole = k.Decl().Span()
		}
	case session.SymbolFunction:
		if f, ok := in.Function(of.Name); ok {
			whole = f.Span()
		}
	case session.SymbolConstant, session.SymbolVariable:
	case session.SymbolMethod, session.SymbolProperty, session.SymbolClassConstant:
		if look, ok := lookup(in, of); ok {
			whole = look.Member().Span()
		}
	}
	if whole.Covers(written) {
		return whole
	}
	return written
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
	found, err := v.References(ctx, t.symbol())
	if err != nil {
		return nil, err
	}
	at := v.places()
	inspected := map[string]session.Inspection{}
	files := map[string]*codex.File{}
	v.Read(func(in session.Declarations) {
		for file := range in.Files() {
			files[file.Path()] = file
		}
	})
	out := []protocol.CallHierarchyIncomingCall{}
	byCaller := map[session.Symbol]int{}
	for _, r := range found {
		if r.Kind == session.ReferenceDeclares || r.Kind == session.ReferenceMayName || files[r.Path] == nil {
			continue
		}
		seen, known := inspected[r.Path]
		if !known {
			if seen, err = v.InspectUses(r.Path); err != nil {
				return nil, err
			}
			inspected[r.Path] = seen
		}
		if runsAnother(seen, r.Span, t.Class) {
			continue
		}
		text, err := at.in(r.Path, r.Span)
		if err != nil {
			return nil, err
		}
		of, _, inside := around(files[r.Path], r.Span.Start)
		if !inside {
			of = session.Symbol{Name: r.Path}
		}
		i, listed := byCaller[of]
		if !listed {
			from, ok := at.item(of)
			if !inside || !ok {
				from = item{name: lexer.LastSegment(r.Path), kind: protocol.SymbolKindFile, uri: text.uri, whole: text.All(), written: text.Range(r.Span)}
			}
			i = len(out)
			byCaller[of] = i
			out = append(out, protocol.CallHierarchyIncomingCall{From: from.called()})
		}
		out[i].FromRanges = append(out[i].FromRanges, text.Range(r.Span))
	}
	return out, v.stable()
}

// runsAnother tells of a static call that runs the method of another class than the one that is
// asked about, as parent::run() does. One of static:: may run any below.
func runsAnother(seen session.Inspection, name ast.Span, class string) (another bool) {
	ast.Covering(seen.Tree, name, func(n ast.Node) bool {
		c, ok := ast.As[ast.StaticCall](n)
		if !ok || c.Name().Span() != name {
			return true
		}
		if strings.EqualFold(c.Class().Span().Text(seen.Src), "static") {
			return false
		}
		uses := seen.Uses(c.ID())
		another = len(uses) > 0 && !slices.ContainsFunc(uses, func(u analyzer.Use) bool { return !u.Known() || strings.EqualFold(u.Class, class) })
		return false
	})
	return another
}

func outgoing(ctx context.Context, c *call, params protocol.CallHierarchyOutgoingCallsParams) ([]protocol.CallHierarchyOutgoingCall, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	of := t.symbol()
	declared, ok := v.Declaration(of)
	if !ok {
		return nil, nil
	}
	seen, err := v.InspectUses(declared.Path)
	if err != nil {
		return nil, nil
	}
	var whole ast.Span
	v.Read(func(in session.Declarations) { whole = wholeOf(in, of, declared.Span) })
	at, out := v.places(), []protocol.CallHierarchyOutgoingCall{}
	text, err := at.in(declared.Path, declared.Span)
	if err != nil {
		return nil, err
	}
	byCallee := map[session.Symbol]int{}
	ast.Walk(seen.Tree.Program(), func(n ast.Node) bool {
		if n.Span().End <= whole.Start || n.Span().Start >= whole.End {
			return false
		}
		if !whole.Covers(n.Span()) {
			return true
		}
		for _, use := range seen.Uses(n.ID()) {
			if use.Kind != analyzer.UseCall && use.Kind != analyzer.UseImplicitCall || !use.Known() || use.Name == "" {
				continue
			}
			to := calleeSymbol(analyzer.Callee{Class: use.Class, Name: use.Name})
			i, known := byCallee[to]
			if !known {
				target, ok := at.item(to)
				if !ok {
					continue
				}
				i = len(out)
				byCallee[to] = i
				out = append(out, protocol.CallHierarchyOutgoingCall{To: target.called()})
			}
			out[i].FromRanges = append(out[i].FromRanges, text.Range(nameOf(n)))
		}
		return true
	})
	return out, nil
}

// nameOf gives the part of a call that names what is called.
func nameOf(n ast.Node) ast.Span {
	var name ast.Expr
	if c, ok := ast.As[ast.Call](n); ok {
		name = c.Callee()
	} else if c, ok := ast.As[ast.MethodCall](n); ok {
		name = c.Name()
	} else if c, ok := ast.As[ast.StaticCall](n); ok {
		name = c.Name()
	} else if c, ok := ast.As[ast.New](n); ok {
		name = c.Class()
	}
	if name.IsNil() {
		return n.Span()
	}
	return name.Span()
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
	v.Read(func(in session.Declarations) {
		k, ok := in.Class(t.Name)
		if !ok {
			return
		}
		for name := range directlyAbove(k.Decl()) {
			above = append(above, session.Symbol{Kind: session.SymbolClass, Name: name})
		}
	})
	return v.places().types(above), nil
}

func directlyAbove(k codex.ClassLike) func(func(string) bool) {
	return func(yield func(string) bool) {
		if parent := k.Parent(); parent != "" && !yield(parent) {
			return
		}
		for name := range k.Interfaces() {
			if !yield(name) {
				return
			}
		}
		for name := range k.Traits() {
			if !yield(name) {
				return
			}
		}
	}
}

func subtypes(ctx context.Context, c *call, params protocol.TypeHierarchySubtypesParams) ([]protocol.TypeHierarchyItem, error) {
	v, t, err := c.resolve(ctx, params.Item.Data)
	if err != nil {
		return nil, err
	}
	var under []session.Symbol
	v.Read(func(in session.Declarations) {
		k, ok := in.Class(t.Name)
		if !ok {
			return
		}
		if k.Decl().Kind() == symbols.Trait {
			for _, user := range in.TraitUsers(t.Name) {
				under = append(under, session.Symbol{Kind: session.SymbolClass, Name: user.Class.Name()})
			}
			return
		}
		all, _ := in.Below(t.Name)
		for _, below := range all {
			for name := range directlyAbove(below) {
				if sameClass(in, name, k.Name()) {
					under = append(under, session.Symbol{Kind: session.SymbolClass, Name: below.Name()})
				}
			}
		}
	})
	return v.places().types(under), nil
}

func sameClass(in session.Declarations, x, y string) bool {
	a, ok := in.Class(x)
	b, also := in.Class(y)
	return ok && also && a.Name() == b.Name()
}
