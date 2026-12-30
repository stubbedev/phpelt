package server

import (
	"context"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

// code puts PHP into the text of a hover.
func code(src string) string { return "```php\n<?php\n" + src + "\n```" }

func hover(ctx context.Context, c *call, params protocol.HoverParams) (*protocol.Hover, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	of, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	names, err := p.namesAt(params.Position)
	if err != nil {
		return nil, err
	}
	offset := p.Offset(params.Position)
	node, t := seen.TypeAt(offset)
	var parts []string
	for _, name := range names {
		text, err := p.told(name)
		if err != nil {
			return nil, err
		}
		parts = append(parts, text)
	}
	for _, symbol := range of {
		p.Read(func(in session.Declarations) {
			if d, ok := describe(in, symbol); ok {
				parts = append(parts, code(d.text.String()))
			} else if symbol.Kind == session.SymbolVariable {
				declared := "$" + symbol.Name
				if !t.IsNil() {
					declared = t.Describe() + " " + declared
				}
				parts = append(parts, code(declared))
			}
		})
		if text := p.documentation(symbol); text != "" {
			parts = append(parts, text)
		}
		if text := p.thrown(ctx, symbol); text != "" {
			parts = append(parts, text)
		}
	}
	if !node.IsNil() && !t.IsNil() {
		text := t.String()
		if native := seen.NativeTypeOf(node.ID()); !native.IsNil() && native.String() != text {
			parts = append(parts, "Here `"+text+"`, of which PHP itself makes sure of `"+native.String()+"`.")
		} else if len(of) == 0 {
			parts = append(parts, code(text))
		} else if !strings.Contains(strings.Join(parts, ""), text) {
			parts = append(parts, "Here `"+text+"`.")
		}
	}
	if len(parts) == 0 {
		return nil, nil
	}
	out := &protocol.Hover{Contents: p.markup(strings.Join(parts, "\n\n"))}
	if !node.IsNil() && len(of) == 0 {
		r := p.Range(node.Span())
		out.Range = &r
	}
	return out, nil
}

// markup gives text as the client can show it.
func (v *view) markup(text string) *protocol.MarkupContent {
	formats := of(v.client.textDocument.Hover).ContentFormat
	if len(formats) > 0 && !slices.Contains(formats, protocol.MarkupKindMarkdown) {
		return &protocol.MarkupContent{Kind: protocol.MarkupKindPlainText, Value: strings.NewReplacer("```php\n<?php\n", "", "\n```", "", "**", "", "`", "").Replace(text)}
	}
	return &protocol.MarkupContent{Kind: protocol.MarkupKindMarkdown, Value: text}
}

// thrown tells what a function or method of the project may throw.
func (v *view) thrown(ctx context.Context, of session.Symbol) string {
	var m analyzer.Declared
	v.Read(func(in session.Declarations) {
		switch of.Kind {
		case session.SymbolFunction:
			m.Member, _ = in.Function(of.Name)
		case session.SymbolMethod:
			if look, ok := lookup(in, of); ok {
				m.Member = look.Member()
			}
		case session.SymbolClass, session.SymbolConstant, session.SymbolProperty, session.SymbolClassConstant, session.SymbolVariable:
		}
	})
	if m.Member == (codex.Member{}) || !v.Ours(m.Member.File().Path()) || (session.Location{Path: m.Member.File().Path()}).Builtin() {
		return ""
	}
	classes, extent, err := v.Throws(ctx, m.Member)
	if err != nil || len(classes) == 0 && extent == analyzer.ThrowsOpen {
		return ""
	}
	text := "Throws nothing"
	if len(classes) > 0 {
		text = "Throws `" + strings.Join(classes, "`, `") + "`"
	}
	if extent == analyzer.ThrowsOpen {
		text += " and maybe more"
	}
	return text + "."
}
