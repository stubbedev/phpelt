package server

import (
	"cmp"
	"context"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/search"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/signature"
	"github.com/stubbedev/phpkit/symbols"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// mostSymbols are found at once for a query, as the client asks again when more is typed.
const mostSymbols = 512

// parse gives a document and its tree without waiting for its project.
func (c *call) parse(uri protocol.DocumentURI, use func(text document.Text, tree *ast.File)) error {
	d, ok := c.documents[uri]
	if !ok {
		src, err := c.sourceOf(c.pathOf(uri))
		if err != nil {
			return err
		}
		d = document.New(uri, c.pathOf(uri), protocol.LanguageKindPHP, 0, document.NewText(src, c.client.encoding))
	}
	return d.Inspect(func(tree *ast.File) { use(d.Text, tree) })
}

// sourceOf gives a file as it is on disk, or what a project has for a path that is none.
func (c *call) sourceOf(path string) (string, error) {
	if !document.Virtual(path) {
		return c.readFile(path)
	}
	opened, _, err := c.projectOf(path).At(c.ctx, 0)
	if err != nil {
		return "", err
	}
	return opened.Source(path)
}

func outline(_ context.Context, c *call, params protocol.DocumentSymbolParams) (protocol.DocumentSymbolResult, error) {
	found := protocol.DocumentSymbols{}
	err := c.parse(params.TextDocument.URI, func(text document.Text, tree *ast.File) {
		names.Inspect(tree, text.Src, func(resolved *names.Table) {
			found = outlined(text, symbols.Build(tree, text.Src, resolved))
		})
	})
	if err != nil || of(c.client.textDocument.DocumentSymbol).HierarchicalDocumentSymbolSupport {
		return found, err
	}
	return flat(params.TextDocument.URI, "", found), nil
}

func flat(uri protocol.DocumentURI, in string, found []protocol.DocumentSymbol) protocol.SymbolInformations {
	out := protocol.SymbolInformations{}
	for _, s := range found {
		out = append(out, protocol.SymbolInformation{Name: s.Name, Kind: s.Kind, ContainerName: in, Location: protocol.Location{URI: uri, Range: s.Range}})
		out = append(out, flat(uri, s.Name, s.Children)...)
	}
	return out
}

func outlined(text document.Text, table *symbols.Table) protocol.DocumentSymbols {
	found := protocol.DocumentSymbols{}
	add := func(to *protocol.DocumentSymbols, name, detail string, kind protocol.SymbolKind, whole, at ast.Span) {
		if at.Start < whole.Start || at.End > whole.End || name == "" {
			at = ast.Span{Start: whole.Start, End: whole.Start}
		}
		*to = append(*to, protocol.DocumentSymbol{Name: cmp.Or(name, "(none)"), Detail: detail, Kind: kind, Range: text.Range(whole), SelectionRange: text.Range(at)})
	}
	for k := range table.Classes() {
		name := lexer.LastSegment(k.Name())
		if _, _, anonymous := codex.ParseAnonymousClassName(k.Name()); anonymous {
			name = "class@anonymous"
		}
		add(&found, name, "", symbolKinds[signature.OfClass(k.Kind())], k.Span(), k.NameSpan())
		children := protocol.DocumentSymbols{}
		for m := range k.Members() {
			written := m.Name()
			if m.Kind() == symbols.Property {
				written = "$" + written
			}
			add(&children, written, m.Type(), symbolKinds[signature.OfMember(m.Kind(), m.Name())], m.Span(), m.NameSpan())
		}
		found[len(found)-1].Children = children
	}
	for f := range table.Functions() {
		add(&found, lexer.LastSegment(f.Name()), f.ReturnType(), protocol.SymbolKindFunction, f.Span(), f.NameSpan())
	}
	for c := range table.Constants() {
		add(&found, lexer.LastSegment(c.Name()), "", protocol.SymbolKindConstant, c.Span(), c.NameSpan())
	}
	slices.SortStableFunc(found, func(x, y protocol.DocumentSymbol) int {
		return cmp.Or(cmp.Compare(x.Range.Start.Line, y.Range.Start.Line), cmp.Compare(x.Range.Start.Character, y.Range.Start.Character))
	})
	return found
}

// target is a symbol as a client carries it from one request to the next.
type target struct {
	Kind  session.SymbolKind `json:"kind"`
	Class string             `json:"class,omitzero"`
	Name  string             `json:"name"`
	// Path is of a file in the project of the symbol.
	Path string `json:"path"`
}

func (t target) symbol() session.Symbol {
	return session.Symbol{Kind: t.Kind, Class: t.Class, Name: t.Name}
}

func asTarget(of session.Symbol, path string) target {
	return target{Kind: of.Kind, Class: of.Class, Name: of.Name, Path: path}
}

func targetOf(of session.Symbol, path string) protocol.LSPAny {
	raw, err := protocol.Marshal(asTarget(of, path))
	if err != nil {
		return nil
	}
	return raw
}

// resolve gives the project and symbol that a client was given before.
func (c *call) resolve(ctx context.Context, data protocol.LSPAny) (*view, target, error) {
	var t target
	if err := protocol.Unmarshal(data, &t); err != nil {
		return nil, t, err
	}
	v, err := c.view(ctx, c.projectOf(t.Path))
	return v, t, err
}

func searchSymbols(ctx context.Context, c *call, params protocol.WorkspaceSymbolParams) (protocol.WorkspaceSymbolResult, error) {
	var found []search.Found
	query := search.For(params.Query)
	for _, project := range c.work.Projects() {
		v, err := c.view(ctx, project)
		if err != nil {
			return nil, err
		}
		v.Read(func(in session.Declarations) { found = append(found, search.Declarations(ctx, in, query, v.Ours)...) })
	}
	slices.SortStableFunc(found, search.Found.Compare)
	out := protocol.WorkspaceSymbols{}
	for _, f := range found[:min(len(found), mostSymbols)] {
		out = append(out, protocol.WorkspaceSymbol{
			Name: f.Name, Kind: symbolKinds[f.Kind], ContainerName: f.Class, Data: targetOf(f.Symbol, f.Path),
			Location: &protocol.LocationURIOnly{URI: c.uriOf(f.Path)},
		})
	}
	if of(c.client.workspace.Symbol).ResolveSupport != nil {
		return out, nil
	}
	for i := range out {
		resolved, err := resolveSymbol(ctx, c, out[i])
		if err != nil {
			return nil, err
		}
		out[i] = resolved
	}
	return out, ctx.Err()
}

func resolveSymbol(ctx context.Context, c *call, s protocol.WorkspaceSymbol) (protocol.WorkspaceSymbol, error) {
	v, t, err := c.resolve(ctx, s.Data)
	if err != nil {
		return s, err
	}
	at, ok := v.Declaration(t.symbol())
	if !ok {
		return s, nil
	}
	l, err := v.places().location(at.Path, at.Span)
	s.Location = &l
	return s, err
}
