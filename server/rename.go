package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

var errNotOurs = errors.New("not declared in this project")

// named gives the symbols at a position that can have another name, and where they are named there.
func (p *place) named(at protocol.Position) ([]session.Symbol, session.Reference, error) {
	var none session.Reference
	found, err := p.symbolsAt(at)
	if err != nil || len(found) == 0 {
		return nil, none, err
	}
	for _, of := range found {
		declared, ok := p.Declaration(of)
		if !ok || declared.Builtin() || !p.Ours(declared.Path) {
			return nil, none, fmt.Errorf("%s: %w", of.Name, errNotOurs)
		}
	}
	uses, err := p.ReferencesIn(p.path, found...)
	if err != nil {
		return nil, none, err
	}
	offset := p.Offset(at)
	for _, r := range uses {
		if r.Kind != session.ReferenceMayName && r.Span.Start <= offset && offset <= r.Span.End {
			return found, r, nil
		}
	}
	return nil, none, nil
}

// partAt gives the macro or block of a template that is named at a position.
func (p *place) partAt(at protocol.Position) (session.NameUse, bool, error) {
	offset := p.Offset(at)
	use, ok, err := p.NameAt(p.path, offset)
	if ok || err != nil {
		return use, ok && use.Kind.Within(), err
	}
	given, err := p.NamesGivenAt(p.path, offset)
	for _, name := range given {
		if name.Kind.Within() {
			return session.NameUse{NameKey: name.NameKey, Span: name.Span}, true, err
		}
	}
	return use, false, err
}

func prepareRename(ctx context.Context, c *call, params protocol.PrepareRenameParams) (protocol.PrepareRenameResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	of, at, err := p.named(params.Position)
	if err != nil {
		return nil, err
	}
	if len(of) == 0 {
		within, ok, err := p.partAt(params.Position)
		if err != nil || !ok {
			return nil, err
		}
		return &protocol.PrepareRenamePlaceholder{Range: p.Range(within.Span), Placeholder: within.Span.Text(p.Src)}, nil
	}
	name := lexer.LastSegment(of[0].Name)
	if at.Prefix != "" {
		name = at.Span.Text(p.Src)
	}
	return &protocol.PrepareRenamePlaceholder{Range: p.Range(at.Span), Placeholder: name}, nil
}

func rename(ctx context.Context, c *call, params protocol.RenameParams) (*protocol.WorkspaceEdit, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	of, at, err := p.named(params.Position)
	if err != nil {
		return nil, err
	}
	from, begin := "", at.Span.Start
	if len(of) > 0 {
		from = of[0].Name
	} else {
		within, ok, err := p.partAt(params.Position)
		if err != nil || !ok {
			return nil, err
		}
		from, begin = within.Text, within.Span.Start
	}
	show := progress{c.Server, params.WorkDoneToken, nil}
	show.begin("Renaming " + from)
	defer show.end()
	found, err := p.RenameAt(ctx, session.SearchNaming, p.path, begin, strings.TrimPrefix(params.NewName, "$"))
	if err != nil {
		return nil, err
	}
	return p.renamed(found)
}

// renamed writes what a renaming does, and tells of the places that somebody has to look at.
func (v *view) renamed(found session.Renaming) (*protocol.WorkspaceEdit, error) {
	out, complete, err := v.edit(changes{edits: found.Edits, moves: found.Moves})
	if err != nil {
		return nil, err
	}
	if err := v.stable(); err != nil {
		return nil, err
	}
	if !complete {
		for from, to := range found.Moves {
			v.show(protocol.MessageTypeWarning, fmt.Sprintf("The autoloader looks for the class in another file now: move %s to %s", from, to))
		}
	}
	if len(found.Unsure) > 0 {
		at := v.places()
		for _, r := range found.Unsure {
			if l, err := at.location(r.Path, r.Span); err == nil {
				v.log(protocol.MessageTypeWarning, fmt.Sprintf("may name it too: %s:%d:%d", l.URI, l.Range.Start.Line+1, l.Range.Start.Character+1))
			}
		}
		v.show(protocol.MessageTypeWarning, fmt.Sprintf("%d places may name it too and were left as they are. The log lists them.", len(found.Unsure)))
	}
	return out, nil
}
