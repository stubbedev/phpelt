package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

// namesAt gives the names that are used or given at a position.
func (p *place) namesAt(at protocol.Position) (found []session.NameKey, err error) {
	offset := p.Offset(at)
	use, ok, err := p.NameAt(p.path, offset)
	if err != nil {
		return nil, err
	}
	if ok {
		return []session.NameKey{use.NameKey}, nil
	}
	if !p.Ours(p.path) {
		return nil, nil
	}
	given, err := p.NamesGivenAt(p.path, offset)
	for _, name := range given {
		found = append(found, name.NameKey)
	}
	return found, err
}

// given gives where names are given.
func (v *view) given(names []session.NameKey) (protocol.Locations, error) {
	at, out := v.places(), protocol.Locations{}
	for _, name := range names {
		all, err := v.Names(name.Kind)
		if err != nil {
			return nil, err
		}
		for _, one := range all {
			if one.NameKey != name {
				continue
			}
			l, err := at.location(one.Path, one.Span)
			if err != nil {
				return nil, err
			}
			out = append(out, l)
		}
	}
	return out, nil
}

// using gives where names are used, and first where they are given if declared is set.
func (v *view) using(ctx context.Context, declared bool, names []session.NameKey) (out protocol.Locations, err error) {
	if declared {
		if out, err = v.given(names); err != nil {
			return nil, err
		}
	}
	at := v.places()
	for _, name := range names {
		found, err := v.NameUses(ctx, name)
		if err != nil {
			return nil, err
		}
		for _, use := range found {
			l, err := at.location(use.Path, use.Span)
			if err != nil {
				return nil, err
			}
			out = append(out, l)
		}
	}
	return out, v.stable()
}

// told describes a name for a hover: its kind, and the files that give it.
func (v *view) told(name session.NameKey) (string, error) {
	all, err := v.Names(name.Kind)
	if err != nil {
		return "", err
	}
	var files []string
	for _, one := range all {
		if one.NameKey == name {
			files = append(files, fmt.Sprintf("[%s](%s)", filepath.Base(one.Path), v.uri(one.Path)))
		}
	}
	text := fmt.Sprintf("%s `%s`", name.Kind, name.Text)
	if len(files) > 0 {
		text += " in " + strings.Join(files, ", ")
	}
	return text, nil
}

// names offers the names of the kind that the string at the cursor is taken for.
func (c *completer) names() (bool, error) {
	use, ok, err := c.NameAt(c.path, c.offset)
	if err != nil || !ok {
		return false, err
	}
	all, err := c.NamesFor(c.path, use)
	if err != nil {
		return false, err
	}
	c.replaced = c.Range(ast.Span{Start: use.Span.Start, End: c.offset})
	last := session.Name{}
	for _, name := range all {
		if name.Text == last.Text || !strings.HasPrefix(name.Text, use.Written) {
			continue
		}
		if len(c.items) == mostCompletions {
			c.more = true
			break
		}
		c.add(protocol.CompletionItem{Label: name.Text, Kind: protocol.CompletionItemKindReference, Detail: use.Kind.String(), FilterText: name.Text}, name.Text)
		last = name
	}
	return true, nil
}
