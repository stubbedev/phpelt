package server

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpls/document"
	"github.com/stubbedev/phpls/protocol"
	"github.com/stubbedev/phpls/workspace"
)

const phpExtension = ".php"

var errNotOpen = errors.New("the document is not open")

// sourcesOf gives the text of the open documents of a project, by their path.
func sourcesOf(open document.Open, work *workspace.Workspace, p *workspace.Project) map[string]string {
	sources := map[string]string{}
	for _, d := range open {
		if d.PHP() && work.Of(d.Path) == p {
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
	s.open = s.open.With(d)
	s.lock.Unlock()
	if d.PHP() && !document.Virtual(d.Path) {
		p := s.work.Of(d.Path)
		p.Set(d.Path, d.Whole.Src)
		s.reports.changed(s, p, []string{d.Path})
	}
}

func opened(s *Server, p protocol.DidOpenTextDocumentParams) error {
	t := p.TextDocument
	s.take(document.New(t.URI, t.LanguageID, t.Version, document.NewText(t.Text, s.client.encoding)))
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
	s.take(document.New(was.URI, was.Language, p.TextDocument.Version, text))
	return nil
}

func saved(*Server, protocol.DidSaveTextDocumentParams) error { return nil }

func closed(s *Server, p protocol.DidCloseTextDocumentParams) error {
	d, err := s.document(p.TextDocument.URI)
	if err != nil {
		return err
	}
	s.lock.Lock()
	s.open = s.open.Without(d.URI)
	s.lock.Unlock()
	s.painted.drop(d.URI)
	if d.PHP() && !document.Virtual(d.Path) {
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
		path := document.Path(change.URI)
		switch {
		case filepath.Ext(path) != phpExtension:
			if filepath.Base(path) == composer.ManifestName {
				s.work.Forget()
			}
			again[s.work.Of(path)] = true
		case !paths[path]:
			s.readAgain(path)
		}
	}
	for project := range again {
		project.Reopen(options, sourcesOf(open, s.work, project))
	}
	return nil
}

func changedFolders(s *Server, p protocol.DidChangeWorkspaceFoldersParams) error {
	dirs := func(folders []protocol.WorkspaceFolder) []string {
		out := make([]string, len(folders))
		for i, f := range folders {
			out[i] = document.Path(protocol.DocumentURI(f.URI))
		}
		return out
	}
	s.work.Change(dirs(p.Event.Added), dirs(p.Event.Removed))
	return nil
}

// Opening, Opened, Changed and Failed are of workspace.Listener.

func (s *Server) Opening(p *workspace.Project) { s.tokens.begin(s, p) }

func (s *Server) Opened(p *workspace.Project, now *workspace.Opened, err error) {
	s.tokens.end(s, p)
	if err != nil {
		s.show(protocol.MessageTypeError, fmt.Sprintf("%s: %v", name, err))
		return
	}
	if now.Unread != nil {
		s.show(protocol.MessageTypeWarning, fmt.Sprintf("%s: %v", name, now.Unread))
	}
	for _, unread := range now.Settings.Unread {
		s.log(protocol.MessageTypeInfo, unread)
	}
}

func (s *Server) Changed(p *workspace.Project, files []string, all bool) {
	s.reports.changed(s, p, files)
	if all {
		s.aside(s.refresh)
	}
}

func (s *Server) Failed(_ *workspace.Project, err error) {
	s.log(protocol.MessageTypeError, err.Error())
}

// refresh has the client ask again for what it shows, after a project was read.
func (s *Server) refresh(ctx context.Context) {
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
