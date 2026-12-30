package document

import (
	"maps"

	"github.com/stubbedev/phpls/protocol"
)

// Document is one version of a file that a client has open. It does not change.
type Document struct {
	URI      protocol.DocumentURI
	Path     string
	Language protocol.LanguageKind
	Version  int32
	Text
}

// PHP tells whether the client has the document as one of PHP.
func (d *Document) PHP() bool { return d.Language == protocol.LanguageKindPHP }

// Open are the documents that a client has open at one moment. It does not change: With and Without give others.
type Open map[protocol.DocumentURI]*Document

func (o Open) With(d *Document) Open {
	next := maps.Clone(o)
	if next == nil {
		next = Open{}
	}
	next[d.URI] = d
	return next
}

func (o Open) Without(uri protocol.DocumentURI) Open {
	next := maps.Clone(o)
	delete(next, uri)
	return next
}
