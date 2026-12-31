package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	schemeEnd  = "://"
	mirrorMode = 0o400
	mirrorDirs = 0o700
)

// mirror has what PHP and the plugins declare as files, for a client that shows nothing else. It
// is empty for one that asks for the content of other documents. The declarations depend on the
// version of PHP and on what is installed, so servers of other folders or options have files of their own.
type mirror struct{ dir, own string }

func (m mirror) is() bool { return m.dir != "" }

// of gives the mirror of a server that works in some folders.
func (m mirror) of(folders []string, options workspace.Options) (mirror, error) {
	is, err := json.Marshal([]any{folders, options}, json.Deterministic(true))
	sum := sha256.Sum256(is)
	return mirror{m.dir, hex.EncodeToString(sum[:8])}, err
}

func (m mirror) file(path string) string {
	scheme, rest, _ := strings.Cut(path, schemeEnd)
	return filepath.Join(m.dir, m.own, scheme, filepath.FromSlash(rest))
}

// path gives what a file is the mirror of, also one that another server wrote.
func (m mirror) path(file string) (string, bool) {
	if !m.is() {
		return "", false
	}
	below, inside := hostfs.Within(m.dir, file)
	if !inside {
		return "", false
	}
	_, mirrored, _ := strings.Cut(filepath.ToSlash(below), "/")
	scheme, rest, ok := strings.Cut(mirrored, "/")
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
	return files.WriteAs(file, mirrorMode, func(to io.Writer) error {
		_, err := io.WriteString(to, src)
		return err
	})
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
	if s.mirror.is() && document.Virtual(path) {
		path = s.mirror.file(path)
	}
	return document.URI(path)
}
