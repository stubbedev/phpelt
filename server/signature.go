package server

import (
	"context"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/cursor"
	"github.com/stubbedev/phpkit/phpdoc"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/signature"

	"github.com/stubbedev/phpelt/protocol"
)

var signatureTriggers = []string{"(", ","}

// callees gives what a call runs, as symbols.
func callees(seen session.Inspection, of ast.Expr) (found []session.Symbol) {
	for _, use := range seen.Callees(of.ID()) {
		found = append(found, session.SymbolCalled(use))
	}
	return found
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
			d, ok := signature.Of(in, of)
			if !ok {
				return
			}
			info := protocol.SignatureInformation{Label: d.Text}
			for _, at := range offsets(d, c.client.encoding) {
				info.Parameters = append(info.Parameters, protocol.ParameterInformation{Label: at})
			}
			member, _ = of.Member(in)
			active := uint32(signature.Taking(member, p.Src, args, offset))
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
