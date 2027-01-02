// Package document has the text of the files that an editor has open, and where things are in them.
package document

import (
	"net/url"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	fileScheme = "file"
	schemeEnd  = "://"
	slash      = "/"
	windows    = "windows"
)

// URI gives how a client names a path. What no file declares has a path that is one already.
func URI(path string) protocol.DocumentURI {
	if Virtual(path) {
		return protocol.DocumentURI(path)
	}
	path = filepath.ToSlash(path)
	host := ""
	if share, remote := strings.CutPrefix(path, slash+slash); remote {
		host, path, _ = strings.Cut(share, slash)
	}
	if !strings.HasPrefix(path, slash) {
		path = slash + path
	}
	return protocol.DocumentURI((&url.URL{Scheme: fileScheme, Host: host, Path: path}).String())
}

// Schemes are of what PHP and the plugins of phpkit declare, which no file does.
var Schemes = []string{"php", "wordpress"}

// Virtual tells of the path of something that PHP or a plugin declares.
func Virtual(path string) bool {
	return slices.ContainsFunc(Schemes, func(scheme string) bool { return strings.HasPrefix(path, scheme+schemeEnd) })
}

// Unfiled tells of the path of a document that the client has and that is no file, as one that was
// not saved yet.
func Unfiled(path string) bool { return strings.HasPrefix(filepath.ToSlash(path), unfiled) }

// Path gives the path of a file, and the URI itself for what is declared. Any other document gets a
// path that no file has.
func Path(uri protocol.DocumentURI) string {
	if Virtual(string(uri)) {
		return string(uri)
	}
	u, err := url.Parse(string(uri))
	if err != nil || u.Scheme != fileScheme {
		return filepath.FromSlash(unfiled + string(uri))
	}
	path := u.Path
	if runtime.GOOS == windows {
		if u.Host != "" {
			path = slash + slash + u.Host + path
		} else {
			path = strings.TrimPrefix(path, slash)
			drive := len(filepath.VolumeName(path))
			path = strings.ToUpper(path[:drive]) + path[drive:]
		}
	}
	return filepath.Clean(filepath.FromSlash(path))
}
