package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/rerun"
	"github.com/stubbedev/phpelt/coverage/run"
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
	wanted := tests.ID{Class: test.Class, Name: test.Name}
	commands, err := rerun.In(v.Opened, test.Path, func(_ tests.Runner, found tests.Table) []tests.Choice {
		has := slices.ContainsFunc(found.Tests, func(t tests.Test) bool {
			return (wanted.Class == "" || t.Class == wanted.Class) && (wanted.Name == "" || t.Name == wanted.Name)
		})
		one, ok := tests.Choose(test.Path, wanted)
		if !has || !ok {
			return nil
		}
		return []tests.Choice{one}
	})
	if err != nil {
		return nil, err
	}
	return v.runPlainly(ctx, commands)
}

// ranTests is what the commands answer that run tests.
type ranTests struct {
	Passed bool `json:"passed"`
	// Measured tells whether the report has what the tests ran.
	Measured bool `json:"measured"`
}

// runPlainly runs tests without coverage.
func (v *view) runPlainly(ctx context.Context, commands rerun.Commands) (any, error) {
	out := &lineLog{to: v.Server}
	passed, err := commands.Run(ctx, v.Opened, out)
	out.end()
	if err != nil {
		return nil, err
	}
	v.showOutcome(passed, out.last, "")
	return ranTests{Passed: passed}, nil
}

// showOutcome tells how the tests went, by the last line that they wrote.
func (s *Server) showOutcome(passed bool, last, besides string) {
	kind, text := protocol.MessageTypeInfo, "The tests passed: "
	if !passed {
		kind, text = protocol.MessageTypeError, "The tests failed: "
	}
	text += last
	if besides != "" {
		text += "\n" + besides
	}
	s.show(kind, text)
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
	commands, err := rerun.Of(p.Opened, rerun.Named(names))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", of.Name, err)
	}
	return p.runPlainly(ctx, commands)
}

// saved gives the project as it is on disk, which is what tests run.
func (v *view) saved() (*workspace.Opened, error) {
	for path, open := range v.byPath {
		src, err := v.readFile(path)
		if err != nil || src != open[0].Whole.Src {
			l, err := workspace.Read(v.host, v.Root.Dir, v.Options)
			if err != nil {
				return nil, err
			}
			return l.Open()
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
	now, err := v.saved()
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
	if !selected.Every && len(selected.Tests)+len(selected.Classes) == 0 {
		v.show(protocol.MessageTypeInfo, "Nothing that changed reaches a test.")
		return ranTests{Passed: true}, nil
	}
	commands, err := rerun.Of(now, rerun.Selected(selected))
	if err != nil {
		return nil, err
	}
	to := v.reportOf(v.project)
	if to == "" {
		return v.runPlainly(ctx, commands)
	}
	out := &lineLog{to: v.Server}
	measured, err := commands.Measure(ctx, now, out)
	out.end()
	if _, unable := errors.AsType[*run.Unmeasurable](err); unable || errors.Is(err, exec.ErrNotFound) {
		v.log(protocol.MessageTypeInfo, err.Error()+", so the report stays as it is")
		return v.runPlainly(ctx, commands)
	}
	if err != nil {
		return nil, err
	}
	defer func() { _ = measured.Close() }()
	if selected.Every {
		err = measured.Replace(to)
	} else {
		err = measured.Stitch(to, rerun.Before{Header: last.Header(), Read: last.Read}, now, differs)
	}
	besides := ""
	if refused, is := errors.AsType[*report.Refusal](err); is {
		besides, err = "The report stays as it was: "+refused.Error(), nil
	}
	if err != nil {
		return nil, err
	}
	v.readReport(ctx, v.project)
	v.showOutcome(measured.Passed, out.last, besides)
	return ranTests{Passed: measured.Passed, Measured: besides == ""}, nil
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
	err := last.Read(func(from io.Reader) (err error) {
		baseline, err = impact.Read(from, v.Root.Dir, differs)
		return err
	})
	if stale, is := errors.AsType[*impact.Stale](err); is {
		return every(stale.Error())
	}
	if err != nil {
		return nil, err
	}
	question := impact.Question{
		Change: differs, Before: v.before(differs), After: func() (*workspace.Opened, error) { return now, nil }, Project: v.Root.Dir,
		Ignored: change.Below(v.Root.Dir, of.Ignored), WholeFiles: true,
	}
	selected, err := impact.Select(ctx, question, baseline)
	if err == nil && selected.Every {
		for _, why := range selected.Reasons() {
			v.log(protocol.MessageTypeInfo, "Every test is run: "+why)
		}
	}
	return selected, err
}
