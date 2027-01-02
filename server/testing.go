package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/run"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// testRun is a test, all tests of a class where it has no name, or all of a file where it has no class either.
type testRun struct {
	Path  string `json:"path"`
	Class string `json:"class,omitzero"`
	Name  string `json:"name,omitzero"`
}

func (r testRun) lens(p *place, at ast.Span) protocol.CodeLens {
	title := "Run the tests"
	if r.Name != "" {
		title = "Run the test"
	}
	return protocol.CodeLens{Range: p.Range(at), Command: &protocol.Command{Title: title, Command: commandRunTest, Arguments: arguments(r)}}
}

// testLenses gives those that run the tests of the file, with where the tests are.
func (p *place) testLenses() (found []protocol.CodeLens, at map[ast.Span]bool, err error) {
	found, at = []protocol.CodeLens{}, map[ast.Span]bool{}
	classes := map[string]bool{}
	loose := false
	err = p.TestsIn(p.path, func(_ tests.Runner, in tests.Table) {
		for _, t := range in.Tests {
			if t.File != p.path || !p.Has(t.Span) {
				classes[t.Class] = classes[t.Class] || t.In == p.path
				continue
			}
			if t.Kind == tests.KindMethod {
				classes[t.Class] = true
			} else {
				loose = true
			}
			if !at[t.Span] {
				at[t.Span] = true
				found = append(found, testRun{t.In, t.Class, t.Name}.lens(p, t.Span))
			}
		}
	})
	if err != nil {
		return nil, nil, err
	}
	if loose {
		found = append(found, testRun{Path: p.path}.lens(p, ast.Span{}))
	}
	p.Read(func(in session.Declarations) {
		for file := range in.Files() {
			if file.Path() != p.path {
				continue
			}
			for k := range file.Classes() {
				if classes[k.Name()] && p.Has(k.NameSpan()) {
					found = append(found, testRun{Path: p.path, Class: k.Name()}.lens(p, k.NameSpan()))
				}
			}
		}
	})
	return found, at, nil
}

// runTest runs a test or those of a class or file.
func runTest(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	test, err := argument[testRun](given)
	if err != nil {
		return nil, err
	}
	v, err := c.view(ctx, c.projectOf(test.Path))
	if err != nil {
		return nil, err
	}
	plan, err := impact.In(v.Opened, test.Path, tests.ID{Class: test.Class, Name: test.Name})
	if err != nil {
		return nil, err
	}
	return v.runPlainly(ctx, v.testsOf(v.Opened, plan), plan.Notes())
}

// ranTests is what the commands answer that run tests.
type ranTests struct {
	Passed bool `json:"passed"`
	// Measured tells whether the report has what the tests ran.
	Measured bool `json:"measured"`
}

// testsOf gives how to run what is planned for a project.
func (v *view) testsOf(project *workspace.Opened, plan *impact.Plan) run.Tests {
	return run.Tests{Commands: plan.All(), Dir: project.Root.Dir, Root: project.Root.Dir, Host: project.Root.Host}
}

// runPlainly runs tests without coverage. The notes are what the user has to know besides how they went.
func (v *view) runPlainly(ctx context.Context, of run.Tests, notes []string) (any, error) {
	ready, err := of.Unmeasured()
	if err != nil {
		return nil, err
	}
	how, err := v.runReady(ctx, ready)
	if err != nil {
		return nil, err
	}
	v.showOutcome(how, notes)
	return ranTests{Passed: how.passed}, nil
}

// outcome is how tests went, with the last line that they wrote.
type outcome struct {
	passed bool
	last   string
}

func (s *Server) runReady(ctx context.Context, ready *run.Run) (outcome, error) {
	out := &lineLog{to: s}
	ending, err := ready.Within(ctx, run.Streams{Out: out, Err: out})
	out.end()
	return outcome{ending.Code == 0, out.last}, err
}

// showOutcome tells how the tests went.
func (s *Server) showOutcome(how outcome, notes []string) {
	kind, text := protocol.MessageTypeInfo, "The tests passed: "
	if !how.passed {
		kind, text = protocol.MessageTypeError, "The tests failed: "
	}
	s.show(kind, s.noted(text+how.last, notes))
}

// noted gives a message with the notes that it has room for, and has all of them logged.
func (s *Server) noted(message string, notes []string) string {
	const room = 3
	lines := []string{message}
	for i, note := range notes {
		s.log(protocol.MessageTypeInfo, note)
		if i < room {
			lines = append(lines, "Note: "+note)
		}
	}
	if more := len(notes) - room; more > 0 {
		lines = append(lines, fmt.Sprintf("Note: the log has %d more", more))
	}
	return strings.Join(lines, newline)
}

// lineLog writes lines into the log of the client.
type lineLog struct {
	to   *Server
	rest []byte
	// last is the last line that is not empty.
	last string
}

func (l *lineLog) Write(p []byte) (int, error) {
	l.rest = append(l.rest, p...)
	for {
		line, rest, whole := bytes.Cut(l.rest, []byte(newline))
		if !whole {
			return len(p), nil
		}
		l.line(line)
		l.rest = rest
	}
}

func (l *lineLog) line(line []byte) {
	text := string(bytes.ToValidUTF8(bytes.TrimRight(line, "\r"), []byte("?")))
	if text != "" {
		l.last = text
	}
	l.to.log(protocol.MessageTypeLog, text)
}

func (l *lineLog) end() {
	if len(l.rest) > 0 {
		l.line(l.rest)
		l.rest = nil
	}
}

// runCovering runs the tests that ran a function when the report was made.
func runCovering(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	of, err := argument[tested](given)
	if err != nil {
		return nil, err
	}
	p, err := c.at(ctx, of.URI)
	if err != nil {
		return nil, err
	}
	found, err := p.covered()
	if err != nil {
		return nil, err
	}
	var names []string
	if found != nil {
		if fn, is := found.Function(of.Name); is {
			by := found.Through(fn)
			names = by.Names(by.Tests())
		}
	}
	plan, err := impact.Named(p.Opened, names)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", of.Name, err)
	}
	return p.runPlainly(ctx, p.testsOf(p.Opened, plan), plan.Notes())
}

// saved gives the project as it is on disk, which is what tests run.
func (v *view) saved(ctx context.Context) (*workspace.Opened, error) {
	for path, open := range v.byPath {
		src, err := v.readFile(path)
		if err != nil || src != open[0].Whole.Src {
			return v.openWith(ctx, v.host.FS)
		}
	}
	return v.Opened, nil
}

// runImpacted runs the tests that what changed since the report can reach, or since the last commit where the report has
// that. Under coverage it brings the report up to date.
func runImpacted(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	if len(given) == 0 {
		given = arguments(reviewed{URI: c.uriOf(c.lastEdited())})
	}
	of, v, err := c.asking(ctx, given)
	if err != nil {
		return nil, err
	}
	now, err := v.saved(ctx)
	if err != nil {
		return nil, err
	}
	differs, err := change.FromGit(ctx, v.host.FS, v.Root.Dir, change.Revisions{Base: of.Base}, nil)
	if err != nil {
		return nil, err
	}
	last, _ := v.covers.last(v.project)
	selected, err := v.reached(ctx, now, differs, last, of)
	if err != nil {
		return nil, err
	}
	plan, err := selected.Plan(now)
	if err != nil {
		return nil, err
	}
	notes := plan.Notes()
	wanted := v.testsOf(now, plan)
	if len(wanted.Commands) == 0 {
		text := "Nothing that changed reaches a test."
		if len(notes) > 0 {
			text = "No test runs for what changed."
		}
		v.show(protocol.MessageTypeInfo, v.noted(text, notes))
		return ranTests{Passed: true}, nil
	}
	to := v.reportOf(v.project)
	if to == "" {
		return v.runPlainly(ctx, wanted, notes)
	}
	up := upToDate{Report: last}
	if !selected.Every {
		up.bounds, err = v.bounds(now, differs, last, of.Ignored)
	}
	if refused, is := errors.AsType[*report.Refusal](err); is {
		return v.runPlainly(ctx, wanted, append(notes, staying(refused)))
	}
	if err != nil {
		return nil, err
	}
	ready, err := wanted.Prepare(ctx)
	if _, unable := errors.AsType[*run.Unmeasurable](err); unable || errors.Is(err, exec.ErrNotFound) {
		v.log(protocol.MessageTypeInfo, err.Error()+", so the report stays as it is")
		return v.runPlainly(ctx, wanted, notes)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = ready.Close() }()
	how, err := v.runReady(ctx, ready)
	if err != nil {
		return nil, err
	}
	left, err := up.write(ctx, to, ready)
	notes = append(notes, left.Notes(func(path string) string { return path })...)
	refused, is := errors.AsType[*report.Refusal](err)
	if is {
		notes = append(notes, staying(refused))
	} else if err != nil {
		return nil, err
	}
	v.readReport(ctx, v.project)
	v.showOutcome(how, notes)
	return ranTests{Passed: how.passed, Measured: !is}, nil
}

func staying(why *report.Refusal) string { return "the report stays as it was: " + why.Error() }

// bounds tells what a change can reach that the last report does not have.
func (v *view) bounds(now *workspace.Opened, differs *change.Change, last *latest.Report, ignored []string) (*touched.Bounds, error) {
	cached, err := impact.Caches(now)
	if err != nil {
		return nil, err
	}
	set := touched.Of(differs)
	before := touched.Run{Header: last.Header(), Selection: report.FormerSelectionBelow(v.Root.Dir)}
	return set.Within(touched.Opened(now), before, change.Below(v.Root.Dir, slices.Concat(ignored, cached)))
}

// upToDate brings the last report up to date with a run. Without bounds the run is one of every test.
type upToDate struct {
	*latest.Report
	bounds *touched.Bounds
}

func (u upToDate) write(ctx context.Context, path string, ready *run.Run) (left run.Left, err error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil { //nolint:gosec // The umask decides who reads a new directory.
		return left, err
	}
	if u.bounds == nil {
		err = files.Write(path, func(out io.Writer) error {
			left, err = ready.Report(ctx, out)
			return err
		})
		return left, err
	}
	err = u.Read(func(was *io.SectionReader) error {
		return files.Write(path, func(out io.Writer) error {
			left, err = ready.Stitch(ctx, out, report.Input{Name: filepath.Base(path), From: was}, u.bounds)
			return err
		})
	})
	return left, err
}

// lastEdited gives the document that changed last, or else the first project.
func (c *call) lastEdited() string {
	c.lock.Lock()
	defer c.lock.Unlock()
	if projects := c.work.Projects(); c.edited == "" && len(projects) > 0 {
		return projects[0].Dir
	}
	return c.edited
}

// reached selects the tests for what changed. They are all tests where there is no report, or one of other code.
func (v *view) reached(ctx context.Context, now *workspace.Opened, differs *change.Change, last *latest.Report, of reviewed) (*impact.Selection, error) {
	every := func(why string) (*impact.Selection, error) {
		v.log(protocol.MessageTypeInfo, "Every test is run: "+why)
		return &impact.Selection{Every: true}, nil
	}
	if last == nil {
		return every("there is no report of what they run")
	}
	if err := last.Since(differs); err != nil {
		return nil, err
	}
	var baseline *impact.Baseline
	err := last.Read(func(from *io.SectionReader) error {
		index, err := report.IndexOfRun(from, from.Size())
		if err != nil {
			return err
		}
		baseline, err = impact.Read(ctx, index, v.Root.Dir, differs, impact.Anew(differs))
		return err
	})
	if stale, is := errors.AsType[*impact.Stale](err); is {
		return every(stale.Error())
	}
	if err != nil {
		return nil, err
	}
	question := impact.Question{
		Change: differs, Before: v.before(ctx, differs), After: func() (*workspace.Opened, error) { return now, nil }, Project: v.Root.Dir,
		Ignored: change.Below(v.Root.Dir, of.Ignored), WholeFiles: true,
	}
	var selected *impact.Selection
	err = now.Ask(ctx, func() error {
		selected, err = impact.Select(ctx, question, func() (*impact.Baseline, error) { return baseline, nil })
		return err
	})
	if err == nil && selected.Every {
		for _, why := range selected.Reasons() {
			v.log(protocol.MessageTypeInfo, "Every test is run: "+why)
		}
	}
	return selected, err
}
