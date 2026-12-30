package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"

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

const testCase = "PHPUnit\\Framework\\TestCase"

func lenses(ctx context.Context, c *call, params protocol.CodeLensParams) ([]protocol.CodeLens, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	if !p.Ours(p.path) {
		return []protocol.CodeLens{}, nil
	}
	found := []protocol.CodeLens{}
	add := func(of session.Symbol, span ast.Span, kind lensKind) {
		if !p.Has(span) {
			return
		}
		raw, err := protocol.Marshal(lens{asTarget(of, p.path), kind, params.TextDocument.URI})
		if err == nil {
			found = append(found, protocol.CodeLens{Range: p.Range(span), Data: raw})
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
				tests := isTest(in, k)
				if tests {
					found = append(found, testLens(p, at, k.Name(), ""))
				}
				for m := range k.Members(codex.Unnoted{}) {
					if m.Kind() != symbols.Method || m.Origin() != codex.Declared {
						continue
					}
					at := m.NameSpan()
					of := memberSymbol(k.Name(), m.Kind(), m.Name())
					if tests && strings.HasPrefix(m.Name(), "test") {
						found = append(found, testLens(p, at, k.Name(), m.Name()))
						continue
					}
					add(of, at, lensReferences)
					if k.Kind() == symbols.Interface || m.Flags()&symbols.Abstract != 0 {
						add(of, at, lensImplementations)
					}
				}
			}
			for f := range file.Functions() {
				add(session.Symbol{Kind: session.SymbolFunction, Name: f.Name()}, f.NameSpan(), lensReferences)
			}
		}
	})
	return found, nil
}

func isTest(in session.Declarations, k codex.ClassLike) bool {
	class, ok := in.Class(k.Name())
	return ok && k.Flags()&symbols.Abstract == 0 && class.Extends(testCase)
}

func testLens(p *place, at ast.Span, class, method string) protocol.CodeLens {
	title := "Run the tests"
	if method != "" {
		title = "Run the test"
	}
	return protocol.CodeLens{Range: p.Range(at), Command: &protocol.Command{Title: title, Command: commandRunTest, Arguments: arguments(testRun{Path: p.path, Class: class, Method: method})}}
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
		v.Read(func(in session.Declarations) { by = implementations(in, data.symbol()) })
		if found, err = v.places().declared(by); err != nil {
			return l, err
		}
	} else if found, err = v.references(ctx, false, data.symbol()); err != nil {
		return l, err
	}
	if len(found) != 1 {
		word += "s"
	}
	l.Command = &protocol.Command{Title: fmt.Sprintf("%d %s", len(found), word), Command: commandShow, Arguments: arguments(shown{data.URI, l.Range.Start, found})}
	return l, nil
}
