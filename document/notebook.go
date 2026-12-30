package document

import (
	"fmt"
	"slices"
	"strings"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	openTag = "<?php"
	// cellStart opens the source of a notebook or of a cell alone, and cellEnd ends the last statement of a cell, as
	// the shells of PHP that notebooks run do.
	cellStart = openTag + "\n"
	cellEnd   = "\n;\n"
)

// Notebook is one version of a notebook. Its cells of PHP are analysed as one source, in which each
// sees those before it. It does not change.
type Notebook struct {
	URI   protocol.URI
	Path  string
	cells []Document
}

// OpenNotebook takes a notebook with the documents of its cells.
func OpenNotebook(book protocol.NotebookDocument, texts []protocol.TextDocumentItem, encoding protocol.PositionEncodingKind) (Notebook, error) {
	return Notebook{URI: book.URI, Path: Path(protocol.DocumentURI(book.URI))}.splice(0, 0, book.Cells, texts, encoding)
}

func (n Notebook) splice(start, removed int, added []protocol.NotebookCell, texts []protocol.TextDocumentItem, encoding protocol.PositionEncodingKind) (Notebook, error) {
	if start < 0 || removed < 0 || start+removed > len(n.cells) {
		return n, fmt.Errorf("%w: cells %d to %d of %d", ErrOutside, start, start+removed, len(n.cells))
	}
	cells := make([]Document, len(added))
	for i, cell := range added {
		cells[i] = Document{URI: cell.Document, Path: n.Path}
		if was := slices.IndexFunc(n.cells, func(d Document) bool { return d.URI == cell.Document }); was >= 0 {
			cells[i] = n.cells[was]
		}
		for _, t := range texts {
			if t.URI == cell.Document {
				cells[i].Language, cells[i].Version, cells[i].Text = t.LanguageID, t.Version, NewText(t.Text, encoding)
			}
		}
	}
	n.cells = slices.Concat(n.cells[:start], cells, n.cells[start+removed:])
	return n, nil
}

// Change gives the notebook after a change of its cells or their text.
func (n Notebook) Change(change *protocol.NotebookDocumentCellChanges, encoding protocol.PositionEncodingKind) (Notebook, error) {
	if change == nil {
		return n, nil
	}
	if s := change.Structure; s != nil {
		var err error
		if n, err = n.splice(int(s.Array.Start), int(s.Array.DeleteCount), s.Array.Cells, s.DidOpen, encoding); err != nil {
			return n, err
		}
	}
	n.cells = slices.Clone(n.cells)
	for _, c := range change.TextContent {
		at := slices.IndexFunc(n.cells, func(d Document) bool { return d.URI == c.Document.URI })
		if at < 0 {
			return n, fmt.Errorf("%w: no cell %s", ErrOutside, c.Document.URI)
		}
		text, err := n.cells[at].Change(c.Changes)
		if err != nil {
			return n, err
		}
		n.cells[at].Text, n.cells[at].Version = text, c.Document.Version
	}
	return n, nil
}

// Documents gives the cells and the source of them all.
func (n Notebook) Documents(encoding protocol.PositionEncodingKind) ([]*Document, string) {
	var src strings.Builder
	src.WriteString(cellStart)
	type window struct{ from, to int }
	windows := make([]window, len(n.cells))
	for i, cell := range n.cells {
		if cell.Language != protocol.LanguageKindPHP {
			continue
		}
		windows[i].from = src.Len()
		if code, tagged := strings.CutPrefix(cell.Src, openTag); tagged {
			src.WriteString(strings.Repeat(" ", len(openTag)) + code)
		} else {
			src.WriteString(cell.Src)
		}
		windows[i].to = src.Len()
		src.WriteString(cellEnd)
	}
	whole := NewText(src.String(), encoding)
	documents := make([]*Document, len(n.cells))
	for i, cell := range n.cells {
		cell.Cell = true
		if cell.Read() {
			cell.Whole = whole.window(windows[i].from, windows[i].to)
			if !strings.HasPrefix(cell.Src, openTag) {
				alone := cellStart + cell.Src
				cell.Text = NewText(alone, encoding).window(len(cellStart), len(alone))
			}
		}
		documents[i] = &cell
	}
	return documents, whole.Src
}
