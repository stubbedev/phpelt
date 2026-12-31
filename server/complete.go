package server

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/cursor"
	"github.com/stubbedev/phpkit/fixes"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/phpdoc"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/signature"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// mostCompletions are sent at once: the client asks again when more is typed.
const mostCompletions = 256

const (
	propertyAdditionalEdits = "additionalTextEdits"
)

// nameSeparator is typed within the names of frameworks. Elsewhere it puts texts together, which
// asks for no completion.
const nameSeparator = "."

var completionTriggers = []string{">", ":", "$", "\\", "@", "'", "\"", "[", "|", nameSeparator}

var completionKinds = map[session.SymbolKind]protocol.CompletionItemKind{
	session.SymbolClass: protocol.CompletionItemKindClass, session.SymbolFunction: protocol.CompletionItemKindFunction,
	session.SymbolConstant: protocol.CompletionItemKindConstant, session.SymbolMethod: protocol.CompletionItemKindMethod,
	session.SymbolProperty: protocol.CompletionItemKindProperty, session.SymbolClassConstant: protocol.CompletionItemKindConstant,
	session.SymbolVariable: protocol.CompletionItemKindVariable,
}

var importable = map[session.SymbolKind]names.Symbol{
	session.SymbolClass: names.Class, session.SymbolFunction: names.Function, session.SymbolConstant: names.Constant,
}

// completed is what an item carries until it is resolved.
type completed struct {
	target
	// Import is set for a name that needs a use statement, which is for the code at At.
	Import  bool   `json:"import,omitzero"`
	At      uint32 `json:"at,omitzero"`
	Version int32  `json:"version,omitzero"`
	URI     string `json:"uri,omitzero"`
}

type completer struct {
	*place
	seen session.Inspection
	// offset is where the cursor is, and start where the word begins that is typed.
	offset, start uint32
	typed         string
	typing        cursor.Typing
	replaced      protocol.Range
	items         []protocol.CompletionItem
	more          bool
}

func complete(ctx context.Context, c *call, params protocol.CompletionParams) (protocol.CompletionResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	seen, err := p.inspect()
	if err != nil {
		return nil, err
	}
	offset := p.Offset(params.Position)
	typing := cursor.TypingAt(p.Src, offset)
	of := &completer{place: p, seen: seen, offset: offset, start: typing.Span.Start, typed: typing.Span.Text(p.Src), typing: typing, replaced: p.Range(typing.Span)}
	inside, err := of.docblock()
	if err != nil {
		return nil, err
	}
	if !inside {
		if inside, err = of.names(); err != nil {
			return nil, err
		}
	}
	php := document.HoldsPHP(p.path)
	if !inside && php && params.Context != nil && params.Context.TriggerCharacter == nameSeparator {
		return &protocol.CompletionList{Items: []protocol.CompletionItem{}}, nil
	}
	if !inside {
		key := of.key()
		if err := of.symbols(); err != nil {
			return nil, err
		}
		if php && !key {
			of.keywords()
		}
	}
	return &protocol.CompletionList{IsIncomplete: of.more, Items: slices.Clip(of.items)}, nil
}

func (c *completer) add(item protocol.CompletionItem, insert string) {
	item.SortText = fmt.Sprintf("%05d", len(c.items))
	item.TextEdit = &protocol.TextEdit{Range: c.replaced, NewText: insert}
	c.items = append(c.items, item)
}

// docblock offers what a docblock has a meaning for: its tags, and what a type can name.
func (c *completer) docblock() (inside bool, err error) {
	doc, inside := cursor.DocAt(c.seen.Tree, c.offset)
	if !inside {
		return false, nil
	}
	if partial, ok := cursor.DocTypeAt(c.Src[doc.Doc.Start:c.offset]); ok {
		c.typed, c.start = partial, c.offset-uint32(len(partial))
		c.replaced = c.Range(ast.Span{Start: c.start, End: c.offset})
		c.words(phpdoc.TypeWords())
		return true, c.symbols()
	}
	if at, ok := cursor.DocTagAt(c.seen.Tree, c.Src, c.offset); ok {
		c.typed, c.replaced = at.Text(c.Src), c.Range(at)
		c.words(slices.Collect(phpdoc.WrittenTags()))
	}
	return true, nil
}

// key begins the word that is typed where the key of an array is written, which may hold any character.
func (c *completer) key() bool {
	dim, ok := cursor.StringDimAt(c.seen.Tree, c.Src, c.offset)
	if ok {
		c.typed, c.start = dim.Partial, c.offset-uint32(len(dim.Partial))
		c.replaced = c.Range(ast.Span{Start: c.start, End: c.offset})
	}
	return ok
}

func (c *completer) symbols() error {
	prefix := strings.TrimPrefix(c.typed, "$")
	found, err := c.CompletionsAt(c.path, c.offset, prefix)
	if err != nil {
		return err
	}
	c.more = len(found) > mostCompletions
	importer := fixes.NewImporter(c.seen, c.start)
	c.Read(func(in session.Declarations) {
		for _, f := range found[:min(len(found), mostCompletions)] {
			if f.Word != session.NoWord {
				c.word(f)
				continue
			}
			c.symbol(in, importer, f)
		}
	})
	return nil
}

var wordCompletions = map[session.WordKind]protocol.CompletionItemKind{
	session.WordItem: protocol.CompletionItemKindField, session.WordTag: protocol.CompletionItemKindKeyword,
	session.WordAttribute: protocol.CompletionItemKindProperty,
}

// word offers what has a name but no declaration.
func (c *completer) word(f session.Completion) {
	item := protocol.CompletionItem{Label: f.Text, Kind: wordCompletions[f.Word]}
	if !f.Type.IsNil() {
		item.Detail = f.Type.Describe()
	}
	if f.Possibly {
		item.LabelDetails = &protocol.CompletionItemLabelDetails{Description: "maybe"}
	}
	c.add(item, f.Text)
}

func (c *completer) symbol(in session.Declarations, importer fixes.Importer, f session.Completion) {
	if !document.HoldsPHP(c.path) {
		c.inTemplate(in, f)
		return
	}
	name := lexer.LastSegment(f.Symbol.Name)
	item := protocol.CompletionItem{Label: name, Kind: completionKinds[f.Symbol.Kind]}
	data := completed{target: asTarget(f.Symbol, c.path)}
	insert := name
	if !f.Type.IsNil() {
		item.Detail = f.Type.Describe()
	}
	switch {
	case f.Argument:
		item.Label, insert, item.Kind = name+":", name+": ", protocol.CompletionItemKindField
	case f.Symbol.Kind == session.SymbolVariable:
		item.Label, insert = "$"+name, "$"+name
	case f.Symbol.Kind == session.SymbolProperty && c.typing.Access == token.DoubleColon:
		item.Label, insert = "$"+name, "$"+name
	}
	if f.Possibly {
		item.LabelDetails = &protocol.CompletionItemLabelDetails{Description: "maybe"}
	}
	if of, ok := importable[f.Symbol.Kind]; ok {
		written, imported := importer.Continued(in, of, f.Symbol.Name, c.typed)
		insert = written
		if space := lexer.Namespace(f.Symbol.Name); space != "" {
			item.LabelDetails = &protocol.CompletionItemLabelDetails{Description: space}
		}
		if !imported {
			data.Import, data.At = true, c.start
			data.URI = string(c.uri)
			if d, open := c.documents[c.uri]; open {
				data.Version = d.Version
			}
		}
	}
	d, described := signature.Of(in, f.Symbol)
	if described && d.Deprecated {
		item.Tags = []protocol.CompletionItemTag{protocol.CompletionItemTagDeprecated}
	}
	if described && (f.Symbol.Kind == session.SymbolMethod || f.Symbol.Kind == session.SymbolFunction) && !c.typing.Called && !c.importing() {
		insert = c.callOf(&item, d, insert)
	}
	if described && f.Symbol.Kind == session.SymbolClass {
		item.Kind = classCompletions[d.Kind]
	}
	if data.Import && !c.resolvesLater(propertyAdditionalEdits) {
		if edits, err := c.imported(importer.Import(importable[f.Symbol.Kind], f.Symbol.Name)); err == nil {
			item.AdditionalTextEdits = edits
		}
	}
	if raw, err := protocol.Marshal(data); err == nil {
		item.Data = raw
	}
	item.FilterText = insertedWord(insert)
	c.add(item, insert)
}

// inTemplate offers a symbol as a language writes it that has no PHP: without $ and imports, and with
// parentheses only where it cannot do without.
func (c *completer) inTemplate(in session.Declarations, f session.Completion) {
	name := cmp.Or(f.Text, lexer.LastSegment(f.Symbol.Name))
	item := protocol.CompletionItem{Label: name, Kind: completionKinds[f.Symbol.Kind]}
	if !f.Type.IsNil() {
		item.Detail = f.Type.Describe()
	}
	if f.Possibly {
		item.LabelDetails = &protocol.CompletionItemLabelDetails{Description: "maybe"}
	}
	insert := name
	d, described := signature.Of(in, f.Symbol)
	if described && d.Deprecated {
		item.Tags = []protocol.CompletionItemTag{protocol.CompletionItemTagDeprecated}
	}
	switch {
	case f.Argument:
		item.Label, insert, item.Kind = name+":", name+": ", protocol.CompletionItemKindField
	case described && f.Call && !c.typing.Called:
		insert = c.callOf(&item, d, insert)
	}
	if raw, err := protocol.Marshal(completed{target: asTarget(f.Symbol, c.path)}); err == nil {
		item.Data = raw
	}
	item.FilterText = insertedWord(insert)
	c.add(item, insert)
}

var classCompletions = map[signature.Kind]protocol.CompletionItemKind{
	signature.Class: protocol.CompletionItemKindClass, signature.Interface: protocol.CompletionItemKindInterface,
	signature.Trait: protocol.CompletionItemKindModule, signature.Enum: protocol.CompletionItemKindEnum,
}

func insertedWord(insert string) string {
	word, _, _ := strings.Cut(insert, "(")
	return word
}

// importing tells whether the name is in a use statement, where names are written in full.
func (c *completer) importing() bool {
	slot, ok := cursor.NameSlotAt(c.seen.Tree, c.Src, c.offset)
	return ok && slot.Kind == cursor.NameUse
}

// callOf writes the parentheses of a call, with the cursor between them if it takes arguments.
func (c *completer) callOf(item *protocol.CompletionItem, d signature.Signature, name string) string {
	if !of(of(c.client.textDocument.Completion).CompletionItem).SnippetSupport {
		return name
	}
	item.InsertTextFormat = protocol.InsertTextFormatSnippet
	name = strings.ReplaceAll(strings.ReplaceAll(name, "\\", "\\\\"), "$", "\\$")
	if len(d.Params) == 0 {
		return name + "()"
	}
	item.Command = &protocol.Command{Title: "Show the parameters", Command: "editor.action.triggerParameterHints"}
	return name + "($1)$0"
}

func (c *call) resolvesLater(property string) bool {
	later := of(of(c.client.textDocument.Completion).CompletionItem).ResolveSupport
	return later != nil && slices.Contains(later.Properties, property)
}

// keywords offers the words of the language that may start an expression or a statement.
func (c *completer) keywords() {
	if lexer.IsLabel(c.typed) && c.typing.Access == token.Invalid {
		c.words(token.Words())
	}
}

func (c *completer) words(all []string) {
	for _, word := range all {
		if token.HasPrefixFold(word, c.typed) {
			c.add(protocol.CompletionItem{Label: word, Kind: protocol.CompletionItemKindKeyword}, word)
		}
	}
}

// resolveCompletion adds the documentation of an item, and its use statement.
func resolveCompletion(ctx context.Context, c *call, item protocol.CompletionItem) (protocol.CompletionItem, error) {
	if len(item.Data) == 0 {
		return item, nil
	}
	var data completed
	if err := protocol.Unmarshal(item.Data, &data); err != nil {
		return item, err
	}
	v, err := c.view(ctx, c.projectOf(data.Path))
	if err != nil {
		return item, err
	}
	symbol := data.symbol()
	if item.Documentation == nil {
		var parts []string
		v.Read(func(in session.Declarations) {
			if d, ok := signature.Of(in, symbol); ok {
				parts = append(parts, code(d.Text))
			}
		})
		if text := v.documentation(symbol); text != "" {
			parts = append(parts, text)
		}
		if len(parts) > 0 {
			item.Documentation = v.markup(strings.Join(parts, "\n\n"))
		}
	}
	if data.Import && item.AdditionalTextEdits == nil {
		p, err := c.at(ctx, protocol.DocumentURI(data.URI))
		if err != nil {
			return item, err
		}
		seen, err := p.inspect()
		if err != nil {
			return item, err
		}
		at := min(data.At, uint32(len(p.Src)))
		if item.AdditionalTextEdits, err = p.imported(fixes.NewImporter(seen, at).Import(importable[symbol.Kind], symbol.Name)); err != nil {
			return item, err
		}
	}
	return item, nil
}

// imported writes a use statement. One that belongs into an earlier cell of a notebook goes to the
// start of this one, which PHP takes as well.
func (p *place) imported(edit ast.TextEdit) ([]protocol.TextEdit, error) {
	if !p.Has(edit.Span) {
		at := p.Part().Start
		if strings.HasPrefix(p.alone.Src, "<?php") && p.alone.Part().Start == 0 {
			at += uint32(strings.Index(p.alone.Src+newline, newline) + 1)
		}
		edit = ast.TextEdit{Span: ast.Span{Start: at, End: at}, Text: strings.TrimSpace(edit.Text) + newline}
	}
	return p.Edits(ast.TextEdits{edit})
}
