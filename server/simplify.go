package server

import (
	"fmt"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/refactor"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	// kindSimplify is that of writing a whole file simpler, which is no fix of what is wrong.
	kindSimplify  protocol.CodeActionKind = protocol.CodeActionKindSource + ".simplify"
	titleSimplify                         = "Simplify the file"
)

// Simplify tells how code is shown that could be simpler.
type Simplify struct {
	Diagnostics bool `json:"diagnostics"`
}

// simpler gives what could be written simpler in a part of the file.
func (p *place) simpler(within ast.Span) ([]refactor.Refactoring, error) {
	seen, err := p.inspectUses()
	if err != nil {
		return nil, err
	}
	return p.Simpler(p.path, seen, within, refactor.Simplify.Rules()), nil
}

// hinted gives what the settings have shown of the code that could be simpler.
func (p *place) hinted() ([]refactor.Refactoring, error) {
	if !p.settings.Simplify.Diagnostics || !p.Ours(p.path) {
		return nil, nil
	}
	return p.simpler(p.Part())
}

// suggested gives the hints on code that could be simpler.
func (p *place) suggested() ([]protocol.Diagnostic, error) {
	hinted, err := p.hinted()
	found := make([]protocol.Diagnostic, 0, len(hinted))
	for _, r := range hinted {
		found = append(found, p.hintOf(r))
	}
	return found, err
}

func (p *place) hintOf(r refactor.Refactoring) protocol.Diagnostic {
	return protocol.Diagnostic{
		Range: p.Range(r.Span), Severity: protocol.DiagnosticSeverityHint, Code: protocol.String(r.Rule.String()), Source: name, Message: protocol.String(r.Title),
	}
}

// hintFixes gives the quick fixes of the hints at a place, if they are asked for, and what they do.
func (p *place) hintFixes(span ast.Span, only []protocol.CodeActionKind) (found []action, at map[refactored]bool, err error) {
	if !wants(only, protocol.CodeActionKindQuickFix) {
		return nil, nil, nil
	}
	hinted, err := p.hinted()
	at = map[refactored]bool{}
	for _, r := range hinted {
		if r.Span.End < span.Start || span.End < r.Span.Start {
			continue
		}
		hint := p.hintOf(r)
		at[refactored{r.Rule, r.Span}] = true
		found = append(found, action{kind: protocol.CodeActionKindQuickFix, title: p.titled(r, span), diagnostic: &hint, todo: changes{edits: r.Edits}})
	}
	return found, at, err
}

// refactored tells refactorings of a file apart.
type refactored struct {
	rule refactor.Rule
	span ast.Span
}

// titled names a refactoring, with its line where a selection may have several.
func (p *place) titled(r refactor.Refactoring, selected ast.Span) string {
	if selected.Start == selected.End {
		return r.Title
	}
	return fmt.Sprintf("%s in line %d", r.Title, p.Position(r.Span.Start).Line+1)
}

// wholeSimpler gives the edits that write all of the file simpler that can be at once.
func (p *place) wholeSimpler() (edits ast.TextEdits, err error) {
	found, err := p.simpler(ast.Span{End: uint32(len(p.Src))})
	for _, r := range refactor.Apart(found) {
		edits = append(edits, r.Edits[p.path]...)
	}
	return edits, err
}
