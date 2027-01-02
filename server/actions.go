package server

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/fixes"
	"github.com/stubbedev/phpkit/refactor"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const (
	propertyEdit  = "edit"
	titleBaseline = "Add to the baseline"
	titleAs       = " as "
)

// action is one that is offered, with what it does.
type action struct {
	kind  protocol.CodeActionKind
	title string
	// diagnostic is what goes away by it, if it is for one.
	diagnostic *protocol.Diagnostic
	preferred  bool
	todo       changes
}

// offeredAction is what a client keeps of an action until somebody chooses it.
type offeredAction struct {
	URI   protocol.DocumentURI    `json:"uri"`
	Range protocol.Range          `json:"range"`
	Kind  protocol.CodeActionKind `json:"kind"`
	Title string                  `json:"title"`
	// Nth counts those before it that have the same kind and title.
	Nth int `json:"nth,omitempty"`
}

// wants tells whether a client asks for a kind, which it does for all below one that it names.
func wants(only []protocol.CodeActionKind, kind protocol.CodeActionKind) bool {
	return len(only) == 0 || slices.ContainsFunc(only, func(o protocol.CodeActionKind) bool {
		return o == protocol.CodeActionKindEmpty || o == kind || strings.HasPrefix(string(kind), string(o)+".")
	})
}

var refactorings = map[refactor.Kind]protocol.CodeActionKind{
	refactor.Extract:  protocol.CodeActionKindRefactorExtract,
	refactor.Inline:   protocol.CodeActionKindRefactorInline,
	refactor.MoveCode: protocol.CodeActionKindRefactorMove,
	refactor.Rewrite:  protocol.CodeActionKindRefactorRewrite,
}

// refactors tells of a kind below that of all refactorings.
func refactors(kind protocol.CodeActionKind) bool {
	return wants([]protocol.CodeActionKind{protocol.CodeActionKindRefactor}, kind)
}

// actions gives what can be done at a place. Writing the whole file simpler is only offered to who asks for actions of
// its kind, as it looks at all of the file.
func (p *place) actions(span ast.Span, only []protocol.CodeActionKind) (found []action, err error) {
	if !p.Ours(p.path) {
		return nil, nil
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	if wants(only, protocol.CodeActionKindQuickFix) {
		if found, err = p.quickFixes(seen, span); err != nil {
			return nil, err
		}
	}
	hints, hinted, err := p.hintFixes(span, only)
	if err != nil {
		return nil, err
	}
	found = append(found, hints...)
	if kind := p.wholeKind(protocol.CodeActionKindSourceOrganizeImports); wants(only, kind) {
		edits, err := p.organized()
		if err != nil {
			return nil, err
		}
		found = p.whole(found, kind, "Organize imports", edits)
	}
	if kind := p.wholeKind(protocol.CodeActionKindSourceFixAll); wants(only, kind) {
		known := func(issue analyzer.Issue) bool { return len(p.Issues(p.path, []analyzer.Issue{issue})) > 0 }
		found = p.whole(found, kind, "Fix all that has one safe fix", fixes.All(p.Session, p.path, seen, known))
	}
	if kind := p.wholeKind(kindSimplify); len(only) > 0 && wants(only, kind) {
		edits, err := p.wholeSimpler()
		if err != nil {
			return nil, err
		}
		found = p.whole(found, kind, titleSimplify, edits)
	}
	if !wants(only, protocol.CodeActionKindRefactor) && !slices.ContainsFunc(only, refactors) {
		return found, nil
	}
	for _, r := range refactor.At(p.Session, p.path, seen, span) {
		if kind := refactorings[r.Kind]; wants(only, kind) && !hinted[refactored{r.Rule, r.Span}] {
			found = append(found, action{kind: kind, title: r.Title, todo: changes{edits: r.Edits, files: r.Files}})
		}
	}
	if span.Start == span.End || !wants(only, protocol.CodeActionKindRefactorRewrite) {
		return found, nil
	}
	simpler, err := p.simpler(span)
	for _, r := range simpler {
		if !hinted[refactored{r.Rule, r.Span}] {
			found = append(found, action{kind: protocol.CodeActionKindRefactorRewrite, title: p.titled(r, span), todo: changes{edits: r.Edits}})
		}
	}
	return found, err
}

// wholeKind gives the kind of an action for the whole file, which in a cell is all of the notebook.
func (p *place) wholeKind(kind protocol.CodeActionKind) protocol.CodeActionKind {
	if p.cell {
		return protocol.CodeActionKindNotebook + "." + kind
	}
	return kind
}

// whole adds an action for the whole file if it has something to do.
func (p *place) whole(found []action, kind protocol.CodeActionKind, title string, edits ast.TextEdits) []action {
	if len(edits) == 0 {
		return found
	}
	return append(found, action{kind: kind, title: title, todo: changes{edits: map[string]ast.TextEdits{p.path: edits}}})
}

// organized gives the edits that sort the use statements and leave out the unused, of which there
// are none in code that PHP does not parse.
func (p *place) organized() (ast.TextEdits, error) {
	seen, err := p.inspect()
	if err != nil || !seen.Tree.Clean() {
		return nil, err
	}
	return refactor.OrganizeImports(p.path, seen)
}

func (p *place) quickFixes(seen session.Inspection, span ast.Span) (found []action, err error) {
	for _, issue := range p.Issues(p.path, seen.Issues()) {
		if at := issue.Focus(); at.End < span.Start || span.End < at.Start {
			continue
		}
		wrong := diagnosticOf(p.Text, issue)
		fixed := fixes.For(p.Session, p.path, seen, issue)
		for _, fix := range fixed {
			found = append(found, action{
				kind: protocol.CodeActionKindQuickFix, title: fix.Title, diagnostic: &wrong, preferred: len(fixed) == 1 && !fix.Unfinished && !fix.Choice,
				todo: changes{edits: map[string]ast.TextEdits{fix.Path: fix.Edits}},
			})
		}
		if fix, ok := fixes.Suppress(seen, issue); ok {
			found = append(found, action{
				kind: protocol.CodeActionKindQuickFix, title: fix.Title, diagnostic: &wrong,
				todo: changes{edits: map[string]ast.TextEdits{p.path: fix.Edits}},
			})
		}
		known, err := p.accept(issue, &wrong)
		if err != nil {
			return nil, err
		}
		found = append(found, known...)
	}
	return found, nil
}

// accept offers to put an issue in the baseline of the project, under each name that it may have
// there. The baseline is read from its file, so one that is being edited is left alone.
func (p *place) accept(issue analyzer.Issue, wrong *protocol.Diagnostic) (found []action, err error) {
	file, known, err := p.Settings.Accept(p.host.FS, p.path, issue.Code)
	if err != nil || len(known) == 0 {
		return nil, err
	}
	for _, d := range p.documents {
		if d.Path == file {
			return nil, nil
		}
	}
	for _, one := range known {
		title := titleBaseline
		if len(known) > 1 {
			title += titleAs + one.Name
		}
		found = append(found, action{
			kind: protocol.CodeActionKindQuickFix, title: title, diagnostic: wrong,
			todo: changes{edits: map[string]ast.TextEdits{file: {one.Edit}}},
		})
	}
	return found, nil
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
	before := map[offeredAction]int{}
	for _, a := range found {
		offered := offeredAction{URI: p.uri, Range: params.Range, Kind: a.kind, Title: a.title}
		nth := before[offered]
		before[offered]++
		offered.Nth = nth
		item := &protocol.CodeAction{Title: a.title, Kind: a.kind, IsPreferred: a.preferred}
		if a.diagnostic != nil {
			item.Diagnostics = []protocol.Diagnostic{*a.diagnostic}
		}
		if later {
			if item.Data, err = protocol.Marshal(offered); err != nil {
				return nil, err
			}
		} else {
			edit, complete, err := p.edit(a.todo)
			if errors.Is(err, document.ErrOutside) {
				// It would write across the cells of a notebook.
				continue
			}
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
	found = slices.DeleteFunc(found, func(a action) bool { return a.kind != offered.Kind || a.title != offered.Title })
	if offered.Nth >= len(found) {
		return item, errModified
	}
	item.Edit, _, err = p.edit(found[offered.Nth].todo)
	return item, err
}

// completeInline offers what the code may go on with at the cursor.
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
	for _, text := range fixes.Continuing(p.Session, p.path, seen, p.Offset(params.Position)) {
		out.Items = append(out.Items, protocol.InlineCompletionItem{InsertText: protocol.String(text), Range: &protocol.Range{Start: params.Position, End: params.Position}})
	}
	return out, nil
}
