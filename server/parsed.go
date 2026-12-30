package server

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/folding"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// What is in this file goes by the text of a document alone, and does not wait for its project.

var foldKinds = [...]protocol.FoldingRangeKind{
	folding.Comment: protocol.FoldingRangeKindComment, folding.Imports: protocol.FoldingRangeKindImports, folding.Region: protocol.FoldingRangeKindRegion,
}

func fold(_ context.Context, c *call, params protocol.FoldingRangeParams) ([]protocol.FoldingRange, error) {
	can := of(c.client.textDocument.FoldingRange)
	found := []protocol.FoldingRange{}
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		for _, part := range folding.Of(tree, text.Src) {
			at, kind := text.Range(part.Span), foldKinds[part.Kind]
			if can.LineFoldingOnly && kind == "" {
				// The line of the closing bracket stays in sight.
				at.End.Line = max(at.End.Line, 1) - 1
			}
			if at.End.Line <= at.Start.Line {
				continue
			}
			shut := protocol.FoldingRange{StartLine: at.Start.Line, EndLine: at.End.Line, Kind: kind, CollapsedText: part.Name}
			if !can.LineFoldingOnly {
				shut.StartCharacter, shut.EndCharacter = at.Start.Character, at.End.Character
			}
			found = append(found, shut)
		}
	})
	slices.SortStableFunc(found, func(x, y protocol.FoldingRange) int {
		return cmp.Or(cmp.Compare(x.StartLine, y.StartLine), cmp.Compare(y.EndLine, x.EndLine))
	})
	found = slices.CompactFunc(found, func(x, y protocol.FoldingRange) bool { return can.LineFoldingOnly && x.StartLine == y.StartLine })
	if most := int(can.RangeLimit); most > 0 && len(found) > most {
		found = found[:most]
	}
	return found, err
}

func selectRanges(_ context.Context, c *call, params protocol.SelectionRangeParams) ([]protocol.SelectionRange, error) {
	out := make([]protocol.SelectionRange, 0, len(params.Positions))
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		for _, at := range params.Positions {
			offset := text.Offset(at)
			spans := []ast.Span{{End: uint32(len(text.Src))}}
			add := func(s ast.Span) {
				if s != spans[len(spans)-1] {
					spans = append(spans, s)
				}
			}
			ast.Covering(tree, ast.Span{Start: offset, End: offset}, func(n ast.Node) bool {
				add(n.Span())
				return true
			})
			if word := wordAt(text.Src, offset); word.Start < word.End && spans[len(spans)-1].Covers(word) {
				add(word)
			}
			var chain *protocol.SelectionRange
			for _, s := range spans {
				chain = &protocol.SelectionRange{Range: text.Range(s), Parent: chain}
			}
			out = append(out, *chain)
		}
	})
	return out, err
}

func wordAt(src string, offset uint32) ast.Span {
	at := ast.Span{Start: offset, End: offset}
	for at.Start > 0 && lexer.IsLabelChar(src[at.Start-1]) {
		at.Start--
	}
	for int(at.End) < len(src) && lexer.IsLabelChar(src[at.End]) {
		at.End++
	}
	return at
}

var colour = regexp.MustCompile(`#(?:[0-9a-fA-F]{8}|[0-9a-fA-F]{6}|[0-9a-fA-F]{3,4})\b|rgba?\(\s*(\d{1,3})\s*,\s*(\d{1,3})\s*,\s*(\d{1,3})\s*(?:,\s*(\d*\.?\d+)\s*)?\)`)

func colours(_ context.Context, c *call, params protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
	found := []protocol.ColorInformation{}
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		for _, t := range tree.Tokens(nil, text.Src) {
			switch t.Kind {
			case token.ConstantString, token.EncapsedAndWhitespace, token.InlineHTML:
			default:
				continue
			}
			for _, m := range colour.FindAllStringSubmatchIndex(t.Text(text.Src), -1) {
				part := func(i int) string {
					if m[2*i] < 0 {
						return ""
					}
					return t.Text(text.Src)[m[2*i]:m[2*i+1]]
				}
				at := ast.Span{Start: t.Start + uint32(m[0]), End: t.Start + uint32(m[1])}
				found = append(found, protocol.ColorInformation{Range: text.Range(at), Color: colourOf(part)})
			}
		}
	})
	return found, err
}

func colourOf(part func(int) string) protocol.Color {
	text := part(0)
	channel := func(s string, base int) float64 {
		n, _ := strconv.ParseUint(s, base, 32)
		return min(float64(n)/math.MaxUint8, 1)
	}
	if hex, ok := strings.CutPrefix(text, "#"); ok {
		if len(hex) < 6 {
			var twice strings.Builder
			for i := range len(hex) {
				twice.WriteString(hex[i:i+1] + hex[i:i+1])
			}
			hex = twice.String()
		}
		hex += "ff"
		return protocol.Color{Red: channel(hex[:2], 16), Green: channel(hex[2:4], 16), Blue: channel(hex[4:6], 16), Alpha: channel(hex[6:8], 16)}
	}
	alpha := 1.0
	if part(4) != "" {
		alpha, _ = strconv.ParseFloat(part(4), 64)
	}
	return protocol.Color{Red: channel(part(1), 10), Green: channel(part(2), 10), Blue: channel(part(3), 10), Alpha: min(alpha, 1)}
}

func colourPresentations(_ context.Context, _ *call, params protocol.ColorPresentationParams) ([]protocol.ColorPresentation, error) {
	c := params.Color
	of := func(v float64) int { return int(math.Round(v * math.MaxUint8)) }
	hex := fmt.Sprintf("#%02x%02x%02x", of(c.Red), of(c.Green), of(c.Blue))
	rgb := fmt.Sprintf("rgb(%d, %d, %d)", of(c.Red), of(c.Green), of(c.Blue))
	if c.Alpha < 1 {
		hex += fmt.Sprintf("%02x", of(c.Alpha))
		rgb = fmt.Sprintf("rgba(%d, %d, %d, %s)", of(c.Red), of(c.Green), of(c.Blue), strconv.FormatFloat(math.Round(c.Alpha*100)/100, 'f', -1, 64))
	}
	out := []protocol.ColorPresentation{}
	for _, text := range []string{hex, rgb} {
		out = append(out, protocol.ColorPresentation{Label: text, TextEdit: &protocol.TextEdit{Range: params.Range, NewText: text}})
	}
	return out, nil
}

// inlineValues gives what a debugger shows in the function that it stopped in, up to where it did.
func inlineValues(_ context.Context, c *call, params protocol.InlineValueParams) ([]protocol.InlineValue, error) {
	found := []protocol.InlineValue{}
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		within, stopped := text.Span(params.Range), text.Span(params.Context.StoppedLocation)
		within.End = min(within.End, stopped.End)
		body := tree.Program().Node()
		ast.Covering(tree, ast.Span{Start: stopped.Start, End: stopped.Start}, func(n ast.Node) bool {
			switch n.Kind() {
			case ast.KindMethod, ast.KindFunctionDecl, ast.KindClosure, ast.KindArrowFunction, ast.KindPropertyHook:
				body = n
			default:
			}
			return true
		})
		ast.WalkOwnCode(body, func(n ast.Node) bool {
			at := n.Span()
			if at.Start >= within.End || at.End <= within.Start || n.Kind() == ast.KindArrowFunction && at != body.Span() {
				return false
			}
			switch n.Kind() {
			case ast.KindVariable:
				if at.Text(text.Src) != "$"+token.TextThis {
					found = append(found, &protocol.InlineValueVariableLookup{Range: text.Range(at), VariableName: at.Text(text.Src), CaseSensitiveLookup: true})
				}
			case ast.KindPropertyFetch, ast.KindStaticPropertyFetch:
				if strings.ContainsAny(at.Text(text.Src), "()=") {
					return true
				}
				found = append(found, &protocol.InlineValueEvaluatableExpression{Range: text.Range(at), Expression: at.Text(text.Src)})
				return false
			default:
			}
			return true
		})
	})
	return found, err
}

// tag is one of HTML by where its name is.
type tag struct {
	name    ast.Span
	closing bool
}

var htmlTag = regexp.MustCompile(`<(/?)([a-zA-Z][-.:\w]*)((?:[^<>"']|"[^"]*"|'[^']*')*?)(/?)>`)

// voids are the elements that have no end tag.
var voids = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// html gives the text outside of PHP with PHP blanked out, so that offsets stay.
func html(src string, tree *ast.File) string {
	out := []byte(strings.Repeat(" ", len(src)))
	for _, t := range tree.Tokens(nil, src) {
		if t.Kind == token.InlineHTML {
			copy(out[t.Start:t.End], src[t.Start:t.End])
		}
	}
	return string(out)
}

func link(_ context.Context, c *call, params protocol.LinkedEditingRangeParams) (*protocol.LinkedEditingRanges, error) {
	var found *protocol.LinkedEditingRanges
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		offset := text.Offset(params.Position)
		var open []tag
		for _, m := range htmlTag.FindAllStringSubmatchIndex(html(text.Src, tree), -1) {
			t := tag{ast.Span{Start: uint32(m[4]), End: uint32(m[5])}, m[3] > m[2]}
			name := t.name.Text(text.Src)
			switch {
			case !t.closing && m[9] == m[8] && !voids[strings.ToLower(name)]:
				open = append(open, t)
			case t.closing:
				for i := len(open) - 1; i >= 0; i-- {
					first := open[i].name
					if first.Text(text.Src) != name {
						continue
					}
					if first.Start <= offset && offset <= first.End || t.name.Start <= offset && offset <= t.name.End {
						found = &protocol.LinkedEditingRanges{Ranges: []protocol.Range{text.Range(first), text.Range(t.name)}, WordPattern: `[a-zA-Z][-.:\w]*`}
						return
					}
					open = open[:i]
					break
				}
			}
		}
	})
	return found, err
}
