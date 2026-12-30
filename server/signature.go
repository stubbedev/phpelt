package server

import (
	"context"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/cursor"
	"github.com/stubbedev/phpkit/phpdoc"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"

	"github.com/stubbedev/phpelt/protocol"
)

var signatureTriggers = []string{"(", ","}

// callees gives what a call runs, as symbols.
func callees(seen session.Inspection, of ast.Expr) (found []session.Symbol) {
	for _, use := range seen.Callees(of.ID()) {
		found = append(found, calleeSymbol(use))
	}
	return found
}

func calleeSymbol(c analyzer.Callee) session.Symbol {
	if c.Class == "" {
		return session.Symbol{Kind: session.SymbolFunction, Name: c.Name}
	}
	return session.Symbol{Kind: session.SymbolMethod, Class: c.Class, Name: c.Name}
}

func help(ctx context.Context, c *call, params protocol.SignatureHelpParams) (*protocol.SignatureHelp, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	seen, err := p.InspectUses(p.path)
	if err != nil {
		return nil, err
	}
	if seen.Src != p.Src {
		return nil, errModified
	}
	offset := p.Offset(params.Position)
	called, args := cursor.CallAt(seen.Tree, offset)
	if called.IsNil() {
		return nil, nil
	}
	out := &protocol.SignatureHelp{}
	for _, of := range callees(seen, called) {
		var member codex.Member
		p.Read(func(in session.Declarations) {
			d, ok := describe(in, of)
			if !ok {
				return
			}
			info := protocol.SignatureInformation{Label: d.text.String()}
			for _, at := range d.offsets(c.client.encoding) {
				info.Parameters = append(info.Parameters, protocol.ParameterInformation{Label: at})
			}
			if of.Kind == session.SymbolFunction {
				member, _ = in.Function(of.Name)
			} else if look, ok := lookup(in, of); ok {
				member = look.Member()
			}
			active := activeParameter(p.Src, args, offset, member)
			info.ActiveParameter = &active
			out.Signatures = append(out.Signatures, info)
		})
		if len(out.Signatures) > 0 {
			p.explain(&out.Signatures[len(out.Signatures)-1], of, member)
		}
	}
	if len(out.Signatures) == 0 {
		return nil, nil
	}
	out.ActiveParameter = out.Signatures[0].ActiveParameter
	return out, nil
}

// explain adds what docblocks say about a function and its parameters.
func (v *view) explain(info *protocol.SignatureInformation, of session.Symbol, m codex.Member) {
	docs, err := v.Documentation(of)
	if err != nil {
		return
	}
	if docs.Text != "" {
		info.Documentation = v.markup(docs.Text)
	}
	i := 0
	for param := range m.Params() {
		for _, tag := range docs.Tags {
			if tag.Kind == phpdoc.TagParam && tag.About == param.Name() && tag.Text != "" && i < len(info.Parameters) {
				info.Parameters[i].Documentation = v.markup(tag.Text)
			}
		}
		i++
	}
}

// activeParameter gives the parameter that the argument at an offset is for. It is behind the last
// one where there is none.
func activeParameter(src string, args ast.ArgList, offset uint32, m codex.Member) uint32 {
	at, name := uint32(0), ""
	for _, arg := range args.Args().All() {
		if arg.Span().End >= offset {
			if named := arg.Name(); !named.IsNil() {
				name = named.Span().Text(src)
			}
			break
		}
		at++
	}
	i := uint32(0)
	for param := range m.Params() {
		if name == param.Name() || name == "" && (i == at || param.Flags()&symbols.Variadic != 0 && at >= i) {
			return i
		}
		i++
	}
	return i
}
