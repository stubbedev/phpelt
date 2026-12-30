package server

import (
	"context"
	"encoding/json/v2"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/links"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// included is what a link to a file carries until somebody follows it.
type included struct {
	URI protocol.DocumentURI `json:"uri"`
	At  protocol.Position    `json:"at"`
}

func findLinks(_ context.Context, c *call, params protocol.DocumentLinkParams) ([]protocol.DocumentLink, error) {
	found := []protocol.DocumentLink{}
	uri := params.TextDocument.URI
	err := c.parse(uri, func(text document.Text, tree *ast.File) {
		for _, link := range links.Of(tree, text.Src) {
			one := protocol.DocumentLink{Range: text.Range(link.Span)}
			if link.Include.IsNil() {
				one.Target = protocol.URI(link.Span.Text(text.Src))
			} else if raw, err := protocol.Marshal(included{uri, one.Range.Start}); err == nil {
				one.Data = raw
			}
			found = append(found, one)
		}
	})
	return found, err
}

// resolveLink finds the file that is included, by all that is known of the path.
func resolveLink(ctx context.Context, c *call, link protocol.DocumentLink) (protocol.DocumentLink, error) {
	if len(link.Data) == 0 {
		return link, nil
	}
	var data included
	if err := protocol.Unmarshal(link.Data, &data); err != nil {
		return link, err
	}
	p, err := c.at(ctx, data.URI)
	if err != nil {
		return link, err
	}
	seen, err := p.InspectUses(p.path)
	if err != nil {
		return link, err
	}
	offset := p.Offset(data.At)
	for _, to := range links.Of(seen.Tree, seen.Src) {
		if to.Include.IsNil() || to.Span.Start != offset {
			continue
		}
		if path, ok := seen.Included(p.path, to.Include); ok {
			link.Target = protocol.URI(p.view.uri(path))
		}
	}
	return link, nil
}

const (
	schemeComposer = "composer"
	schemePHP      = "php"
)

// monikers names a symbol so that an index of another repository finds it.
func monikers(ctx context.Context, c *call, params protocol.MonikerParams) ([]protocol.Moniker, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.symbolsAt(params.Position)
	if err != nil {
		return nil, err
	}
	out := []protocol.Moniker{}
	for _, of := range found {
		at, ok := p.Declaration(of)
		if !ok {
			continue
		}
		m := protocol.Moniker{Scheme: schemePHP, Identifier: identifier(of), Unique: protocol.UniquenessLevelScheme, Kind: protocol.MonikerKindImport}
		switch {
		case of.Kind == session.SymbolVariable:
			m.Unique, m.Kind = protocol.UniquenessLevelDocument, protocol.MonikerKindLocal
		case at.Builtin():
		default:
			m.Scheme = schemeComposer
			name, err := p.packageOf(at.Path)
			if err != nil {
				return nil, err
			}
			m.Identifier = name + ":" + m.Identifier
			if p.Ours(at.Path) {
				m.Kind = protocol.MonikerKindExport
			}
			if name == "" {
				m.Unique = protocol.UniquenessLevelProject
			}
		}
		out = append(out, m)
	}
	return out, nil
}

func identifier(of session.Symbol) string {
	switch of.Kind {
	case session.SymbolMethod:
		return of.Class + "::" + of.Name + "()"
	case session.SymbolProperty:
		return of.Class + "::$" + of.Name
	case session.SymbolClassConstant:
		return of.Class + "::" + of.Name
	case session.SymbolFunction:
		return of.Name + "()"
	case session.SymbolVariable:
		return "$" + of.Name
	case session.SymbolClass, session.SymbolConstant:
	}
	return of.Name
}

// packageOf gives the Composer package that a file is of.
func (v *view) packageOf(path string) (string, error) {
	fsys := v.host.FS
	if v.Ours(path) {
		src, err := hostfs.ReadString(fsys, v.Autoload.Layout().Manifest)
		if err != nil {
			return "", nil
		}
		var manifest struct {
			Name string `json:"name"`
		}
		return manifest.Name, json.Unmarshal([]byte(src), &manifest)
	}
	packages, err := composer.Installed(fsys, v.Autoload.VendorDir())
	if err != nil {
		return "", err
	}
	for _, p := range packages {
		if _, inside := hostfs.Within(v.Autoload.Physical(p.Dir), path); inside {
			return p.Name, nil
		}
	}
	return "", nil
}
