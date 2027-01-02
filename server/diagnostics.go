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
	"github.com/stubbedev/phpkit/refactor"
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

func tagsOf(code analyzer.Code) (tags []protocol.DiagnosticTag) {
	if code.Deprecation() {
		tags = append(tags, protocol.DiagnosticTagDeprecated)
	}
	if code.Unnecessary() {
		tags = append(tags, protocol.DiagnosticTagUnnecessary)
	}
	return tags
}

func diagnosticOf(text document.Text, issue analyzer.Issue) protocol.Diagnostic {
	return protocol.Diagnostic{
		Range: text.Range(issue.Focus()), Severity: severities[issue.Severity], Code: protocol.String(issue.Code.String()),
		CodeDescription: &protocol.CodeDescription{Href: rulesPage}, Source: name,
		Message: protocol.String(issue.Message()), Tags: tagsOf(issue.Code),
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

// findings gives all that is reported of the file: what is wrong in it, and the hints.
func (p *place) findings() ([]protocol.Diagnostic, error) {
	found, err := p.diagnostics()
	if err != nil {
		return nil, err
	}
	hints, err := p.shownHints()
	return append(found, hints...), err
}

// shownHints gives what the settings have shown of an open file: what no test did, and what could be simpler.
func (p *place) shownHints() ([]protocol.Diagnostic, error) {
	untested, err := p.untested()
	if err != nil {
		return nil, err
	}
	suggested, err := p.suggested()
	return append(untested, suggested...), err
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

// resultID numbers what is told of a file. That of an open one changes with the report of the tests and the hints on simpler code as well.
func (v *view) resultID(path string) string {
	id := resultID(v.project.Turn(path))
	if len(v.byPath[path]) > 0 {
		_, turn := v.covers.last(v.project)
		id += "-" + resultID(turn)
		if v.settings.Simplify.Diagnostics {
			id += "-" + refactor.Simplify.String()
		}
	}
	return id
}

func diagnose(ctx context.Context, c *call, params protocol.DocumentDiagnosticParams) (protocol.DocumentDiagnosticReport, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	id := p.resultID(p.path)
	if id == params.PreviousResultID {
		return &protocol.RelatedUnchangedDocumentDiagnosticReport{ResultID: id}, nil
	}
	found, err := p.findings()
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
		var again []string
		for _, path := range v.Files() {
			if v.isNotebook(path) || !v.Ours(path) {
				continue
			}
			id := v.resultID(path)
			if before[v.uri(path)] == id {
				report.Items = append(report.Items, &protocol.WorkspaceUnchangedDocumentDiagnosticReport{URI: v.uri(path), Version: v.version(path), ResultID: id})
				continue
			}
			turns[path], again = id, append(again, path)
		}
		open := map[string]*protocol.WorkspaceFullDocumentDiagnosticReport{}
		err = session.CheckFiles(ctx, v.Session, again, func(path, src string, issues []analyzer.Issue) *protocol.WorkspaceFullDocumentDiagnosticReport {
			_, tree, err := v.Tree(path)
			if err != nil {
				return nil
			}
			items := reported(document.NewText(src, c.client.encoding), tree, v.Issues(path, issues))
			return &protocol.WorkspaceFullDocumentDiagnosticReport{URI: v.uri(path), Version: v.version(path), ResultID: turns[path], Items: items}
		}, func(path string, one *protocol.WorkspaceFullDocumentDiagnosticReport) {
			if one == nil {
				return
			}
			if len(v.byPath[path]) > 0 {
				open[path] = one
				return
			}
			report.Items = append(report.Items, one)
			send(partOfWorkspace)
		})
		if err != nil {
			return report, err
		}
		for _, path := range slices.Sorted(maps.Keys(open)) {
			p, err := v.of(v.byPath[path][0], path)
			if err != nil {
				return report, err
			}
			hints, err := p.shownHints()
			if err != nil {
				return report, err
			}
			open[path].Items = append(open[path].Items, hints...)
			report.Items = append(report.Items, open[path])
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

// reporter tells of open documents what the client does not ask for, after each change of them.
type reporter struct {
	publish func(s *Server, v *view, d *document.Document, path string)
	wanted  bool
	lock    sync.Mutex
	pending map[*workspace.Project]map[string]bool
}

func (r *reporter) changed(s *Server, p *workspace.Project, files []string) {
	if !r.wanted || len(files) == 0 {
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
					s.kept(path, func() { r.publish(s, v, d, path) })
				}
			}
		}
	}
}

func publishReports(s *Server, v *view, d *document.Document, path string) {
	at, err := v.of(d, path)
	var found []protocol.Diagnostic
	if err == nil {
		found, err = at.findings()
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
	if r.wanted {
		notify(s, protocol.PublishDiagnosticsNotification, protocol.PublishDiagnosticsParams{URI: uri, Diagnostics: []protocol.Diagnostic{}})
	}
}
