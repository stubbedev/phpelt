package server

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const (
	schemeEnd   = "://"
	mirrorMode  = 0o400
	mirrorDirs  = 0o700
	mirrorDraft = ".draft-*"
)

// mirror has what PHP and the plugins declare as files, for a client that shows nothing else. It
// is empty for one that asks for the content of other documents.
type mirror string

func (m mirror) file(path string) string {
	scheme, rest, _ := strings.Cut(path, schemeEnd)
	return filepath.Join(string(m), scheme, filepath.FromSlash(rest))
}

// path gives what a file is the mirror of.
func (m mirror) path(file string) (string, bool) {
	if m == "" {
		return "", false
	}
	below, inside := hostfs.Within(string(m), file)
	if !inside {
		return "", false
	}
	scheme, rest, ok := strings.Cut(filepath.ToSlash(below), "/")
	return scheme + schemeEnd + rest, ok
}

func (m mirror) write(path, src string) error {
	file := m.file(path)
	if is, err := os.ReadFile(file); err == nil && string(is) == src { //nolint:gosec // the path is below the directory of the mirror
		return nil
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, mirrorDirs); err != nil {
		return err
	}
	draft, err := os.CreateTemp(dir, mirrorDraft)
	if err != nil {
		return err
	}
	_, err = draft.WriteString(src)
	if err = errors.Join(err, draft.Chmod(mirrorMode), draft.Close()); err == nil {
		err = os.Rename(draft.Name(), file)
	}
	if err != nil {
		return errors.Join(err, os.Remove(draft.Name()))
	}
	return nil
}

// pathOf gives the path by which the projects know what a client names.
func (s *Server) pathOf(uri protocol.DocumentURI) string {
	path := document.Path(uri)
	if of, ok := s.mirror.path(path); ok {
		return of
	}
	return path
}

func (s *Server) uriOf(path string) protocol.DocumentURI {
	if s.mirror != "" && document.Virtual(path) {
		path = s.mirror.file(path)
	}
	return document.URI(path)
}
