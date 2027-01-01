package server

import (
	"fmt"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// takeNotebook has a version of a notebook in place of that before.
func (s *Server) takeNotebook(was, book document.Notebook) {
	cells, src := book.Documents(s.client.encoding)
	before, _ := was.Documents(s.client.encoding)
	s.lock.Lock()
	open := s.open
	for _, d := range before {
		open = open.Without(d.URI)
	}
	kept := map[protocol.DocumentURI]bool{}
	for _, d := range cells {
		open, kept[d.URI] = open.With(d), true
	}
	if s.books == nil {
		s.books = map[protocol.URI]document.Notebook{}
	}
	s.open, s.books[book.URI] = open, book
	s.lock.Unlock()
	for _, d := range before {
		if !kept[d.URI] {
			s.painted.drop(d.URI)
			s.lensed.drop(d.URI)
			s.reports.clear(s, d.URI)
		}
	}
	p := s.work.Of(book.Path)
	p.Set(book.Path, src)
	s.reports.changed(s, p, []string{book.Path})
}

func (s *Server) notebook(uri protocol.URI) (document.Notebook, error) {
	s.lock.Lock()
	defer s.lock.Unlock()
	if book, ok := s.books[uri]; ok {
		return book, nil
	}
	return document.Notebook{}, fmt.Errorf("%s: %w", uri, errNotOpen)
}

func openedNotebook(s *Server, p protocol.DidOpenNotebookDocumentParams) error {
	book, err := document.OpenNotebook(p.NotebookDocument, p.CellTextDocuments, s.client.encoding)
	if err != nil {
		return err
	}
	s.takeNotebook(document.Notebook{}, book)
	return nil
}

func changedNotebook(s *Server, p protocol.DidChangeNotebookDocumentParams) error {
	was, err := s.notebook(p.NotebookDocument.URI)
	if err != nil {
		return err
	}
	book, err := was.Change(p.Change.Cells, s.client.encoding)
	if err != nil {
		return err
	}
	s.takeNotebook(was, book)
	return nil
}

func closedNotebook(s *Server, p protocol.DidCloseNotebookDocumentParams) error {
	was, err := s.notebook(p.NotebookDocument.URI)
	if err != nil {
		return err
	}
	cells, _ := was.Documents(s.client.encoding)
	s.lock.Lock()
	delete(s.books, was.URI)
	for _, d := range cells {
		s.open = s.open.Without(d.URI)
	}
	s.lock.Unlock()
	for _, d := range cells {
		s.painted.drop(d.URI)
		s.lensed.drop(d.URI)
		s.reports.clear(s, d.URI)
	}
	s.work.Of(was.Path).Remove(was.Path)
	return nil
}
