package document

import (
	"maps"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/plugins/laravel/blade"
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

// LanguageBlade is what clients call the templates of Laravel, for which the protocol has no name.
const LanguageBlade protocol.LanguageKind = "blade"

// PHP tells whether the client has the document as one of PHP, or as a file of a language that holds it.
func (d *Document) PHP() bool {
	return d.Language == protocol.LanguageKindPHP || d.Language == LanguageBlade && !d.Cell
}

// Inspect lends the tree of the document as it is by itself, without its project.
func (d *Document) Inspect(use func(*ast.File)) error {
	if d.Language == LanguageBlade || strings.HasSuffix(d.Path, blade.Extension) {
		return parser.InspectWith(blade.Lexer(blade.Custom{}), d.Src, token.Latest, use)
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
