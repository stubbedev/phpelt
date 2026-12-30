package server

import (
	"context"

	hintsof "github.com/stubbedev/phpkit/hints"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

// Hints tells what is shown between the code.
type Hints struct {
	ParameterNames bool `json:"parameterNames"`
	ReturnTypes    bool `json:"returnTypes"`
	ParameterTypes bool `json:"parameterTypes"`
	VariableTypes  bool `json:"variableTypes"`
}

// kinds are those that are asked of phpkit.
func (h Hints) kinds() (kinds hintsof.Kind) {
	for kind, wanted := range map[hintsof.Kind]bool{
		hintsof.ParameterName: h.ParameterNames, hintsof.ReturnType: h.ReturnTypes, hintsof.ParameterType: h.ParameterTypes, hintsof.VariableType: h.VariableTypes,
	} {
		if wanted {
			kinds |= kind
		}
	}
	return kinds
}

// mostHinted is the length of the longest type that is shown within a line.
const mostHinted = 48

func hints(ctx context.Context, c *call, params protocol.InlayHintParams) ([]protocol.InlayHint, error) {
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
	var found []hintsof.Hint
	p.Read(func(in session.Declarations) {
		found = hintsof.Of(in, seen, p.Span(params.Range), c.settings.Hints.kinds())
	})
	out := make([]protocol.InlayHint, 0, len(found))
	for _, h := range found {
		hint := protocol.InlayHint{Position: p.Position(h.At), Kind: protocol.InlayHintKindType, Label: protocol.String(": " + h.Text)}
		switch h.Kind {
		case hintsof.ParameterName:
			hint.Label, hint.Kind, hint.PaddingRight, hint.Data = protocol.String(h.Text+":"), protocol.InlayHintKindParameter, true, targetOf(h.Of, p.path)
		case hintsof.ParameterType:
			hint.Label, hint.PaddingRight = protocol.String(h.Text), true
		case hintsof.ReturnType, hintsof.VariableType:
		}
		if h.Kind == hintsof.ParameterName || len(h.Text) <= mostHinted {
			out = append(out, hint)
		}
	}
	return out, nil
}

func resolveHint(ctx context.Context, c *call, hint protocol.InlayHint) (protocol.InlayHint, error) {
	if len(hint.Data) == 0 {
		return hint, nil
	}
	v, t, err := c.resolve(ctx, hint.Data)
	if err != nil {
		return hint, err
	}
	of := t.symbol()
	label, _ := hint.Label.(protocol.String)
	part := protocol.InlayHintLabelPart{Value: string(label)}
	if at, ok := v.Declaration(of); ok {
		if l, err := v.places().location(at.Path, at.Span); err == nil {
			part.Location = &l
		}
	}
	hint.Label = protocol.InlayHintLabelParts{part}
	if text := v.documentation(of); text != "" {
		hint.Tooltip = v.markup(text)
	}
	return hint, nil
}
