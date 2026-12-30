package server

import (
	"context"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/types"

	"github.com/stubbedev/phpelt/protocol"
)

// Hints tells what is shown between the code.
type Hints struct {
	ParameterNames bool `json:"parameterNames"`
	ReturnTypes    bool `json:"returnTypes"`
	ParameterTypes bool `json:"parameterTypes"`
	VariableTypes  bool `json:"variableTypes"`
}

type hinter struct {
	*place
	seen   session.Inspection
	within ast.Span
	show   Hints
	found  []protocol.InlayHint
}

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
	h := &hinter{place: p, seen: seen, within: p.Span(params.Range), show: c.settings.Hints, found: []protocol.InlayHint{}}
	p.Read(func(in session.Declarations) {
		ast.Walk(seen.Tree.Program(), func(n ast.Node) bool {
			if n.Span().End <= h.within.Start || n.Span().Start >= h.within.End {
				return false
			}
			h.enter(in, n)
			return true
		})
	})
	return h.found, nil
}

func argsOf(n ast.Node) (ast.ArgList, bool) {
	if c, ok := ast.As[ast.Call](n); ok {
		return c.Args(), true
	} else if c, ok := ast.As[ast.MethodCall](n); ok {
		return c.Args(), true
	} else if c, ok := ast.As[ast.StaticCall](n); ok {
		return c.Args(), true
	} else if c, ok := ast.As[ast.New](n); ok {
		return c.Args(), true
	}
	return ast.ArgList{}, false
}

func (h *hinter) enter(in session.Declarations, n ast.Node) {
	if args, ok := argsOf(n); ok && h.show.ParameterNames && !args.IsNil() {
		h.arguments(in, n, args)
		return
	}
	if f, ok := ast.As[ast.Closure](n); ok {
		h.callable(f.ReturnType(), f.Params(), h.seen.TypeOf(n.ID()), f.Body().Span().Start)
	} else if f, ok := ast.As[ast.ArrowFunction](n); ok {
		h.callable(f.ReturnType(), f.Params(), h.seen.TypeOf(n.ID()), f.Body().Span().Start)
	} else if a, ok := ast.As[ast.Assign](n); ok && h.show.VariableTypes && a.Target().Kind() == ast.KindVariable {
		if t := h.seen.TypeOf(a.Value().ID()); !t.IsNil() {
			h.typed(a.Target().Span().End, t)
		}
	}
}

// told leaves out the types that say nothing, or say too much for a line.
func told(t types.Type) (string, bool) {
	if t.IsNil() || t.Kind() == types.KindMixed {
		return "", false
	}
	text := t.Describe()
	return text, len(text) <= mostHinted
}

// mostHinted is the length of the longest type that is shown within a line.
const mostHinted = 48

func (h *hinter) typed(at uint32, t types.Type) {
	if text, ok := told(t); ok {
		h.found = append(h.found, protocol.InlayHint{Position: h.Position(at), Label: protocol.String(": " + text), Kind: protocol.InlayHintKindType})
	}
}

// behind gives where the parentheses end that hold the parameters.
func (h *hinter) behind(params ast.Nodes[ast.Param], body uint32) (uint32, bool) {
	from := uint32(0)
	for _, p := range params.All() {
		from = p.Span().End
	}
	if from == 0 || body < from {
		return 0, false
	}
	at := strings.IndexByte(h.Src[from:body], ')')
	return from + uint32(at) + 1, at >= 0
}

func (h *hinter) callable(written ast.Type, params ast.Nodes[ast.Param], t types.Type, body uint32) {
	if t.IsNil() || t.Kind() != types.KindCallable {
		return
	}
	if at, ok := h.behind(params, body); ok && h.show.ReturnTypes && written.IsNil() {
		h.typed(at, t.Return())
	}
	if !h.show.ParameterTypes {
		return
	}
	known := slices.Collect(t.Elems())
	for i, param := range params.All() {
		if !param.Type().IsNil() || i >= len(known) {
			continue
		}
		if text, ok := told(known[i].ParamType()); ok {
			h.found = append(h.found, protocol.InlayHint{Position: h.Position(param.Span().Start), Label: protocol.String(text), Kind: protocol.InlayHintKindType, PaddingRight: true})
		}
	}
}

func (h *hinter) arguments(in session.Declarations, call ast.Node, args ast.ArgList) {
	callees := h.seen.Callees(call.ID())
	if len(callees) != 1 {
		return
	}
	of := calleeSymbol(callees[0])
	var m codex.Member
	if of.Kind == session.SymbolFunction {
		m, _ = in.Function(of.Name)
	} else if look, ok := lookup(in, of); ok {
		m = look.Member()
	}
	if m == (codex.Member{}) {
		return
	}
	var names []string
	for p := range m.Params() {
		name := p.Name()
		if p.Flags()&symbols.Variadic != 0 {
			name = "..." + name
		}
		names = append(names, name)
	}
	for i, arg := range args.Args().All() {
		if !arg.Name().IsNil() || arg.Unpack() || arg.Placeholder() || i >= len(names) {
			return
		}
		if h.says(arg.Value(), names[i]) {
			continue
		}
		h.found = append(h.found, protocol.InlayHint{
			Position: h.Position(arg.Span().Start), Label: protocol.String(names[i] + ":"), Kind: protocol.InlayHintKindParameter, PaddingRight: true, Data: targetOf(of, h.path),
		})
	}
}

// says tells whether an argument already names what the parameter does.
func (h *hinter) says(value ast.Expr, name string) bool {
	written := strings.ToLower(strings.NewReplacer("_", "", "$", "", "()", "").Replace(value.Span().Text(h.Src)))
	return strings.HasSuffix(written, strings.ToLower(strings.ReplaceAll(name, "_", "")))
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
