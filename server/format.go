package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/format"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/protocol"
)

// OnSave tells what is done to a document before it is saved.
type OnSave struct {
	Format          bool `json:"format"`
	OrganizeImports bool `json:"organizeImports"`
}

// formatter gives what formats a file, or none for a file that the project leaves out.
func (p *place) formatter() (style.Tool, bool, error) {
	file, inside := hostfs.Within(p.project.Dir, p.path)
	if !inside || !p.Ours(p.path) {
		return style.Tool{}, false, nil
	}
	file = filepath.ToSlash(file)
	if p.cell {
		file += phpExtension
	}
	tool, err := style.Load(p.Styled(), p.settings.Formatter)
	return tool, err == nil && tool.Has(file), err
}

// formattedAs formats a text as the document that it is to become.
func (p *place) formattedAs(src string) (string, error) {
	tool, formats, err := p.formatter()
	if err != nil || !formats {
		return src, err
	}
	return tool.Format(p.path, src)
}

func (p *place) formatted() (string, error) {
	after, err := p.formattedAs(p.alone.Src)
	if err != nil || !p.cell || after == p.alone.Src {
		return after, err
	}
	// A cell is no file, so that nothing is wanted around it.
	if head := p.alone.Src[:p.alone.Part().Start]; head != "" {
		after = head + strings.TrimLeft(strings.TrimPrefix(after, strings.TrimSpace(head)), "\r\n")
	}
	if !strings.HasSuffix(p.alone.Src, newline) {
		after = strings.TrimRight(after, "\r\n")
	}
	return after, nil
}

func (p *place) format() ([]protocol.TextEdit, error) {
	after, err := p.formatted()
	if err != nil {
		return nil, err
	}
	return p.alone.Edits(format.Edits(p.alone.Src, after))
}

func formatAll(ctx context.Context, c *call, params protocol.DocumentFormattingParams) ([]protocol.TextEdit, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	return p.format()
}

func formatRange(ctx context.Context, c *call, params protocol.DocumentRangeFormattingParams) ([]protocol.TextEdit, error) {
	return formatRanges(ctx, c, protocol.DocumentRangesFormattingParams{TextDocument: params.TextDocument, Ranges: []protocol.Range{params.Range}, Options: params.Options})
}

func formatRanges(ctx context.Context, c *call, params protocol.DocumentRangesFormattingParams) ([]protocol.TextEdit, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	spans := make([]ast.Span, len(params.Ranges))
	for i, r := range params.Ranges {
		spans[i] = p.alone.Span(r)
	}
	edits, err := p.formattedIn(spans)
	if err != nil {
		return nil, err
	}
	return p.alone.Edits(edits)
}

// formattedIn gives the edits of the formatter that touch any of some spans of the text alone.
func (p *place) formattedIn(spans []ast.Span) (ast.TextEdits, error) {
	after, err := p.formatted()
	if err != nil {
		return nil, err
	}
	var edits ast.TextEdits
	taken := map[ast.TextEdit]bool{}
	for _, span := range spans {
		some, err := format.EditsIn(p.path, p.alone.Src, after, span, p.Version)
		if err != nil {
			return nil, err
		}
		for _, edit := range some {
			if !taken[edit] {
				taken[edit] = true
				edits = append(edits, edit)
			}
		}
	}
	return edits, nil
}

const newline = "\n"

// formatTyped continues a docblock on a new line, and formats what a brace or semicolon ends.
func formatTyped(ctx context.Context, c *call, params protocol.DocumentOnTypeFormattingParams) ([]protocol.TextEdit, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	offset := p.Offset(params.Position)
	_, tree, err := p.Tree(p.path)
	if err != nil {
		return nil, err
	}
	if params.Ch == newline {
		return p.Edits(format.ContinueDoc(tree, p.Src, offset))
	}
	ended, ok := format.EndedAt(tree, offset)
	if !ok || !p.Has(ended) {
		return []protocol.TextEdit{}, nil
	}
	from, to := p.Part().Start, p.alone.Part().Start
	edits, err := p.formattedIn([]ast.Span{{Start: ended.Start - from + to, End: ended.End - from + to}})
	if errors.Is(err, format.ErrBroken) {
		return []protocol.TextEdit{}, nil
	}
	if err != nil {
		return nil, err
	}
	return p.alone.Edits(edits)
}
