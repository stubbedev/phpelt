package server

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format"
	"github.com/stubbedev/phpkit/format/mago"
	"github.com/stubbedev/phpkit/format/pint"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/protocol"
)

// OnSave tells what is done to a document before it is saved.
type OnSave struct {
	Format          bool `json:"format"`
	OrganizeImports bool `json:"organizeImports"`
}

type formatter func(path, src string) (string, error)

func exists(fsys fs.FS, path string) bool {
	_, err := fs.Stat(fsys, hostfs.Name(path))
	return err == nil
}

// style gives the tool that the project uses: that which it has a configuration for, or else
// Pint, with its rules for PER where the project does not require Pint.
func (v *view) style() Formatter {
	if chosen := v.settings.Formatter; chosen != FormatterAuto {
		return chosen
	}
	dir := v.project.Dir
	if !exists(v.host.FS, filepath.Join(dir, pint.FileName)) {
		for _, name := range []string{mago.FileName, mago.DistFileName} {
			for _, kind := range []string{".toml", ".yaml", ".yml", ".json"} {
				if exists(v.host.FS, filepath.Join(dir, name+kind)) {
					return FormatterMago
				}
			}
		}
	}
	return FormatterPint
}

// formatter gives what formats a file, or none for a file that the project leaves out.
func (p *place) formatter() (formatter, error) {
	dir := p.project.Dir
	file, inside := hostfs.Within(dir, p.path)
	if !inside || !p.Ours(p.path) {
		return nil, nil
	}
	file = filepath.ToSlash(file)
	if p.cell {
		file += phpExtension
	}
	switch p.style() {
	case FormatterMago:
		cfg, err := mago.Load(p.host.FS, dir)
		if err != nil {
			return nil, err
		}
		files, err := cfg.Files()
		if err != nil || len(cfg.Source.Paths) > 0 && !files.Has(file) {
			return nil, err
		}
		tool := cfg.Formatter()
		return func(path, src string) (string, error) {
			out, err := tool.Format(path, src)
			return out, err
		}, nil
	case FormatterPint, FormatterAuto:
		cfg, err := p.pint()
		if err != nil {
			return nil, err
		}
		files, err := cfg.Files()
		if err != nil || !files.Has(file) {
			return nil, err
		}
		tool, err := cfg.Formatter(p.Version)
		if err != nil {
			return nil, err
		}
		return func(path, src string) (string, error) {
			out, err := tool.Format(path, src)
			return out.Source, err
		}, nil
	case FormatterNone:
	}
	return nil, nil
}

const pintPackage = "laravel/pint"

func (v *view) pint() (pint.Config, error) {
	dir := v.project.Dir
	cfg, err := pint.Load(v.host.FS, dir)
	if err != nil || exists(v.host.FS, filepath.Join(dir, pint.FileName)) {
		return cfg, err
	}
	installed, err := composer.Installed(v.host.FS, v.Autoload.VendorDir())
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return cfg, err
	}
	for _, p := range installed {
		if p.Name == pintPackage {
			return cfg, nil
		}
	}
	cfg.Preset = pint.PresetPER
	return cfg, nil
}

// formattedAs formats a text as the document that it is to become.
func (p *place) formattedAs(src string) (string, error) {
	tool, err := p.formatter()
	if err != nil || tool == nil {
		return src, err
	}
	return tool(p.path, src)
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
		return p.Edits(continued(p.Src, tree, offset))
	}
	var ended ast.Span
	ast.Covering(tree, ast.Span{Start: max(offset, 1) - 1, End: offset}, func(n ast.Node) bool {
		if n.Span().End == offset && ended == (ast.Span{}) && n.Kind() != ast.KindProgram {
			ended = n.Span()
		}
		return true
	})
	if ended == (ast.Span{}) || len(tree.Errors) > 0 {
		return []protocol.TextEdit{}, nil
	}
	if !p.Has(ended) {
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

func continued(src string, tree *ast.File, offset uint32) ast.TextEdits {
	for doc := range tree.Docs() {
		if doc.Doc.Start >= offset || offset >= doc.Doc.End {
			continue
		}
		lineStart := strings.LastIndex(src[:offset], newline) + 1
		line, _, _ := strings.Cut(src[lineStart:], newline)
		if strings.Contains(line, "*") {
			return nil
		}
		above := src[:doc.Doc.Start]
		indent := above[strings.LastIndex(above, newline)+1:]
		indent = indent[:len(indent)-len(strings.TrimLeft(indent, " \t"))]
		return ast.TextEdits{{Span: ast.Span{Start: uint32(lineStart), End: offset}, Text: indent + " * "}}
	}
	return nil
}
