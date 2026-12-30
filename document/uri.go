// Package document has the text of the files that an editor has open, and where things are in them.
package document

import (
	"net/url"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/stubbedev/phpls/protocol"
)

const (
	fileScheme  = "file"
	schemeEnd   = "://"
	slash       = "/"
	windows     = "windows"
	driveLength = 2
)

// URI gives how a client names a path. What no file declares has a path that is one already.
func URI(path string) protocol.DocumentURI {
	if Virtual(path) {
		return protocol.DocumentURI(path)
	}
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, slash) {
		path = slash + path
	}
	return protocol.DocumentURI((&url.URL{Scheme: fileScheme, Path: path}).String())
}

// Virtual tells of the path of something that PHP or a plugin declares, which is no file.
func Virtual(path string) bool { return strings.Contains(path, schemeEnd) }

// Path gives the path of a file, and the URI itself for anything else.
func Path(uri protocol.DocumentURI) string {
	u, err := url.Parse(string(uri))
	if err != nil || u.Scheme != fileScheme {
		return string(uri)
	}
	path := u.Path
	if runtime.GOOS == windows {
		path = strings.TrimPrefix(path, slash)
		if len(path) >= driveLength {
			path = strings.ToUpper(path[:1]) + path[1:]
		}
		if u.Host != "" {
			path = slash + slash + u.Host + slash + path
		}
	}
	return filepath.Clean(filepath.FromSlash(path))
}
