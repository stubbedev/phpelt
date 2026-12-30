package document

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"

	"github.com/stubbedev/phpelt/protocol"
)

// ErrOutside is given for a change of text that the document does not have.
var ErrOutside = errors.New("a change outside of the document")

// Text is a source with its lines, and the units in which a client counts its columns. The client
// may have a part of it only, from whose start it counts the lines.
type Text struct {
	Src      string
	lines    ast.Lines
	encoding protocol.PositionEncodingKind
	part     ast.Span
	above    uint32
}

func NewText(src string, encoding protocol.PositionEncodingKind) Text {
	return Text{Src: src, lines: ast.NewLines(src), encoding: encoding, part: ast.Span{End: uint32(len(src))}}
}

// window gives the part that the client has, which is to begin at the start of a line.
func (t Text) window(from, to int) Text {
	line, _ := t.lines.Position(uint32(from))
	t.part, t.above = ast.Span{Start: uint32(from), End: uint32(to)}, uint32(line)
	return t
}

// Part is what the client has of the source, and Has tells whether something is in it.
func (t Text) Part() ast.Span { return t.part }

func (t Text) Has(s ast.Span) bool { return t.part.Start <= s.Start && s.End <= t.part.End }

func (t Text) offset(p protocol.Position) (uint32, bool) {
	line, col := int(p.Line+t.above), int(p.Character)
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
		return t.part.End
	}
	return min(off, t.part.End)
}

// Position gives where a byte is, or the nearest that the client has.
func (t Text) Position(offset uint32) protocol.Position {
	offset = min(max(offset, t.part.Start), t.part.End)
	var line, col int
	switch t.encoding {
	case protocol.PositionEncodingKindUTF8:
		line, col = t.lines.Position(offset)
	case protocol.PositionEncodingKindUTF32:
		line, col = t.lines.UTF32Position(t.Src, offset)
	default:
		line, col = t.lines.UTF16Position(t.Src, offset)
	}
	return protocol.Position{Line: uint32(line) - t.above, Character: uint32(col)}
}

func (t Text) Range(s ast.Span) protocol.Range {
	return protocol.Range{Start: t.Position(s.Start), End: t.Position(s.End)}
}

func (t Text) Span(r protocol.Range) ast.Span {
	start, end := t.Offset(r.Start), t.Offset(r.End)
	return ast.Span{Start: min(start, end), End: max(start, end)}
}

// All is the range of the whole text.
func (t Text) All() protocol.Range { return t.Range(t.part) }

// Taking gives an edit as one of the text, if it can be. What is written as a line after the last
// one is written behind that.
func (t Text) Taking(e ast.TextEdit) (ast.TextEdit, bool) {
	if t.Has(e.Span) {
		return e, true
	}
	line, whole := strings.CutSuffix(e.Text, "\n")
	if !whole || e.Span.Start != e.Span.End || e.Span.Start != t.part.End+1 || t.Src[t.part.End] != '\n' {
		return e, false
	}
	return ast.TextEdit{Span: ast.Span{Start: t.part.End, End: t.part.End}, Text: "\n" + line}, true
}

// Edits gives what a client has to do for some edits of the text.
func (t Text) Edits(edits ast.TextEdits) ([]protocol.TextEdit, error) {
	sorted, err := edits.Sorted()
	if err != nil {
		return nil, err
	}
	out := make([]protocol.TextEdit, len(sorted))
	for i, e := range sorted {
		if !t.Has(e.Span) {
			return nil, fmt.Errorf("%w: bytes %d to %d", ErrOutside, e.Span.Start, e.Span.End)
		}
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
			if int(c.Range.End.Line+t.above) > len(t.lines) {
				return t, fmt.Errorf("%w: line %d of %d", ErrOutside, c.Range.End.Line, len(t.lines))
			}
			at := t.Span(c.Range)
			t = NewText(t.Src[:at.Start]+c.Text+t.Src[at.End:], t.encoding)
		}
	}
	return t, nil
}
