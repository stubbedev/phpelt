package server

import (
	"context"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/protocol"
)

type lensKind uint8

const (
	lensReferences lensKind = iota
	lensImplementations
)

// lens is what a client keeps of a line above a declaration until it is shown.
type lens struct {
	target
	Lens lensKind             `json:"lens"`
	URI  protocol.DocumentURI `json:"uri"`
}

func lenses(ctx context.Context, c *call, params protocol.CodeLensParams) ([]protocol.CodeLens, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	if !p.Ours(p.path) {
		return []protocol.CodeLens{}, nil
	}
	found, testing, err := p.testLenses()
	if err != nil {
		return nil, err
	}
	ran, err := p.covered()
	if err != nil {
		return nil, err
	}
	if ran == nil {
		ran = new(latest.File)
	}
	if ran.Older {
		found = append(found, protocol.CodeLens{Command: &protocol.Command{Title: "the report of the tests is of another version of this file"}})
	}
	var referred []session.Symbol
	add := func(of session.Symbol, span ast.Span, kind lensKind) {
		if !p.Has(span) {
			return
		}
		raw, err := protocol.Marshal(lens{asTarget(of, p.path), kind, params.TextDocument.URI})
		if err != nil {
			return
		}
		found = append(found, protocol.CodeLens{Range: p.Range(span), Data: raw})
		if kind == lensReferences {
			referred = append(referred, of)
		}
	}
	by := func(at ast.Span, name string) {
		if one, is := testedLens(p, ran, at, name); is && p.Has(at) {
			found = append(found, one)
		}
	}
	p.Read(func(in session.Declarations) {
		for file := range in.Files() {
			if file.Path() != p.path {
				continue
			}
			for k := range file.Classes() {
				if _, _, anonymous := codex.ParseAnonymousClassName(k.Name()); anonymous {
					continue
				}
				at := k.NameSpan()
				of := session.Symbol{Kind: session.SymbolClass, Name: k.Name()}
				add(of, at, lensReferences)
				open := k.Kind() == symbols.Interface || k.Flags()&symbols.Abstract != 0
				if open {
					add(of, at, lensImplementations)
				}
				for m := range k.Members(codex.Unnoted{}) {
					if m.Kind() != symbols.Method || m.Origin() != codex.Declared {
						continue
					}
					at := m.NameSpan()
					of := session.SymbolOf(k, m)
					if testing[at] {
						continue
					}
					by(at, tests.ID{Class: k.Name(), Name: m.Name()}.Member())
					add(of, at, lensReferences)
					if k.Kind() == symbols.Interface || m.Flags()&symbols.Abstract != 0 {
						add(of, at, lensImplementations)
					}
				}
			}
			for f := range file.Functions() {
				by(f.NameSpan(), f.Name())
				add(session.Symbol{Kind: session.SymbolFunction, Name: f.Name()}, f.NameSpan(), lensReferences)
			}
		}
	})
	c.lensed.show(params.TextDocument.URI, p.project, p.applied, referred)
	return found, nil
}

func resolveLens(ctx context.Context, c *call, l protocol.CodeLens) (protocol.CodeLens, error) {
	if len(l.Data) == 0 {
		return l, nil
	}
	var data lens
	if err := protocol.Unmarshal(l.Data, &data); err != nil {
		return l, err
	}
	v, err := c.view(ctx, c.projectOf(data.Path))
	if err != nil {
		return l, err
	}
	var found protocol.Locations
	word := "reference"
	if data.Lens == lensImplementations {
		word = "implementation"
		var by []session.Symbol
		v.Read(func(in session.Declarations) { by = data.symbol().Implementations(in) })
		if found, err = v.places().declared(by); err != nil {
			return l, err
		}
	} else {
		of := data.symbol()
		if found, err = c.lensed.with(of, data.URI, v.project, v.applied).at(ctx, of, v.usesOfEach); err != nil {
			return l, err
		}
	}
	l.Command = &protocol.Command{Title: counted(len(found), word), Command: commandShow, Arguments: arguments(shown{data.URI, l.Range.Start, found})}
	return l, nil
}
