package document

import (
	"errors"
	"fmt"
	"slices"

	"github.com/stubbedev/phpkit/ast"

	"github.com/stubbedev/phpls/protocol"
)

// ErrOutside is given for a change of text that the document does not have.
var ErrOutside = errors.New("a change outside of the document")

// Text is a source with its lines, and the units in which a client counts its columns.
type Text struct {
	Src      string
	lines    ast.Lines
	encoding protocol.PositionEncodingKind
}

func NewText(src string, encoding protocol.PositionEncodingKind) Text {
	return Text{Src: src, lines: ast.NewLines(src), encoding: encoding}
}

func (t Text) offset(p protocol.Position) (uint32, bool) {
	line, col := int(p.Line), int(p.Character)
	switch t.encoding {
	case protocol.PositionEncodingKindUTF8:
		return t.lines.Offset(t.Src, line, col)
	case protocol.PositionEncodingKindUTF32:
		return t.lines.UTF32Offset(t.Src, line, col)
	}
	return t.lines.UTF16Offset(t.Src, line, col)
}

// Offset gives the byte at a position, and the end of the text for one that is behind it.
func (t Text) Offset(p protocol.Position) uint32 {
	off, inside := t.offset(p)
	if !inside {
		return uint32(len(t.Src))
	}
	return off
}

func (t Text) Position(offset uint32) protocol.Position {
	var line, col int
	switch t.encoding {
	case protocol.PositionEncodingKindUTF8:
		line, col = t.lines.Position(offset)
	case protocol.PositionEncodingKindUTF32:
		line, col = t.lines.UTF32Position(t.Src, offset)
	default:
		line, col = t.lines.UTF16Position(t.Src, offset)
	}
	return protocol.Position{Line: uint32(line), Character: uint32(col)}
}

func (t Text) Range(s ast.Span) protocol.Range {
	return protocol.Range{Start: t.Position(s.Start), End: t.Position(s.End)}
}

func (t Text) Span(r protocol.Range) ast.Span {
	start, end := t.Offset(r.Start), t.Offset(r.End)
	return ast.Span{Start: min(start, end), End: max(start, end)}
}

// All is the range of the whole text.
func (t Text) All() protocol.Range { return t.Range(ast.Span{End: uint32(len(t.Src))}) }

// Edits gives what a client has to do for some edits of the text.
func (t Text) Edits(edits ast.TextEdits) ([]protocol.TextEdit, error) {
	sorted, err := edits.Sorted()
	if err != nil {
		return nil, err
	}
	out := make([]protocol.TextEdit, len(sorted))
	for i, e := range sorted {
		out[i] = protocol.TextEdit{Range: t.Range(e.Span), NewText: e.Text}
	}
	return out, nil
}

// Change gives the text after the changes of a client, each of which is of the text that the one
// before it left.
func (t Text) Change(changes []protocol.TextDocumentContentChangeEvent) (Text, error) {
	if whole := slices.IndexFunc(changes, func(c protocol.TextDocumentContentChangeEvent) bool {
		_, ok := c.(*protocol.TextDocumentContentChangeWholeDocument)
		return ok
	}); whole > 0 {
		return t.Change(changes[whole:])
	}
	for _, change := range changes {
		switch c := change.(type) {
		case *protocol.TextDocumentContentChangeWholeDocument:
			t = NewText(c.Text, t.encoding)
		case *protocol.TextDocumentContentChangePartial:
			if int(c.Range.End.Line) > len(t.lines) {
				return t, fmt.Errorf("%w: line %d of %d", ErrOutside, c.Range.End.Line, len(t.lines))
			}
			at := t.Span(c.Range)
			t = NewText(t.Src[:at.Start]+c.Text+t.Src[at.End:], t.encoding)
		}
	}
	return t, nil
}
