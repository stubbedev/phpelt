package server

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/highlight"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

const ofDeclaration = highlight.Deprecated | highlight.Builtin

// tokenTypes are those that the server tells of. Where a client has none of its own for what phpkit
// tells apart, modifiers come with it, and those in untold do not.
var tokenTypes = [highlight.Kinds]struct {
	is     protocol.SemanticTokenTypes
	with   []protocol.SemanticTokenModifiers
	untold highlight.Modifiers
}{
	highlight.Namespace:     {is: protocol.SemanticTokenTypesNamespace},
	highlight.Class:         {is: protocol.SemanticTokenTypesClass},
	highlight.Interface:     {is: protocol.SemanticTokenTypesInterface},
	highlight.Trait:         {is: protocol.SemanticTokenTypesStruct},
	highlight.Enum:          {is: protocol.SemanticTokenTypesEnum},
	highlight.Function:      {is: protocol.SemanticTokenTypesFunction},
	highlight.Constant:      {protocol.SemanticTokenTypesVariable, []protocol.SemanticTokenModifiers{protocol.SemanticTokenModifiersReadonly}, ofDeclaration},
	highlight.Method:        {is: protocol.SemanticTokenTypesMethod, untold: ofDeclaration},
	highlight.Property:      {is: protocol.SemanticTokenTypesProperty, untold: ofDeclaration},
	highlight.ClassConstant: {protocol.SemanticTokenTypesProperty, []protocol.SemanticTokenModifiers{protocol.SemanticTokenModifiersReadonly, protocol.SemanticTokenModifiersStatic}, ofDeclaration},
	highlight.EnumCase:      {protocol.SemanticTokenTypesEnumMember, []protocol.SemanticTokenModifiers{protocol.SemanticTokenModifiersReadonly}, ofDeclaration},
	highlight.Parameter:     {is: protocol.SemanticTokenTypesParameter},
	highlight.Variable:      {is: protocol.SemanticTokenTypesVariable},
	highlight.Label:         {is: protocol.SemanticTokenTypesLabel},
	highlight.Keyword:       {is: protocol.SemanticTokenTypesKeyword},
	highlight.Comment:       {is: protocol.SemanticTokenTypesComment},
	highlight.DocComment:    {protocol.SemanticTokenTypesComment, []protocol.SemanticTokenModifiers{protocol.SemanticTokenModifiersDocumentation}, 0},
	highlight.String:        {is: protocol.SemanticTokenTypesString},
	highlight.Number:        {is: protocol.SemanticTokenTypesNumber},
	highlight.Operator:      {is: protocol.SemanticTokenTypesOperator},
}

var tokenModifiers = [...]struct {
	flag highlight.Modifiers
	name protocol.SemanticTokenModifiers
}{
	{highlight.Declared, protocol.SemanticTokenModifiersDeclaration},
	{highlight.Readonly, protocol.SemanticTokenModifiersReadonly},
	{highlight.Static, protocol.SemanticTokenModifiersStatic},
	{highlight.Deprecated, protocol.SemanticTokenModifiersDeprecated},
	{highlight.Abstract, protocol.SemanticTokenModifiersAbstract},
	{highlight.Builtin, protocol.SemanticTokenModifiersDefaultLibrary},
	{0, protocol.SemanticTokenModifiersDocumentation},
}

func legend() protocol.SemanticTokensLegend {
	var l protocol.SemanticTokensLegend
	for _, t := range tokenTypes {
		l.TokenTypes = append(l.TokenTypes, string(t.is))
	}
	for _, m := range tokenModifiers {
		l.TokenModifiers = append(l.TokenModifiers, string(m.name))
	}
	return l
}

// modifiersOf gives the modifiers of a token as bits by their places in the legend.
func modifiersOf(t highlight.Token) (bits uint32) {
	as := tokenTypes[t.Kind]
	for i, m := range tokenModifiers {
		if t.Modifiers&^as.untold&m.flag != 0 || slices.Contains(as.with, m.name) {
			bits |= 1 << i
		}
	}
	return bits
}

// encode writes the tokens as the protocol has them: each from the one before it, and none over
// the end of a line.
func (p *place) encode(found []highlight.Token, wide bool) []uint32 {
	data := make([]uint32, 0, 5*len(found))
	var line, char uint32
	put := func(at ast.Span, t highlight.Token) {
		start, stop := p.Position(at.Start), p.Position(at.End)
		length := stop.Character - start.Character
		if stop.Line != start.Line {
			length = p.units(at)
		}
		if start.Line != line {
			char = 0
		}
		data = append(data, start.Line-line, start.Character-char, length, uint32(t.Kind), modifiersOf(t))
		line, char = start.Line, start.Character
	}
	for _, t := range found {
		text := t.Span.Text(p.Src)
		if wide || !strings.Contains(text, "\n") {
			put(t.Span, t)
			continue
		}
		at := t.Span.Start
		for part := range strings.Lines(text) {
			if shown := strings.TrimRight(part, "\r\n"); shown != "" {
				put(ast.Span{Start: at, End: at + uint32(len(shown))}, t)
			}
			at += uint32(len(part))
		}
	}
	return data
}

// units gives the length of a text of several lines as the client counts it.
func (p *place) units(at ast.Span) (n uint32) {
	for part := range strings.Lines(at.Text(p.Src)) {
		body := strings.TrimRight(part, "\n")
		n += p.Position(at.Start+uint32(len(body))).Character - p.Position(at.Start).Character + uint32(len(part)-len(body))
		at.Start += uint32(len(part))
	}
	return n
}

func (p *place) semanticTokens(within ast.Span) ([]uint32, error) {
	seen, err := p.InspectUses(p.path)
	if err != nil {
		return nil, err
	}
	if seen.Src != p.Src {
		return nil, errModified
	}
	can := of(p.client.textDocument.SemanticTokens)
	read := highlight.All
	if can.AugmentsSyntaxTokens {
		read = highlight.Names
	}
	var found []highlight.Token
	p.Read(func(in session.Declarations) { found = read(in, seen, within) })
	return p.encode(found, can.MultilineTokenSupport), nil
}

// painted keeps the last tokens of each open document, of which the client is then sent what changed.
type painted struct {
	lock sync.Mutex
	next uint64
	of   map[protocol.DocumentURI]paintedDocument
}

type paintedDocument struct {
	id   string
	data []uint32
}

func (l *painted) swap(uri protocol.DocumentURI, open bool, data []uint32) (was paintedDocument, id string) {
	l.lock.Lock()
	defer l.lock.Unlock()
	l.next++
	id = strconv.FormatUint(l.next, 10)
	was = l.of[uri]
	if !open {
		return was, ""
	}
	if l.of == nil {
		l.of = map[protocol.DocumentURI]paintedDocument{}
	}
	l.of[uri] = paintedDocument{id, data}
	return was, id
}

func (l *painted) drop(uri protocol.DocumentURI) {
	l.lock.Lock()
	defer l.lock.Unlock()
	delete(l.of, uri)
}

func paintAll(ctx context.Context, c *call, params protocol.SemanticTokensParams) (*protocol.SemanticTokens, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	data, err := p.semanticTokens(p.Part())
	if err != nil {
		return nil, err
	}
	_, open := c.documents[params.TextDocument.URI]
	_, id := c.painted.swap(params.TextDocument.URI, open, data)
	return &protocol.SemanticTokens{ResultID: id, Data: data}, nil
}

func paintChanges(ctx context.Context, c *call, params protocol.SemanticTokensDeltaParams) (protocol.SemanticTokensDeltaResult, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	data, err := p.semanticTokens(p.Part())
	if err != nil {
		return nil, err
	}
	_, open := c.documents[params.TextDocument.URI]
	was, id := c.painted.swap(params.TextDocument.URI, open, data)
	if was.id == "" || was.id != params.PreviousResultID {
		return &protocol.SemanticTokens{ResultID: id, Data: data}, nil
	}
	return &protocol.SemanticTokensDelta{ResultID: id, Edits: difference(was.data, data)}, nil
}

// difference gives the one edit between what two lists have the same at their start and end.
func difference(was, is []uint32) []protocol.SemanticTokensEdit {
	least := min(len(was), len(is))
	start := 0
	for start < least && was[start] == is[start] {
		start++
	}
	end := 0
	for end < least-start && was[len(was)-1-end] == is[len(is)-1-end] {
		end++
	}
	if start == len(was) && start == len(is) {
		return []protocol.SemanticTokensEdit{}
	}
	return []protocol.SemanticTokensEdit{{Start: uint32(start), DeleteCount: uint32(len(was) - end - start), Data: is[start : len(is)-end]}}
}

func paintRange(ctx context.Context, c *call, params protocol.SemanticTokensRangeParams) (*protocol.SemanticTokens, error) {
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	data, err := p.semanticTokens(p.Span(params.Range))
	if err != nil {
		return nil, err
	}
	return &protocol.SemanticTokens{Data: data}, nil
}
