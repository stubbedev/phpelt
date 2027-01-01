package server

import (
	"context"
	"fmt"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/types"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// symbolsAt gives what the name at a position stands for, also when the position is behind it.
func (p *place) symbolsAt(at protocol.Position) ([]session.Symbol, error) {
	offset := p.Offset(at)
	found, err := p.SymbolsAt(p.path, offset)
	if len(found) == 0 && err == nil && offset > 0 {
		found, err = p.SymbolsAt(p.path, offset-1)
	}
	return found, err
}

// places turns places of the project into those of the client.
type places struct {
	*view
	texts map[string][]part
}

func (v *view) places() places { return places{v, map[string][]part{}} }

// in gives the part of a file that has a span.
func (p places) in(path string, span ast.Span) (part, error) {
	parts, err := p.of(path)
	if err != nil {
		return part{}, err
	}
	for _, one := range parts {
		if one.Has(span) {
			return one, nil
		}
	}
	return part{}, fmt.Errorf("%s: %w", path, document.ErrOutside)
}

// taking gives the part of a file that an edit is of, and the edit as one of that.
func (p places) taking(path string, e ast.TextEdit) (part, ast.TextEdit, error) {
	parts, err := p.of(path)
	if err != nil {
		return part{}, e, err
	}
	for _, one := range parts {
		if taken, ok := one.Taking(e); ok {
			return one, taken, nil
		}
	}
	return part{}, e, fmt.Errorf("%s: %w", path, document.ErrOutside)
}

func (p places) of(path string) ([]part, error) {
	if parts, ok := p.texts[path]; ok {
		return parts, nil
	}
	parts, err := p.parts(path)
	if err == nil {
		p.texts[path] = parts
	}
	return parts, err
}

func (p places) location(path string, span ast.Span) (protocol.Location, error) {
	at, err := p.in(path, span)
	if err != nil {
		return protocol.Location{}, err
	}
	return protocol.Location{URI: at.uri, Range: at.Range(span)}, nil
}

func (p places) declared(symbols []session.Symbol) (protocol.Locations, error) {
	out := protocol.Locations{}
	for _, of := range symbols {
		at, ok := p.Declaration(of)
		if !ok {
			continue
		}
		found, err := p.location(at.Path, at.Span)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, found) {
			out = append(out, found)
		}
	}
	return out, nil
}

func define(ctx context.Context, c *call, params protocol.DefinitionParams) (protocol.DefinitionResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	if len(found) > 0 {
		return p.places().declared(found)
	}
	names, err := p.namesAt(params.Position)
	if err != nil {
		return nil, err
	}
	return p.given(names)
}

// declare gives where a method is promised that a class implements, and else the definition.
func declare(ctx context.Context, c *call, params protocol.DeclarationParams) (protocol.DeclarationResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	promised := make([]session.Symbol, len(found))
	p.Read(func(in session.Declarations) {
		for i, of := range found {
			promised[i] = of.Promised(in)
		}
	})
	return p.places().declared(promised)
}

func defineType(ctx context.Context, c *call, params protocol.TypeDefinitionParams) (protocol.TypeDefinitionResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	offset := p.Offset(params.Position)
	node, t := seen.TypeAt(offset)
	if node.IsNil() && offset > 0 {
		_, t = seen.TypeAt(offset - 1)
	}
	var classes []session.Symbol
	for name := range types.ClassesIn(t) {
		classes = append(classes, session.Symbol{Kind: session.SymbolClass, Name: name})
	}
	return p.places().declared(classes)
}

func implement(ctx context.Context, c *call, params protocol.ImplementationParams) (protocol.ImplementationResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	var by []session.Symbol
	p.Read(func(in session.Declarations) {
		for _, of := range found {
			by = append(by, of.Implementations(in)...)
		}
	})
	return p.places().declared(by)
}

func refer(ctx context.Context, c *call, params protocol.ReferenceParams) ([]protocol.Location, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	of, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	names, err := p.namesAt(params.Position)
	if err != nil || len(of)+len(names) == 0 {
		return nil, err
	}
	show := progress{c.Server, params.WorkDoneToken, params.PartialResultToken}
	show.begin("Finding references")
	defer show.end()
	var out protocol.Locations
	if len(of) > 0 {
		out, err = p.references(ctx, params.Context.IncludeDeclaration, of...)
	} else {
		out, err = p.using(ctx, params.Context.IncludeDeclaration, names)
	}
	if err != nil {
		return nil, err
	}
	if show.part(out) {
		return []protocol.Location{}, nil
	}
	return out, nil
}

// references gives the places that name some symbols, with those that declare them if declared is set.
func (v *view) references(ctx context.Context, declared bool, of ...session.Symbol) (protocol.Locations, error) {
	found, err := v.References(ctx, session.SearchNaming, of...)
	if err != nil {
		return nil, err
	}
	out, err := v.places().referred(found, declared)
	if err != nil {
		return nil, err
	}
	return out, v.stable()
}

// referred gives the places of references, with those that declare something if declared is set.
func (p places) referred(found []session.Reference, declared bool) (protocol.Locations, error) {
	out := protocol.Locations{}
	for _, r := range found {
		if r.Kind == session.ReferenceMayName || r.Kind == session.ReferenceDeclares && !declared {
			continue
		}
		l, err := p.location(r.Path, r.Span)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

func highlightUses(ctx context.Context, c *call, params protocol.DocumentHighlightParams) ([]protocol.DocumentHighlight, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	of, err := p.symbolsAt(params.Position)
	if err != nil || len(of) == 0 {
		return nil, err
	}
	found, err := p.ReferencesIn(p.path, of...)
	if err != nil {
		return nil, err
	}
	out := []protocol.DocumentHighlight{}
	for _, r := range found {
		kind := protocol.DocumentHighlightKindRead
		switch {
		case r.Kind == session.ReferenceMayName, !p.Has(r.Span):
			continue
		case r.Writes:
			kind = protocol.DocumentHighlightKindWrite
		case r.Kind == session.ReferenceDeclares:
			kind = protocol.DocumentHighlightKindText
		}
		out = append(out, protocol.DocumentHighlight{Range: p.Range(r.Span), Kind: kind})
	}
	return out, nil
}
