package server

import (
	"cmp"
	"context"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/csscolor"
	"github.com/stubbedev/phpkit/cursor"
	"github.com/stubbedev/phpkit/folding"
	"github.com/stubbedev/phpkit/htmltag"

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
			var chain *protocol.SelectionRange
			for _, s := range cursor.Around(tree, text.Src, text.Offset(at)) {
				chain = &protocol.SelectionRange{Range: text.Range(s), Parent: chain}
			}
			out = append(out, *chain)
		}
	})
	return out, err
}

func colours(_ context.Context, c *call, params protocol.DocumentColorParams) ([]protocol.ColorInformation, error) {
	found := []protocol.ColorInformation{}
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		for at, color := range csscolor.In(tree, text.Src) {
			found = append(found, protocol.ColorInformation{Range: text.Range(at), Color: protocol.Color(color)})
		}
	})
	return found, err
}

func colourPresentations(_ context.Context, _ *call, params protocol.ColorPresentationParams) ([]protocol.ColorPresentation, error) {
	color := csscolor.Color(params.Color)
	out := []protocol.ColorPresentation{}
	for _, text := range []string{color.Hex(), color.RGB()} {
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
		for _, value := range cursor.Values(tree, text.Src, ast.Span{Start: stopped.Start, End: within.End}) {
			at := value.Span()
			switch {
			case at.End <= within.Start:
			case value.Kind() == ast.KindVariable:
				found = append(found, &protocol.InlineValueVariableLookup{Range: text.Range(at), VariableName: at.Text(text.Src), CaseSensitiveLookup: true})
			default:
				found = append(found, &protocol.InlineValueEvaluatableExpression{Range: text.Range(at), Expression: at.Text(text.Src)})
			}
		}
	})
	return found, err
}

func link(_ context.Context, c *call, params protocol.LinkedEditingRangeParams) (*protocol.LinkedEditingRanges, error) {
	var found *protocol.LinkedEditingRanges
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		if pair, ok := htmltag.PairAt(tree, text.Src, text.Offset(params.Position)); ok {
			found = &protocol.LinkedEditingRanges{Ranges: []protocol.Range{text.Range(pair.Start), text.Range(pair.End)}, WordPattern: htmltag.NamePattern}
		}
	})
	return found, err
}
