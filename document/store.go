package document

import (
	"maps"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/plugins"
	"github.com/stubbedev/phpkit/plugins/all"
	"github.com/stubbedev/phpkit/token"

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

// languages are those of the templates that phpkit reads, for which the protocol has no names.
var languages = all.Plugins().Languages()

// HoldsPHP tells whether code of PHP may be written in a file.
func HoldsPHP(path string) bool {
	language, template := languages.Of(path)
	return !template || language.PHP
}

// Template gives the language of a document that is a template.
func (d *Document) Template() (plugins.Language, bool) {
	if d.Cell {
		return plugins.Language{}, false
	}
	if named, ok := languages.Named(string(d.Language)); ok {
		return named, true
	}
	return languages.Of(d.Path)
}

// Read tells whether phpkit reads the document: whether the client has it as one of PHP or as a template.
func (d *Document) Read() bool {
	_, template := languages.Named(string(d.Language))
	return d.Language == protocol.LanguageKindPHP || template && !d.Cell
}

// Inspect lends the tree of the document as it is by itself, without its project.
func (d *Document) Inspect(use func(*ast.File)) error {
	if language, ok := d.Template(); ok {
		return parser.InspectWith(language.Lex, d.Src, token.Latest, use)
	}
	return parser.Inspect(d.Src, token.Latest, use)
}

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
