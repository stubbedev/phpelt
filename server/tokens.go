package server

import (
	"cmp"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpls/protocol"
)

type tokenType uint32

const (
	tokenNamespace tokenType = iota
	tokenBuiltinType
	tokenClass
	tokenEnum
	tokenInterface
	tokenTrait
	tokenParameter
	tokenVariable
	tokenProperty
	tokenEnumMember
	tokenFunction
	tokenMethod
	tokenKeyword
	tokenComment
	tokenString
	tokenNumber
	tokenOperator
	tokenDecorator
	tokenLabel
)

var tokenTypes = [...]protocol.SemanticTokenTypes{
	tokenNamespace: protocol.SemanticTokenTypesNamespace, tokenBuiltinType: protocol.SemanticTokenTypesType, tokenClass: protocol.SemanticTokenTypesClass,
	tokenEnum: protocol.SemanticTokenTypesEnum, tokenInterface: protocol.SemanticTokenTypesInterface, tokenTrait: protocol.SemanticTokenTypesStruct,
	tokenParameter: protocol.SemanticTokenTypesParameter, tokenVariable: protocol.SemanticTokenTypesVariable, tokenProperty: protocol.SemanticTokenTypesProperty,
	tokenEnumMember: protocol.SemanticTokenTypesEnumMember, tokenFunction: protocol.SemanticTokenTypesFunction, tokenMethod: protocol.SemanticTokenTypesMethod,
	tokenKeyword: protocol.SemanticTokenTypesKeyword, tokenComment: protocol.SemanticTokenTypesComment, tokenString: protocol.SemanticTokenTypesString,
	tokenNumber: protocol.SemanticTokenTypesNumber, tokenOperator: protocol.SemanticTokenTypesOperator, tokenDecorator: protocol.SemanticTokenTypesDecorator,
	tokenLabel: protocol.SemanticTokenTypesLabel,
}

type tokenModifiers uint32

const (
	modifierDeclaration tokenModifiers = 1 << iota
	modifierReadonly
	modifierStatic
	modifierDeprecated
	modifierAbstract
	modifierDocumentation
	modifierLibrary
)

var tokenModifierNames = [...]protocol.SemanticTokenModifiers{
	protocol.SemanticTokenModifiersDeclaration, protocol.SemanticTokenModifiersReadonly, protocol.SemanticTokenModifiersStatic,
	protocol.SemanticTokenModifiersDeprecated, protocol.SemanticTokenModifiersAbstract, protocol.SemanticTokenModifiersDocumentation,
	protocol.SemanticTokenModifiersDefaultLibrary,
}

func legend() protocol.SemanticTokensLegend {
	var l protocol.SemanticTokensLegend
	for _, t := range tokenTypes {
		l.TokenTypes = append(l.TokenTypes, string(t))
	}
	for _, m := range tokenModifierNames {
		l.TokenModifiers = append(l.TokenModifiers, string(m))
	}
	return l
}

type semanticToken struct {
	span      ast.Span
	is        tokenType
	modifiers tokenModifiers
}

// painter finds what the names of a file stand for.
type painter struct {
	seen session.Inspection
	in   session.Declarations
	// within is the part that is asked about.
	within ast.Span
	// params are the parameters of the functions around the node that is looked at.
	params []paramScope
	found  []semanticToken
}

type paramScope struct {
	span  ast.Span
	names []string
}

func (p *painter) add(at ast.Span, is tokenType, m tokenModifiers) {
	if at.Start < at.End && at.Start < p.within.End && at.End > p.within.Start {
		p.found = append(p.found, semanticToken{at, is, m})
	}
}

var classTokens = map[symbols.ClassKind]tokenType{symbols.Class: tokenClass, symbols.Interface: tokenInterface, symbols.Trait: tokenTrait, symbols.Enum: tokenEnum}

func deprecated(flags codex.DocFlags) tokenModifiers {
	if flags&codex.Deprecated != 0 {
		return modifierDeprecated
	}
	return 0
}

func library(path string) tokenModifiers {
	if (session.Location{Path: path}).Builtin() {
		return modifierLibrary
	}
	return 0
}

func (p *painter) class(name string) (tokenType, tokenModifiers) {
	k, ok := p.in.Class(name)
	if !ok {
		return tokenClass, 0
	}
	d := k.Decl()
	m := deprecated(d.Doc()) | library(d.File().Path())
	if d.Flags()&symbols.Abstract != 0 {
		m |= modifierAbstract
	}
	return classTokens[d.Kind()], m
}

// resolved paints a name, and what is before its last part as a namespace.
func (p *painter) resolved(at ast.Span, r names.Resolved) {
	text := at.Text(p.seen.Src)
	if last := lexer.LastSegment(text); len(last) < len(text) {
		cut := at.End - uint32(len(last))
		p.add(ast.Span{Start: at.Start, End: cut - 1}, tokenNamespace, 0)
		at.Start = cut
	}
	switch r.Symbol {
	case names.Class:
		is, m := p.class(r.Name)
		p.add(at, is, m)
	case names.Function:
		fn, ok := p.in.Function(r.Name)
		if !ok {
			fn, ok = p.in.Function(r.Effective())
		}
		if ok {
			p.add(at, tokenFunction, deprecated(fn.Doc())|library(fn.File().Path()))
			return
		}
		p.add(at, tokenFunction, 0)
	case names.Constant:
		p.add(at, tokenVariable, modifierReadonly)
	}
}

func (p *painter) member(name ast.Expr, is tokenType, m tokenModifiers) {
	if !name.IsNil() && name.Kind() == ast.KindIdentifierExpr {
		p.add(name.Span(), is, m)
	}
}

func (p *painter) scope(at ast.Span, params ast.Nodes[ast.Param]) {
	s := paramScope{span: at}
	for _, param := range params.All() {
		s.names = append(s.names, param.Var().Span().Text(p.seen.Src))
	}
	p.params = append(p.params, s)
}

func (p *painter) variable(v ast.Variable) {
	at := v.Span()
	for len(p.params) > 0 && !p.params[len(p.params)-1].span.Covers(at) {
		p.params = p.params[:len(p.params)-1]
	}
	name := at.Text(p.seen.Src)
	switch {
	case name == "$"+token.TextThis:
		p.add(at, tokenVariable, modifierReadonly)
	case len(p.params) > 0 && slices.Contains(p.params[len(p.params)-1].names, name):
		p.add(at, tokenParameter, 0)
	default:
		p.add(at, tokenVariable, 0)
	}
}

func flagsOf(modifiers ast.Nodes[ast.Modifier]) (m tokenModifiers) {
	for _, one := range modifiers.All() {
		switch one.Token() {
		case token.Static:
			m |= modifierStatic
		case token.Readonly:
			m |= modifierReadonly
		case token.Abstract:
			m |= modifierAbstract
		default:
		}
	}
	return m
}

func (p *painter) enter(n ast.Node) bool {
	if n.Span().End <= p.within.Start || n.Span().Start >= p.within.End {
		return false
	}
	if n.Kind() == ast.KindName {
		if r, ok := p.seen.Names.Lookup(n.ID()); ok {
			p.resolved(n.Span(), r)
		}
		return false
	}
	switch n.Kind() {
	case ast.KindVariable:
		if v, ok := ast.As[ast.Variable](n); ok {
			p.variable(v)
		}
	case ast.KindMethodCall:
		c, _ := ast.As[ast.MethodCall](n)
		p.member(c.Name(), tokenMethod, 0)
	case ast.KindStaticCall:
		c, _ := ast.As[ast.StaticCall](n)
		p.member(c.Name(), tokenMethod, modifierStatic)
	case ast.KindPropertyFetch:
		c, _ := ast.As[ast.PropertyFetch](n)
		p.member(c.Name(), tokenProperty, 0)
	case ast.KindStaticPropertyFetch:
		c, _ := ast.As[ast.StaticPropertyFetch](n)
		p.add(c.Name().Span(), tokenProperty, modifierStatic)
		ast.Walk(c.Class(), p.enter)
		return false
	case ast.KindClassConstFetch:
		p.constant(n)
	case ast.KindClassDecl, ast.KindInterfaceDecl, ast.KindTraitDecl, ast.KindEnumDecl:
		p.classDeclared(n)
	default:
		p.declared(n)
	}
	return true
}

func (p *painter) constant(n ast.Node) {
	c, _ := ast.As[ast.ClassConstFetch](n)
	is := tokenProperty
	for _, use := range p.seen.Uses(n.ID()) {
		if k, ok := p.in.Class(use.Class); ok {
			if _, isCase := k.Case(use.Name); isCase {
				is = tokenEnumMember
			}
		}
	}
	if strings.EqualFold(c.Name().Span().Text(p.seen.Src), token.TextClass) {
		is = tokenKeyword
	}
	p.member(c.Name(), is, modifierReadonly|modifierStatic)
}

func (p *painter) classDeclared(n ast.Node) {
	for k := range p.seen.Scan.Classes() {
		if k.Span() != n.Span() {
			continue
		}
		is, m := p.class(k.Name())
		if name := declaredName(n); !name.IsNil() {
			p.add(name.Span(), is, m|modifierDeclaration)
		}
	}
}

func declaredName(n ast.Node) ast.Identifier {
	if c, ok := ast.As[ast.ClassDecl](n); ok {
		return c.Name()
	} else if c, ok := ast.As[ast.InterfaceDecl](n); ok {
		return c.Name()
	} else if c, ok := ast.As[ast.TraitDecl](n); ok {
		return c.Name()
	}
	c, _ := ast.As[ast.EnumDecl](n)
	return c.Name()
}

func (p *painter) declared(n ast.Node) {
	if m, ok := ast.As[ast.Method](n); ok {
		p.add(m.Name().Span(), tokenMethod, modifierDeclaration|flagsOf(m.Modifiers()))
		p.scope(n.Span(), m.Params())
	} else if f, ok := ast.As[ast.FunctionDecl](n); ok {
		p.add(f.Name().Span(), tokenFunction, modifierDeclaration)
		p.scope(n.Span(), f.Params())
	} else if f, ok := ast.As[ast.Closure](n); ok {
		p.scope(n.Span(), f.Params())
	} else if f, ok := ast.As[ast.ArrowFunction](n); ok {
		p.scope(n.Span(), f.Params())
	} else if c, ok := ast.As[ast.EnumCase](n); ok {
		p.add(c.Name().Span(), tokenEnumMember, modifierDeclaration|modifierReadonly)
	} else if c, ok := ast.As[ast.ClassConst](n); ok {
		for _, item := range c.Items().All() {
			p.add(item.Name().Span(), tokenProperty, modifierDeclaration|modifierReadonly|modifierStatic)
		}
	} else if c, ok := ast.As[ast.Const](n); ok {
		for _, item := range c.Items().All() {
			p.add(item.Name().Span(), tokenVariable, modifierDeclaration|modifierReadonly)
		}
	} else if arg, ok := ast.As[ast.Arg](n); ok && !arg.Name().IsNil() {
		p.add(arg.Name().Span(), tokenParameter, 0)
	} else if l, ok := ast.As[ast.Label](n); ok {
		p.add(l.Name().Span(), tokenLabel, modifierDeclaration)
	} else if g, ok := ast.As[ast.Goto](n); ok {
		p.add(g.Label().Span(), tokenLabel, 0)
	}
}

// words adds what the tokens of the file are by themselves, for a client that does not colour them.
func (p *painter) words() {
	painted := map[uint32]bool{}
	for _, t := range p.found {
		painted[t.span.Start] = true
	}
	for _, t := range lexer.Lex(p.seen.Src, p.seen.Tree.Version) {
		at := ast.Span{Start: t.Start, End: t.End}
		if painted[t.Start] {
			continue
		}
		text := t.Text(p.seen.Src)
		switch t.Kind {
		case token.Whitespace, token.InlineHTML, token.Identifier, token.OpenTag, token.OpenTagWithEcho, token.CloseTag:
			continue
		case token.Comment:
			p.add(at, tokenComment, 0)
		case token.DocComment:
			p.add(at, tokenComment, modifierDocumentation)
		case token.ConstantString, token.EncapsedAndWhitespace:
			p.add(at, tokenString, 0)
		case token.IntegerLiteral, token.FloatLiteral:
			p.add(at, tokenNumber, 0)
		default:
			if _, ok := token.Keyword(strings.ToLower(text)); ok {
				p.add(at, tokenKeyword, 0)
			} else if len(text) > 0 && strings.Contains("+-*/%.=!<>&|^~?:@", text[:1]) {
				p.add(at, tokenOperator, 0)
			}
		}
	}
}

// encode writes the tokens as the protocol has them: each from the one before it, and none over
// the end of a line.
func (p *place) encode(found []semanticToken, wide bool) []uint32 {
	slices.SortStableFunc(found, func(x, y semanticToken) int { return cmp.Compare(x.span.Start, y.span.Start) })
	data := make([]uint32, 0, 5*len(found))
	var line, char, end uint32
	put := func(at ast.Span, t semanticToken) {
		start, stop := p.Position(at.Start), p.Position(at.End)
		length := stop.Character - start.Character
		if stop.Line != start.Line {
			length = p.units(at)
		}
		if start.Line != line {
			char = 0
		}
		data = append(data, start.Line-line, start.Character-char, length, uint32(t.is), uint32(t.modifiers))
		line, char = start.Line, start.Character
	}
	for _, t := range found {
		if t.span.Start < end {
			continue
		}
		end = t.span.End
		text := t.span.Text(p.Src)
		if wide || !strings.Contains(text, "\n") {
			put(t.span, t)
			continue
		}
		at := t.span.Start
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
	paint := &painter{seen: seen, within: within}
	p.Read(func(in session.Declarations) {
		paint.in = in
		ast.Walk(seen.Tree.Program(), paint.enter)
	})
	can := of(p.client.textDocument.SemanticTokens)
	if !can.AugmentsSyntaxTokens {
		paint.words()
	}
	return p.encode(paint.found, can.MultilineTokenSupport), nil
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
	data, err := p.semanticTokens(ast.Span{End: uint32(len(p.Src))})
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
	data, err := p.semanticTokens(ast.Span{End: uint32(len(p.Src))})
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
