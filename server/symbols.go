package server

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/token"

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
	return parser.Inspect(d.Src, token.Latest, func(tree *ast.File) { use(d.Text, tree) })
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
		add(&found, name, "", classKinds[k.Kind()], k.Span(), k.NameSpan())
		children := protocol.DocumentSymbols{}
		for m := range k.Members() {
			kind, detail, written := memberSymbols[m.Kind()], m.Type(), m.Name()
			switch {
			case m.Kind() == symbols.Property:
				written = "$" + written
			case strings.EqualFold(written, "__construct"):
				kind = protocol.SymbolKindConstructor
			}
			add(&children, written, detail, kind, m.Span(), m.NameSpan())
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

var memberSymbols = map[symbols.MemberKind]protocol.SymbolKind{
	symbols.Method: protocol.SymbolKindMethod, symbols.Property: protocol.SymbolKindProperty,
	symbols.Constant: protocol.SymbolKindConstant, symbols.Case: protocol.SymbolKindEnumMember,
}

// rank tells how well a name fits what is looked for: less is better, and negative is not at all.
func rank(name, query string) int {
	short := lexer.LastSegment(name)
	lower, query := strings.ToLower(short), strings.ToLower(query)
	switch {
	case query == "" || lower == query:
		return 0
	case strings.HasPrefix(lower, query):
		return 1
	case strings.Contains(lower, query):
		return 2
	case strings.Contains(strings.ToLower(name), query):
		return 3
	}
	at := 0
	for i := range len(lower) {
		if at < len(query) && lower[i] == query[at] {
			at++
		}
	}
	if at == len(query) {
		return 4
	}
	return -1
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

type ranked struct {
	rank   int
	symbol session.Symbol
	kind   protocol.SymbolKind
	path   string
}

func searchSymbols(ctx context.Context, c *call, params protocol.WorkspaceSymbolParams) (protocol.WorkspaceSymbolResult, error) {
	var found []ranked
	for _, project := range c.work.Projects() {
		v, err := c.view(ctx, project)
		if err != nil {
			return nil, err
		}
		v.Read(func(in session.Declarations) { found = append(found, v.fitting(ctx, in, params.Query)...) })
	}
	slices.SortStableFunc(found, func(x, y ranked) int {
		return cmp.Or(cmp.Compare(x.rank, y.rank), cmp.Compare(len(x.symbol.Name), len(y.symbol.Name)), cmp.Compare(x.symbol.Name, y.symbol.Name), cmp.Compare(x.symbol.Class, y.symbol.Class), cmp.Compare(x.path, y.path))
	})
	out := protocol.WorkspaceSymbols{}
	for _, f := range found[:min(len(found), mostSymbols)] {
		out = append(out, protocol.WorkspaceSymbol{
			Name: f.symbol.Name, Kind: f.kind, ContainerName: f.symbol.Class, Data: targetOf(f.symbol, f.path),
			Location: &protocol.LocationURIOnly{URI: c.uriOf(f.path)},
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

// fitting gives the names of a project that fit a query: of its dependencies those that stand by themselves.
func (v *view) fitting(ctx context.Context, in session.Declarations, query string) (found []ranked) {
	add := func(path string, of session.Symbol, kind protocol.SymbolKind) {
		if r := rank(of.Name, query); r >= 0 {
			found = append(found, ranked{r, of, kind, path})
		}
	}
	for file := range in.Files() {
		path := file.Path()
		if ctx.Err() != nil || (session.Location{Path: path}).Builtin() {
			continue
		}
		ours := v.Ours(path)
		for k := range file.Classes() {
			if _, _, anonymous := codex.ParseAnonymousClassName(k.Name()); anonymous {
				continue
			}
			add(path, session.Symbol{Kind: session.SymbolClass, Name: k.Name()}, classKinds[k.Kind()])
			if !ours || query == "" {
				continue
			}
			for m := range k.Members(codex.Unnoted{}) {
				add(path, memberSymbol(k.Name(), m.Kind(), m.Name()), memberSymbols[m.Kind()])
			}
		}
		for f := range file.Functions() {
			add(path, session.Symbol{Kind: session.SymbolFunction, Name: f.Name()}, protocol.SymbolKindFunction)
		}
		for c := range file.Constants() {
			add(path, session.Symbol{Kind: session.SymbolConstant, Name: c.Name()}, protocol.SymbolKindConstant)
		}
	}
	return found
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
