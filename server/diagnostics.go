package server

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	rulesPage = "https://github.com/stubbedev/phpkit/blob/main/docs/rules.md"
	// partOfWorkspace is how many files are sent in one part of the reports of a workspace.
	partOfWorkspace = 64
)

var severities = [...]protocol.DiagnosticSeverity{
	analyzer.Info: protocol.DiagnosticSeverityInformation, analyzer.Warning: protocol.DiagnosticSeverityWarning, analyzer.Error: protocol.DiagnosticSeverityError,
}

var tags = func() map[analyzer.Code][]protocol.DiagnosticTag {
	of := map[analyzer.Code][]protocol.DiagnosticTag{}
	for _, c := range []analyzer.Code{analyzer.DeprecatedUsage, analyzer.DeprecatedSyntax, analyzer.LaterDeprecated} {
		of[c] = []protocol.DiagnosticTag{protocol.DiagnosticTagDeprecated}
	}
	for _, c := range []analyzer.Code{
		analyzer.UnreachableCode, analyzer.UnusedVariable, analyzer.UnusedParameter, analyzer.UnusedPragma, analyzer.UnusedAssignment,
		analyzer.OverwrittenAssignment, analyzer.UnusedExpression, analyzer.UnusedAssignmentFlow, analyzer.UnreadVariable,
		analyzer.RedundantAssignment, analyzer.UnusedStep, analyzer.UnusedStepFlow, analyzer.UnusedForeachValue, analyzer.UnusedForeachValueFlow,
		analyzer.UnusedForeachKey, analyzer.UnusedForeachKeyFlow, analyzer.UnusedCaughtFlow, analyzer.UnusedArrayItem, analyzer.UnusedArrayItemFlow,
		analyzer.UnusedLabel, analyzer.UselessCast, analyzer.UnusedMethod, analyzer.UnusedClassConstant, analyzer.UnusedConstructor,
		analyzer.UnusedLocalParameter, analyzer.UnusedLocalParameterFlow, analyzer.UnusedConstructorParameter, analyzer.UnusedConstructorParameterFlow,
		analyzer.UnusedClosureUse, analyzer.UnusedClosureUseFlow, analyzer.UnusedClosureParameter, analyzer.UnnecessaryNullsafe,
		analyzer.UnnecessaryVarAnnotation, analyzer.UnnecessaryCoalesce, analyzer.DeadCatch,
	} {
		of[c] = []protocol.DiagnosticTag{protocol.DiagnosticTagUnnecessary}
	}
	return of
}()

func diagnosticOf(text document.Text, issue analyzer.Issue) protocol.Diagnostic {
	return protocol.Diagnostic{
		Range: text.Range(issue.Focus()), Severity: severities[issue.Severity], Code: protocol.String(issue.Code.String()),
		CodeDescription: &protocol.CodeDescription{Href: rulesPage}, Source: name,
		Message: protocol.String(issue.Message()), Tags: tags[issue.Code],
	}
}

// diagnostics gives what is wrong in the file: what PHP does not parse, and else what the analyzer finds.
func (p *place) diagnostics() ([]protocol.Diagnostic, error) {
	if !p.Ours(p.path) {
		return []protocol.Diagnostic{}, nil
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	issues := p.Issues(p.path, seen.Issues())
	if p.cell {
		// The value of the last statement of a cell is what the notebook shows.
		end := p.Part().Start + uint32(len(strings.TrimRight(p.Part().Text(p.Src), "; \t\r\n")))
		issues = slices.DeleteFunc(issues, func(i analyzer.Issue) bool {
			return i.Code == analyzer.UnusedExpression && i.Span.End >= end && p.Has(i.Span)
		})
	}
	found := reported(p.Text, seen.Tree, issues)
	if p.client.relates() {
		at := len(found)
		for _, issue := range slices.Backward(issues) {
			if p.Has(issue.Focus()) {
				at--
				found[at].RelatedInformation = p.related(seen, issue)
			}
		}
	}
	return found, nil
}

// related gives the places of what an issue is about.
func (p *place) related(seen session.Inspection, issue analyzer.Issue) (out []protocol.DiagnosticRelatedInformation) {
	at := p.places()
	for _, one := range p.Related(p.path, seen, issue) {
		if l, err := at.location(one.Path, one.Span); err == nil {
			out = append(out, protocol.DiagnosticRelatedInformation{Location: l, Message: "declared here"})
		}
	}
	return out
}

// reported gives the reports of a file for what PHP does not parse and what the analyzer finds.
func reported(text document.Text, tree *ast.File, issues []analyzer.Issue) []protocol.Diagnostic {
	found := make([]protocol.Diagnostic, 0, len(tree.Errors)+len(tree.Warnings)+len(issues))
	for _, e := range tree.Errors {
		if !text.Has(e.Span) {
			continue
		}
		found = append(found, syntaxError(text, e, protocol.DiagnosticSeverityError))
	}
	for _, e := range tree.Warnings {
		if !text.Has(e.Span) {
			continue
		}
		found = append(found, syntaxError(text, e, protocol.DiagnosticSeverityWarning))
	}
	for _, issue := range issues {
		if text.Has(issue.Focus()) {
			found = append(found, diagnosticOf(text, issue))
		}
	}
	return found
}

func syntaxError(text document.Text, e ast.Error, severity protocol.DiagnosticSeverity) protocol.Diagnostic {
	return protocol.Diagnostic{Range: text.Range(e.Span), Severity: severity, Source: name, Message: protocol.String(e.Message)}
}

func resultID(turn uint64) string { return strconv.FormatUint(turn, 10) }

func diagnose(ctx context.Context, c *call, params protocol.DocumentDiagnosticParams) (protocol.DocumentDiagnosticReport, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	id := resultID(p.project.Turn(p.path))
	if id == params.PreviousResultID {
		return &protocol.RelatedUnchangedDocumentDiagnosticReport{ResultID: id}, nil
	}
	found, err := p.diagnostics()
	if err != nil {
		return nil, err
	}
	return &protocol.RelatedFullDocumentDiagnosticReport{ResultID: id, Items: found}, nil
}

func diagnoseWorkspace(ctx context.Context, c *call, params protocol.WorkspaceDiagnosticParams) (protocol.WorkspaceDiagnosticReport, error) {
	report := protocol.WorkspaceDiagnosticReport{Items: []protocol.WorkspaceDocumentDiagnosticReport{}}
	before := make(map[protocol.DocumentURI]string, len(params.PreviousResultIds))
	for _, id := range params.PreviousResultIds {
		before[id.URI] = id.Value
	}
	show := progress{c.Server, params.WorkDoneToken, params.PartialResultToken}
	show.begin("Analysing the workspace")
	defer show.end()
	send := func(least int) {
		if len(report.Items) >= least && show.part(report) {
			report.Items = []protocol.WorkspaceDocumentDiagnosticReport{}
		}
	}
	for _, project := range c.work.Projects() {
		v, err := c.view(ctx, project)
		if err != nil {
			return report, err
		}
		turns := map[string]string{}
		changed := false
		for _, path := range v.Files() {
			if v.isNotebook(path) {
				continue
			}
			turns[path] = resultID(project.Turn(path))
			changed = changed || before[v.uri(path)] != turns[path]
		}
		if !changed {
			for path, id := range turns {
				report.Items = append(report.Items, &protocol.WorkspaceUnchangedDocumentDiagnosticReport{URI: v.uri(path), Version: v.version(path), ResultID: id})
			}
			continue
		}
		err = v.Check(ctx, func(path, src string, issues []analyzer.Issue) {
			if !v.Ours(path) || v.isNotebook(path) {
				return
			}
			_, tree, err := v.Tree(path)
			if err != nil {
				return
			}
			items := reported(document.NewText(src, c.client.encoding), tree, v.Issues(path, issues))
			report.Items = append(report.Items, &protocol.WorkspaceFullDocumentDiagnosticReport{URI: v.uri(path), Version: v.version(path), ResultID: turns[path], Items: items})
			send(partOfWorkspace)
		})
		if err != nil {
			return report, err
		}
	}
	send(1)
	return report, nil
}

// version gives that of an open document.
func (v *view) version(path string) *int32 {
	if open := v.byPath[path]; len(open) > 0 {
		return &open[0].Version
	}
	return nil
}

func (v *view) isNotebook(path string) bool {
	open := v.byPath[path]
	return len(open) > 0 && open[0].Cell
}

// reporter sends the reports of open documents to a client that does not ask for them.
type reporter struct {
	lock    sync.Mutex
	pending map[*workspace.Project]map[string]bool
}

func (r *reporter) changed(s *Server, p *workspace.Project, files []string) {
	if s.client.pulls() || len(files) == 0 {
		return
	}
	r.lock.Lock()
	defer r.lock.Unlock()
	waiting, running := r.pending[p]
	if waiting == nil {
		waiting = map[string]bool{}
	}
	for _, path := range files {
		waiting[path] = true
	}
	if r.pending == nil {
		r.pending = map[*workspace.Project]map[string]bool{}
	}
	r.pending[p] = waiting
	if !running {
		s.aside(func(ctx context.Context) { r.run(ctx, s, p) })
	}
}

// run takes what is waiting before it looks at the project, so that a change after that is waiting again.
func (r *reporter) run(ctx context.Context, s *Server, p *workspace.Project) {
	for {
		r.lock.Lock()
		waiting := r.pending[p]
		if len(waiting) == 0 {
			delete(r.pending, p)
			r.lock.Unlock()
			return
		}
		r.pending[p] = map[string]bool{}
		r.lock.Unlock()
		v, err := s.call().view(ctx, p)
		if err != nil {
			continue
		}
		for _, path := range slices.Sorted(maps.Keys(v.byPath)) {
			for _, d := range v.byPath[path] {
				if waiting[path] || waiting[d.Path] {
					r.publish(s, v, d, path)
				}
			}
		}
	}
}

func (r *reporter) publish(s *Server, v *view, d *document.Document, path string) {
	at, err := v.of(d, path)
	var found []protocol.Diagnostic
	if err == nil {
		found, err = at.diagnostics()
	}
	if err != nil {
		if coded(err) == nil || v.stable() == nil {
			s.log(protocol.MessageTypeError, fmt.Sprintf("%s: %v", path, err))
		}
		return
	}
	notify(s, protocol.PublishDiagnosticsNotification, protocol.PublishDiagnosticsParams{URI: d.URI, Version: d.Version, Diagnostics: found})
}

// clear takes the reports of a document away that is closed.
func (r *reporter) clear(s *Server, uri protocol.DocumentURI) {
	if !s.client.pulls() {
		notify(s, protocol.PublishDiagnosticsNotification, protocol.PublishDiagnosticsParams{URI: uri, Diagnostics: []protocol.Diagnostic{}})
	}
}
