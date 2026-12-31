package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"time"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/internal/panics"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

const phpExtension = ".php"

var errNotOpen = errors.New("the document is not open")

// sourcesOf gives the text of the open documents of a project, by their path.
func sourcesOf(open document.Open, work *workspace.Workspace, p *workspace.Project) map[string]string {
	sources := map[string]string{}
	for _, d := range open {
		if d.Read() && !document.Virtual(d.Path) && work.Of(d.Path) == p {
			sources[d.Path] = d.Whole.Src
		}
	}
	return sources
}

func (s *Server) document(uri protocol.DocumentURI) (*document.Document, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if d, ok := s.open[uri]; ok {
		return d, nil
	}
	return nil, fmt.Errorf("%s: %w", uri, errNotOpen)
}

// take has a version of a document in place of that before.
func (s *Server) take(d *document.Document) {
	s.lock.Lock()
	s.open, s.edited = s.open.With(d), d.Path
	s.lock.Unlock()
	if d.Read() && !document.Virtual(d.Path) {
		p := s.work.Of(d.Path)
		p.Set(d.Path, d.Whole.Src)
		s.reports.changed(s, p, []string{d.Path})
		s.mark(p, []string{d.Path})
	}
}

func opened(s *Server, p protocol.DidOpenTextDocumentParams) error {
	t := p.TextDocument
	s.take(document.New(t.URI, s.pathOf(t.URI), t.LanguageID, t.Version, document.NewText(t.Text, s.client.encoding)))
	return nil
}

func changed(s *Server, p protocol.DidChangeTextDocumentParams) error {
	was, err := s.document(p.TextDocument.URI)
	if err != nil {
		return err
	}
	text, err := was.Change(p.ContentChanges)
	if err != nil {
		return fmt.Errorf("%s: %w", p.TextDocument.URI, err)
	}
	s.take(document.New(was.URI, was.Path, was.Language, p.TextDocument.Version, text))
	return nil
}

func saved(s *Server, p protocol.DidSaveTextDocumentParams) error {
	d, err := s.document(p.TextDocument.URI)
	if err != nil {
		return err
	}
	if d.Read() && !document.Virtual(d.Path) {
		s.covers.keep(s.work.Of(d.Path), d.Path, d.Whole.Src)
	}
	if !of(s.client.workspace.DidChangeWatchedFiles).DynamicRegistration {
		s.readReports()
	}
	return nil
}

func closed(s *Server, p protocol.DidCloseTextDocumentParams) error {
	d, err := s.document(p.TextDocument.URI)
	if err != nil {
		return err
	}
	s.lock.Lock()
	s.open = s.open.Without(d.URI)
	s.lock.Unlock()
	s.painted.drop(d.URI)
	if d.Read() && !document.Virtual(d.Path) {
		s.covers.forget(s.work.Of(d.Path), d.Path)
		s.readAgain(d.Path)
		s.reports.clear(s, d.URI)
	}
	return nil
}

// readAgain has the project take a file as it is on disk.
func (s *Server) readAgain(path string) {
	p := s.work.Of(path)
	src, err := hostfs.ReadString(s.host.FS, path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		p.Remove(path)
	case err != nil:
		s.log(protocol.MessageTypeWarning, err.Error())
	default:
		p.Set(path, src)
	}
}

func changedOnDisk(s *Server, p protocol.DidChangeWatchedFilesParams) error {
	s.lock.Lock()
	open, options := s.open, s.settings.Options
	s.lock.Unlock()
	paths := map[string]bool{}
	for _, d := range open {
		paths[d.Path] = true
	}
	again := map[*workspace.Project]bool{}
	for _, change := range p.Changes {
		path := s.pathOf(change.URI)
		if s.isReport(path) {
			continue
		}
		if filepath.Base(path) == composer.ManifestName {
			s.work.Forget()
		}
		switch project := s.work.Of(path); project.PartOf(path) {
		case workspace.Origin:
			again[project] = true
		case workspace.Code:
			if !paths[path] {
				s.readAgain(path)
			}
		}
	}
	for project := range again {
		project.Reopen(options, sourcesOf(open, s.work, project))
	}
	return nil
}

func changedFolders(s *Server, p protocol.DidChangeWorkspaceFoldersParams) error {
	s.work.Change(s.dirs(p.Event.Added), s.dirs(p.Event.Removed))
	return s.covers.drop(s.work.Projects())
}

// Opening, Opened, Changed and Failed are of workspace.Listener.

func (s *Server) Opening(p *workspace.Project) { s.tokens.begin(s, p) }

func (s *Server) Opened(p *workspace.Project, now *workspace.Opened, took time.Duration, err error) {
	s.tokens.end(s, p)
	if err != nil {
		if panicked, is := errors.AsType[*panics.Error](err); is {
			s.panicked(p.Dir, panicked)
		}
		s.choose(protocol.MessageTypeError, fmt.Sprintf("%s: %v", name, err), "Try again", func() { s.reopen(p) })
		return
	}
	s.measured(now, took)
	s.aside(func(ctx context.Context) { s.readReport(ctx, p) })
	if now.Unread != nil {
		s.show(protocol.MessageTypeWarning, fmt.Sprintf("%s: %v", name, now.Unread))
	}
	for _, unread := range now.Unfollowed() {
		s.log(protocol.MessageTypeInfo, unread)
	}
}

func (s *Server) Changed(p *workspace.Project, files []string, all bool) {
	s.reports.changed(s, p, files)
	s.mark(p, files)
	if all {
		s.aside(s.watch)
		s.aside(s.refresh)
		return
	}
	s.lock.Lock()
	open, edited := s.open, s.edited
	s.lock.Unlock()
	for _, d := range open {
		if d.Path != edited && slices.Contains(files, d.Path) {
			s.refreshSoon()
			return
		}
	}
}

// refreshDelay is how long the client goes on with what it shows of other files than the one that
// is typed in.
const refreshDelay = 300 * time.Millisecond

func (s *Server) refreshSoon() {
	if s.refreshing.Swap(true) {
		return
	}
	s.aside(func(ctx context.Context) {
		select {
		case <-ctx.Done():
		case <-time.After(refreshDelay):
			s.refreshing.Store(false)
			s.refreshShown(ctx)
		}
	})
}

func (s *Server) Failed(p *workspace.Project, err error) {
	if panicked, is := errors.AsType[*panics.Error](err); is {
		s.panicked(p.Dir, panicked)
		return
	}
	s.log(protocol.MessageTypeError, err.Error())
}

// reopen reads a project again.
func (s *Server) reopen(p *workspace.Project) {
	s.lock.Lock()
	open, options := s.open, s.settings.Options
	s.lock.Unlock()
	p.Reopen(options, sourcesOf(open, s.work, p))
}

// opening is what the user can let the server tell the client: no path, name or code.
type opening struct {
	Event        string `json:"event"`
	Milliseconds int64  `json:"milliseconds"`
	Files        int    `json:"files"`
}

func (s *Server) measured(now *workspace.Opened, took time.Duration) {
	s.lock.Lock()
	wanted := s.settings.Telemetry
	s.lock.Unlock()
	if !wanted {
		return
	}
	raw, err := protocol.Marshal(opening{"opened", took.Milliseconds(), len(now.Files())})
	if err != nil {
		s.log(protocol.MessageTypeError, err.Error())
		return
	}
	notify(s, protocol.TelemetryEventNotification, protocol.LSPAny(raw))
}

// refresh has the client ask again for what it shows, after a project was read.
func (s *Server) refresh(ctx context.Context) {
	s.lock.Lock()
	open := s.open
	s.lock.Unlock()
	for uri, d := range open {
		if s.mirror == "" && document.Virtual(d.Path) {
			if _, err := ask(ctx, s, protocol.TextDocumentContentRefreshRequest, protocol.TextDocumentContentRefreshParams{URI: uri}); err != nil && ctx.Err() == nil {
				s.log(protocol.MessageTypeWarning, err.Error())
			}
		}
	}
	s.refreshShown(ctx)
}

// refreshShown is refresh for what depends on several files.
func (s *Server) refreshShown(ctx context.Context) {
	w := s.client.workspace
	for _, r := range []struct {
		can bool
		m   protocol.Request[protocol.Null, protocol.Null]
	}{
		{of(w.Diagnostics).RefreshSupport, protocol.DiagnosticRefreshRequest},
		{of(w.SemanticTokens).RefreshSupport, protocol.SemanticTokensRefreshRequest},
		{of(w.InlayHint).RefreshSupport, protocol.InlayHintRefreshRequest},
		{of(w.CodeLens).RefreshSupport, protocol.CodeLensRefreshRequest},
		{of(w.InlineValue).RefreshSupport, protocol.InlineValueRefreshRequest},
		{of(w.FoldingRange).RefreshSupport, protocol.FoldingRangeRefreshRequest},
	} {
		if !r.can {
			continue
		}
		if _, err := ask(ctx, s, r.m, protocol.Null{}); err != nil && ctx.Err() == nil {
			s.log(protocol.MessageTypeWarning, err.Error())
		}
	}
}
