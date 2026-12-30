package document

import (
	"maps"

	"github.com/stubbedev/phpelt/protocol"
)

// Document is one version of a file that a client has open. It does not change.
type Document struct {
	URI      protocol.DocumentURI
	Path     string
	Language protocol.LanguageKind
	Version  int32
	// Text is what the client has, and Whole what the project has of it, which for a Cell of a
	// notebook is the part of the cell in the source of all cells.
	Text
	Whole Text
	Cell  bool
}

// New gives a document that is a file of its own.
func New(uri protocol.DocumentURI, path string, language protocol.LanguageKind, version int32, text Text) *Document {
	return &Document{URI: uri, Path: path, Language: language, Version: version, Text: text, Whole: text}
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
