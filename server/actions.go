package server

import (
	"context"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/fixes"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpls/protocol"
)

const propertyEdit = "edit"

// action is one that is offered, with what it does.
type action struct {
	kind  protocol.CodeActionKind
	title string
	// issue is what goes away by it, if it is for one.
	issue     *analyzer.Issue
	preferred bool
	todo      changes
}

// offeredAction is what a client keeps of an action until somebody chooses it.
type offeredAction struct {
	URI   protocol.DocumentURI    `json:"uri"`
	Range protocol.Range          `json:"range"`
	Kind  protocol.CodeActionKind `json:"kind"`
	Title string                  `json:"title"`
}

// wants tells whether a client asks for a kind, which it does for all below one that it names.
func wants(only []protocol.CodeActionKind, kind protocol.CodeActionKind) bool {
	return len(only) == 0 || slices.ContainsFunc(only, func(o protocol.CodeActionKind) bool {
		return o == protocol.CodeActionKindEmpty || o == kind || strings.HasPrefix(string(kind), string(o)+".")
	})
}

// actions gives what can be done at a place.
func (p *place) actions(span ast.Span, only []protocol.CodeActionKind) ([]action, error) {
	if !p.Ours(p.path) {
		return nil, nil
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	var found []action
	if wants(only, protocol.CodeActionKindQuickFix) {
		found = p.quickFixes(seen, span)
	}
	return found, nil
}

func (p *place) quickFixes(seen session.Inspection, span ast.Span) (found []action) {
	for _, issue := range p.Issues(p.path, seen.Issues()) {
		if at := issue.Focus(); at.End < span.Start || span.End < at.Start {
			continue
		}
		fixed := fixes.For(p.Session, p.path, seen, issue)
		for _, fix := range fixed {
			found = append(found, action{
				kind: protocol.CodeActionKindQuickFix, title: fix.Title, issue: &issue, preferred: len(fixed) == 1,
				todo: changes{edits: map[string]ast.TextEdits{p.path: fix.Edits}},
			})
		}
	}
	return found
}

func codeActions(ctx context.Context, c *call, params protocol.CodeActionParams) ([]protocol.CodeActionResultItem, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.actions(p.Span(params.Range), params.Context.Only)
	if err != nil {
		return nil, err
	}
	can := of(c.client.textDocument.CodeAction)
	later := can.DataSupport && slices.Contains(of(can.ResolveSupport).Properties, propertyEdit)
	out := make([]protocol.CodeActionResultItem, 0, len(found))
	for _, a := range found {
		item := &protocol.CodeAction{Title: a.title, Kind: a.kind, IsPreferred: a.preferred}
		if a.issue != nil {
			item.Diagnostics = []protocol.Diagnostic{diagnosticOf(p.Text, *a.issue)}
		}
		if later {
			if item.Data, err = protocol.Marshal(offeredAction{p.uri, params.Range, a.kind, a.title}); err != nil {
				return nil, err
			}
		} else {
			edit, complete, err := p.edit(a.todo)
			if err != nil {
				return nil, err
			}
			if !complete {
				continue
			}
			item.Edit = edit
		}
		out = append(out, item)
	}
	return out, p.stable()
}

func resolveAction(ctx context.Context, c *call, item protocol.CodeAction) (protocol.CodeAction, error) {
	if item.Edit != nil || len(item.Data) == 0 {
		return item, nil
	}
	var offered offeredAction
	if err := protocol.Unmarshal(item.Data, &offered); err != nil {
		return item, err
	}
	p, err := c.at(ctx, offered.URI)
	if err != nil {
		return item, err
	}
	found, err := p.actions(p.Span(offered.Range), []protocol.CodeActionKind{offered.Kind})
	if err != nil {
		return item, err
	}
	at := slices.IndexFunc(found, func(a action) bool { return a.kind == offered.Kind && a.title == offered.Title })
	if at < 0 {
		return item, errModified
	}
	item.Edit, _, err = p.edit(found[at].todo)
	return item, err
}

// completeInline offers what the fixes of an issue would write at the cursor.
func completeInline(ctx context.Context, c *call, params protocol.InlineCompletionParams) (protocol.InlineCompletionResult, error) {
	out := &protocol.InlineCompletionList{Items: []protocol.InlineCompletionItem{}}
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	if !p.Ours(p.path) {
		return out, nil
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	offset := p.Offset(params.Position)
	for _, issue := range seen.Issues() {
		for _, fix := range fixes.For(p.Session, p.path, seen, issue) {
			if text, ok := continues(p.Src, offset, fix.Edits); ok {
				out.Items = append(out.Items, protocol.InlineCompletionItem{InsertText: protocol.String(text), Range: &protocol.Range{Start: params.Position, End: params.Position}})
			}
		}
	}
	return out, nil
}

// continues gives what is to be written at an offset for an edit that only adds something there,
// when nothing but blanks is between the two.
func continues(src string, offset uint32, edits ast.TextEdits) (string, bool) {
	if len(edits) != 1 {
		return "", false
	}
	e := edits[0]
	if e.Span.Start > offset || offset > e.Span.End || strings.TrimSpace(e.Span.Text(src)) != "" {
		return "", false
	}
	before, after := src[e.Span.Start:offset], src[offset:e.Span.End]
	text, ok := strings.CutPrefix(e.Text, before)
	if !ok {
		// The cursor stands on a line that is begun, whose blanks take the place of those of the text.
		text = strings.TrimLeft(e.Text, " \t\r\n")
	}
	return strings.TrimSuffix(text, after), strings.TrimSpace(text) != ""
}
