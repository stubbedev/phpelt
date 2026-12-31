package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	defaultReport = "coverage.json"
	// settling is how long whoever writes a report over has to finish it, before it is said to be broken.
	settling = 500 * time.Millisecond
	// fewTests are so many that a hover names all of them.
	fewTests = 5
	// savedTexts are how many texts of an open document are kept that a coming report may be of.
	savedTexts = 4
)

// Coverage is what to do with the last report of what the tests ran.
type Coverage struct {
	// Report is its path, below the project where it is relative, or empty for none.
	Report string `json:"report"`
	// Diagnostics has what no test did reported as hints.
	Diagnostics bool `json:"diagnostics"`
}

// covered has the last report of each project.
type covered struct {
	lock sync.Mutex
	of   map[*workspace.Project]*held
}

// held is the last good report of a project.
type held struct {
	// loading is held while a report is read.
	loading sync.Mutex
	report  *latest.Report
	// turn counts the reports and settings, as what is told of a document changes with them.
	turn uint64
	// told is what was said to be wrong with the file last.
	told  string
	saved latest.Texts
}

func (c *covered) held(p *workspace.Project) *held {
	c.lock.Lock()
	defer c.lock.Unlock()
	h := c.of[p]
	if h == nil {
		if c.of == nil {
			c.of = map[*workspace.Project]*held{}
		}
		h = &held{}
		c.of[p] = h
	}
	return h
}

// last gives the report of a project, if it has one, and the turn of that.
func (c *covered) last(p *workspace.Project) (*latest.Report, uint64) {
	c.lock.Lock()
	defer c.lock.Unlock()
	if h := c.of[p]; h != nil {
		return h.report, h.turn
	}
	return nil, 0
}

// turned has all that was told of documents told again.
func (c *covered) turned() {
	c.lock.Lock()
	defer c.lock.Unlock()
	for _, h := range c.of {
		h.turn++
	}
}

// take has another report, or none, in place of the last one.
func (c *covered) take(h *held, next *latest.Report) (was *latest.Report) {
	c.lock.Lock()
	defer c.lock.Unlock()
	was, h.report, h.told = h.report, next, ""
	h.turn++
	h.saved = nil
	return was
}

// told notes what is wrong with a report, and tells whether that is new.
func (c *covered) told(h *held, wrong string) bool {
	c.lock.Lock()
	defer c.lock.Unlock()
	before := h.told
	h.told = wrong
	return before != wrong
}

// keep holds on to a text that was saved, as the tests may be running on it.
func (c *covered) keep(p *workspace.Project, path, src string) {
	c.lock.Lock()
	defer c.lock.Unlock()
	h := c.of[p]
	if h == nil || h.report == nil {
		return
	}
	if h.saved == nil {
		h.saved = latest.Texts{}
	}
	kept := append(h.saved[path], src)
	h.saved[path] = kept[max(0, len(kept)-savedTexts):]
}

func (c *covered) forget(p *workspace.Project, path string) {
	c.lock.Lock()
	h := c.of[p]
	var report *latest.Report
	if h != nil {
		delete(h.saved, path)
		report = h.report
	}
	c.lock.Unlock()
	if report != nil {
		report.Forget(path)
	}
}

// texts gives those that a next report may be of, though they are not on disk any more.
func (c *covered) texts(h *held) latest.Texts {
	c.lock.Lock()
	last := h.report
	c.lock.Unlock()
	texts := latest.Texts{}
	if last != nil {
		texts = last.Texts()
	}
	c.lock.Lock()
	defer c.lock.Unlock()
	for path, saved := range h.saved {
		texts[path] = append(texts[path], saved...)
	}
	return texts
}

// drop closes the reports of the projects that are not among some.
func (c *covered) drop(but []*workspace.Project) error {
	c.lock.Lock()
	defer c.lock.Unlock()
	var err error
	for p, h := range c.of {
		if slices.Contains(but, p) {
			continue
		}
		if h.report != nil {
			err = errors.Join(err, h.report.Close())
		}
		delete(c.of, p)
	}
	return err
}

// reportOf gives the path of the report of a project, or nothing where the user wants none.
func (s *Server) reportOf(p *workspace.Project) string {
	s.lock.Lock()
	path := s.settings.Coverage.Report
	s.lock.Unlock()
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(p.Dir, path)
}

// readReports has the reports of all projects read that changed.
func (s *Server) readReports() {
	for _, p := range s.work.Projects() {
		s.aside(func(ctx context.Context) { s.readReport(ctx, p) })
	}
}

// readReport reads the report of a project if it is another than the last one.
func (s *Server) readReport(ctx context.Context, p *workspace.Project) {
	h := s.covers.held(p)
	h.loading.Lock()
	defer h.loading.Unlock()
	path := s.reportOf(p)
	last, _ := s.covers.last(p)
	next, err := s.openReport(path, p, last, h)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(settling):
		}
		next, err = s.openReport(path, p, last, h)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if last == nil {
			return
		}
	case err != nil:
		if s.covers.told(h, err.Error()) {
			text := fmt.Sprintf("%s: the report of the coverage cannot be read: %v", name, err)
			if last != nil {
				text += ". The one before it is still shown."
			}
			s.show(protocol.MessageTypeWarning, text)
		}
		return
	case next == last:
		return
	}
	if was := s.covers.take(h, next); was != nil {
		if err := was.Close(); err != nil {
			s.log(protocol.MessageTypeWarning, err.Error())
		}
	}
	s.covers.refreshed(ctx, s, p)
}

// openReport opens the report at a path, or gives the last one where that is it.
func (s *Server) openReport(path string, p *workspace.Project, last *latest.Report, h *held) (*latest.Report, error) {
	if path == "" {
		return nil, fs.ErrNotExist
	}
	if last != nil {
		now, err := fs.Stat(s.host.FS, hostfs.Name(path))
		if err != nil {
			return nil, err
		}
		if last.Same(now) {
			return last, nil
		}
	}
	return latest.Open(path, p.Dir, s.covers.texts(h))
}

// refreshed has the open documents of a project shown again.
func (c *covered) refreshed(ctx context.Context, s *Server, p *workspace.Project) {
	paths := s.openIn(p)
	if len(paths) == 0 {
		return
	}
	s.reports.changed(s, p, paths)
	s.marks.changed(s, p, paths)
	s.refreshShown(ctx)
}

// mark has the marks of some files sent again, where there is a report.
func (s *Server) mark(p *workspace.Project, files []string) {
	if last, _ := s.covers.last(p); last != nil {
		s.marks.changed(s, p, files)
	}
}

// openIn gives the paths of the open documents of a project.
func (s *Server) openIn(p *workspace.Project) (paths []string) {
	s.lock.Lock()
	open := s.open
	s.lock.Unlock()
	for _, d := range open {
		if d.Read() && !document.Virtual(d.Path) && s.work.Of(d.Path) == p {
			paths = append(paths, d.Path)
		}
	}
	return paths
}

// coveredCode is the project of a request, for a report.
type coveredCode struct{ *view }

func (c coveredCode) Disk(path string) (string, error) { return c.readFile(path) }

func (c coveredCode) Code(path, src string, use func(*gate.Code) error) error {
	if now, err := c.Source(path); err != nil || now != src {
		return gate.Untyped(c.Opened, path, src, use)
	}
	return gate.Proven(c.Opened, path, func(code *gate.Code) error {
		if code.Text != src {
			return errModified
		}
		return use(code)
	})
}

// covered gives what the last report says of the file, or nil where it does not have it.
func (p *place) covered() (*latest.File, error) {
	for {
		last, _ := p.covers.last(p.project)
		if last == nil || p.cell || !p.Ours(p.path) {
			return nil, nil
		}
		found, err := last.Of(p.path, p.Src, coveredCode{p.view})
		if unsound, is := errors.AsType[*latest.Unsound](err); is {
			p.show(protocol.MessageTypeWarning, name+": "+unsound.Error())
			return nil, nil
		}
		if !errors.Is(err, latest.ErrReplaced) {
			return found, err
		}
		if now, _ := p.covers.last(p.project); now == last {
			// The file is being written over, after which it is read again.
			return nil, nil
		}
	}
}

// untested gives what no test did in the file.
func (p *place) untested() ([]protocol.Diagnostic, error) {
	if !p.settings.Coverage.Diagnostics {
		return nil, nil
	}
	of, err := p.covered()
	if of == nil || err != nil {
		return nil, err
	}
	found := make([]protocol.Diagnostic, 0, len(of.Open))
	lines := linesOf(p.Src)
	for _, open := range of.Open {
		found = append(found, protocol.Diagnostic{
			Range: p.Range(lines.span(open)), Severity: protocol.DiagnosticSeverityHint, Source: name, Message: protocol.String(open.Text),
		})
	}
	return found, nil
}

// starts are where the lines of a text begin, and where it ends.
type starts struct {
	src string
	at  []uint32
}

func linesOf(src string) starts {
	at := make([]uint32, 1, strings.Count(src, newline)+1)
	for i := range len(src) {
		if src[i] == newline[0] {
			at = append(at, uint32(i+1))
		}
	}
	return starts{src, at}
}

// span gives where something is, and all that is written on its lines where only these are known.
func (s starts) span(open gate.Open) ast.Span {
	if open.Known() {
		return ast.Span{Start: s.at[open.StartLine-1] + open.StartColumn - 1, End: s.at[open.EndLine-1] + open.EndColumn - 1}
	}
	end := uint32(len(s.src))
	if int(open.Last) < len(s.at) {
		end = s.at[open.Last]
	}
	text := s.src[s.at[open.First-1]:end]
	written := strings.TrimSpace(text)
	start := s.at[open.First-1] + uint32(strings.Index(text, written))
	return ast.Span{Start: start, End: start + uint32(len(written))}
}

// ranBy tells which tests ran the line at a position.
func (p *place) ranBy(at protocol.Position) (string, error) {
	of, err := p.covered()
	if of == nil || err != nil {
		return "", err
	}
	line, is := of.Line(at.Line + 1)
	if !is {
		return "", nil
	}
	if line.State == latest.Impossible {
		return "This line cannot run.", nil
	}
	by := of.By(line)
	n := by.Tests()
	text := counted(n, "test") + " ran this line"
	switch {
	case n == 0:
		text = "No test ran this line"
	case n <= fewTests:
		text += ": " + quoted(by.Names(n))
	}
	if outside := by.Outside(); len(outside) > 0 {
		text += ". Outside of the tests it was run by " + quoted(outside)
	}
	return text + ".", nil
}

func quoted(names []string) string { return "`" + strings.Join(names, "`, `") + "`" }

func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

// tested is what the command that runs the tests of a function takes.
type tested struct {
	URI  protocol.DocumentURI `json:"uri"`
	Name string               `json:"name"`
}

// testedLens tells above a function how many tests ran it.
func testedLens(p *place, of *latest.File, at ast.Span, name string) (protocol.CodeLens, bool) {
	fn, is := of.Function(name)
	if !is {
		return protocol.CodeLens{}, false
	}
	n := of.Through(fn).Tests()
	title := "covered by " + counted(n, "test")
	switch {
	case fn.Changed && n == 0:
		title = "changed since the report"
	case fn.Changed:
		title = "changed since the report, when " + counted(n, "test") + " ran it"
	case n == 0:
		title = "no test runs it"
	}
	command := &protocol.Command{Title: title}
	if n > 0 {
		command.Command, command.Arguments = commandRunCovering, arguments(tested{p.uri, name})
	}
	return protocol.CodeLens{Range: p.Range(at), Command: command}, true
}

// publishMarks sends what is known of the lines of a document to a client that shows it.
func publishMarks(s *Server, v *view, d *document.Document, path string) {
	p, err := v.of(d, path)
	var of *latest.File
	if err == nil {
		of, err = p.covered()
	}
	if err != nil {
		if coded(err) == nil || v.stable() == nil {
			s.log(protocol.MessageTypeError, fmt.Sprintf("%s: %v", path, err))
		}
		return
	}
	marks := []protocol.CoverageLines{}
	if of != nil {
		for _, line := range of.Lines {
			at, state := line.Number-1, line.State.String()
			if n := len(marks); n > 0 && marks[n-1].Last+1 == at && marks[n-1].State == state {
				marks[n-1].Last = at
				continue
			}
			marks = append(marks, protocol.CoverageLines{First: at, Last: at, State: state})
		}
	}
	notify(s, protocol.CoverageNotification, protocol.CoverageParams{URI: d.URI, Version: d.Version, Lines: marks})
}

// isReport tells whether a path is that of the report of a project, and has that read again.
func (s *Server) isReport(path string) (is bool) {
	for _, p := range s.work.Projects() {
		if report := s.reportOf(p); report != "" && filepath.Clean(report) == path {
			is = true
			s.aside(func(ctx context.Context) { s.readReport(ctx, p) })
		}
	}
	return is
}
