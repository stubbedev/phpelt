package server

import (
	"context"
	"errors"
	"regexp"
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

// actions gives what can be done at a place.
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
	if !wants(only, protocol.CodeActionKindRefactor) && !slices.ContainsFunc(only, refactors) {
		return found, nil
	}
	for _, r := range refactor.At(p.Session, p.path, seen, span) {
		if kind := refactorings[r.Kind]; wants(only, kind) {
			found = append(found, action{kind: kind, title: r.Title, todo: changes{edits: r.Edits, files: r.Files}})
		}
	}
	return found, nil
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
		fixed := fixes.For(p.Session, p.path, seen, issue)
		for _, fix := range fixed {
			found = append(found, action{
				kind: protocol.CodeActionKindQuickFix, title: fix.Title, issue: &issue, preferred: len(fixed) == 1 && !fix.Unfinished,
				todo: changes{edits: map[string]ast.TextEdits{fix.Path: fix.Edits}},
			})
		}
		if fix, ok := fixes.Suppress(seen, issue); ok {
			found = append(found, action{
				kind: protocol.CodeActionKindQuickFix, title: fix.Title, issue: &issue,
				todo: changes{edits: map[string]ast.TextEdits{p.path: fix.Edits}},
			})
		}
		known, err := p.accept(issue)
		if err != nil {
			return nil, err
		}
		found = append(found, known...)
	}
	return found, nil
}

// accept offers to put an issue in the baseline of the project, under each name that it may have
// there. The baseline is read from its file, so one that is being edited is left alone.
func (p *place) accept(issue analyzer.Issue) (found []action, err error) {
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
			kind: protocol.CodeActionKindQuickFix, title: title, issue: &issue,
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
			if text, ok := continues(p.Src, offset, fix.Edits); ok && fix.Path == p.path {
				out.Items = append(out.Items, protocol.InlineCompletionItem{InsertText: protocol.String(text), Range: &protocol.Range{Start: params.Position, End: params.Position}})
			}
		}
	}
	if text, ok := p.overriding(seen, offset); ok {
		out.Items = append(out.Items, protocol.InlineCompletionItem{InsertText: protocol.String(text), Range: &protocol.Range{Start: params.Position, End: params.Position}})
	}
	return out, nil
}

// methodBegun is a declaration of a method up to its name, on a line of its own.
var methodBegun = regexp.MustCompile(`(?m)^([ \t]*)((?:(?:public|protected|static|final)[ \t]+)*function[ \t]+&?(\w+)\(?)\z`)

// overriding goes on writing the method that is begun at an offset as one that the class inherits.
func (p *place) overriding(seen session.Inspection, offset uint32) (string, bool) {
	begun := methodBegun.FindStringSubmatch(p.Src[:offset])
	if line, _, _ := strings.Cut(p.Src[offset:], "\n"); begun == nil || strings.Trim(line, ") \t\r") != "" {
		return "", false
	}
	text, ok := fixes.Overriding(p.Session, seen, offset, begun[3])
	if !ok {
		return "", false
	}
	text = strings.ReplaceAll(text, "\n", "\n"+begun[1])
	return strings.CutPrefix(text[strings.Index(text, "function"):], begun[2][strings.Index(begun[2], "function"):])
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
