package server

import (
	"strings"

	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/phpdoc"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/symbols"
	"github.com/stubbedev/phpkit/types"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

// declaration is what a symbol is declared as, in one line of PHP.
type declaration struct {
	text strings.Builder
	// params are where the parameters of a function are in the text.
	params [][2]int
	// result is the type of what the symbol holds or gives.
	result     string
	deprecated bool
	kind       protocol.SymbolKind
}

var modifiers = [...]struct {
	flag symbols.Flags
	word string
}{{symbols.Abstract, "abstract "}, {symbols.Final, "final "}, {symbols.Static, "static "}, {symbols.Readonly, "readonly "}}

func (d *declaration) modifiers(flags symbols.Flags) {
	for _, m := range modifiers {
		if flags&m.flag != 0 {
			d.text.WriteString(m.word)
		}
	}
}

func (d *declaration) names(before string, names []string) {
	if len(names) > 0 {
		d.text.WriteString(before + strings.Join(names, ", "))
	}
}

func (d *declaration) class(k codex.ClassLike) {
	d.deprecated = k.Doc()&codex.Deprecated != 0
	d.kind = classKinds[k.Kind()]
	d.modifiers(k.Flags())
	d.text.WriteString(k.Kind().String() + " " + k.Name())
	if backing := k.Backing(); !backing.IsNil() {
		d.text.WriteString(": " + backing.Describe())
	}
	var above []string
	if parent := k.Parent(); parent != "" {
		above = []string{parent}
	}
	var interfaces []string
	for name := range k.Interfaces() {
		interfaces = append(interfaces, name)
	}
	if k.Kind() == symbols.Interface {
		above, interfaces = interfaces, nil
	}
	d.names(" extends ", above)
	d.names(" implements ", interfaces)
}

func (d *declaration) function(name string, m codex.Member, param func(i int) types.Type, result types.Type) {
	d.deprecated = m.Doc()&codex.Deprecated != 0
	d.text.WriteString("function " + name + "(")
	i := 0
	for p := range m.Params() {
		if i > 0 {
			d.text.WriteString(", ")
		}
		start := d.text.Len()
		if t := param(i); !t.IsNil() {
			d.text.WriteString(t.Describe() + " ")
		}
		flags := p.Flags()
		if flags&symbols.ByRef != 0 {
			d.text.WriteString("&")
		}
		if flags&symbols.Variadic != 0 {
			d.text.WriteString("...")
		}
		d.text.WriteString("$" + p.Name())
		if value := p.Default(); !value.IsNil() && flags&symbols.Variadic == 0 {
			d.text.WriteString(" = " + value.Describe())
		}
		d.params = append(d.params, [2]int{start, d.text.Len()})
		i++
	}
	d.text.WriteString(")")
	d.holds(result)
	if d.result != "" {
		d.text.WriteString(": " + d.result)
	}
}

func (d *declaration) holds(t types.Type) {
	if !t.IsNil() {
		d.result = t.Describe()
	}
}

func (d *declaration) member(look codex.Lookup) {
	m, arena := look.Member(), types.NewArena()
	d.deprecated = m.Doc()&codex.Deprecated != 0
	switch m.Kind() {
	case symbols.Case:
		d.kind = protocol.SymbolKindEnumMember
		d.text.WriteString("case " + look.Name())
		if value := look.ValueType(arena); !value.IsNil() {
			d.holds(value)
			d.text.WriteString(" = " + d.result)
		}
		return
	case symbols.Method:
		d.kind = protocol.SymbolKindMethod
		if strings.EqualFold(look.Name(), "__construct") {
			d.kind = protocol.SymbolKindConstructor
		}
	case symbols.Property:
		d.kind = protocol.SymbolKindProperty
	case symbols.Constant:
		d.kind = protocol.SymbolKindConstant
	}
	d.modifiers(m.Flags() & (symbols.Abstract | symbols.Final))
	d.text.WriteString(look.Visibility().String() + " ")
	d.modifiers(m.Flags() & (symbols.Static | symbols.Readonly))
	switch m.Kind() {
	case symbols.Method:
		d.function(look.Name(), m, func(i int) types.Type { return look.ParamType(arena, i) }, look.Type(arena))
	case symbols.Property:
		d.holds(look.Type(arena))
		if d.result != "" {
			d.text.WriteString(d.result + " ")
		}
		d.text.WriteString("$" + look.Name())
	default:
		d.holds(look.ValueType(arena))
		d.text.WriteString("const " + look.Name() + " = " + d.result)
	}
}

var (
	classKinds = map[symbols.ClassKind]protocol.SymbolKind{
		symbols.Class: protocol.SymbolKindClass, symbols.Interface: protocol.SymbolKindInterface,
		symbols.Trait: protocol.SymbolKindStruct, symbols.Enum: protocol.SymbolKindEnum,
	}
	memberKinds = map[session.SymbolKind]symbols.MemberKind{
		session.SymbolMethod: symbols.Method, session.SymbolProperty: symbols.Property, session.SymbolClassConstant: symbols.Constant,
	}
)

// memberSymbol names a member of a class.
func memberSymbol(class string, kind symbols.MemberKind, name string) session.Symbol {
	of := session.Symbol{Kind: session.SymbolClassConstant, Class: class, Name: name}
	switch kind {
	case symbols.Method:
		of.Kind = session.SymbolMethod
	case symbols.Property:
		of.Kind = session.SymbolProperty
	case symbols.Constant, symbols.Case:
	}
	return of
}

// lookup finds the member that a symbol is.
func lookup(in session.Declarations, of session.Symbol) (codex.Lookup, bool) {
	class, ok := in.Class(of.Class)
	if !ok {
		return codex.Lookup{}, false
	}
	look, ok := class.Member(memberKinds[of.Kind], of.Name)
	if !ok && of.Kind == session.SymbolClassConstant {
		look, ok = class.Case(of.Name)
	}
	return look, ok
}

// describe gives the declaration of a symbol, which for a variable is none.
func describe(in session.Declarations, of session.Symbol) (d *declaration, ok bool) {
	d = &declaration{}
	switch of.Kind {
	case session.SymbolClass:
		class, found := in.Class(of.Name)
		if found {
			d.class(class.Decl())
		}
		return d, found
	case session.SymbolFunction:
		fn, found := in.Function(of.Name)
		if found {
			params := make([]types.Type, 0, fn.NumParams())
			for p := range fn.Params() {
				params = append(params, p.Type())
			}
			d.kind = protocol.SymbolKindFunction
			d.function(fn.Name(), fn, func(i int) types.Type { return params[i] }, fn.Type())
		}
		return d, found
	case session.SymbolConstant:
		c, found := in.Constant(of.Name)
		if found {
			d.kind, d.deprecated = protocol.SymbolKindConstant, c.Doc()&codex.Deprecated != 0
			d.holds(c.Value())
			d.text.WriteString("const " + c.Name() + " = " + d.result)
		}
		return d, found
	case session.SymbolVariable:
		return d, false
	}
	look, found := lookup(in, of)
	if found {
		d.member(look)
	}
	return d, found
}

// offsets gives where the parameters are in the units of a client.
func (d *declaration) offsets(encoding protocol.PositionEncodingKind) []protocol.Offsets {
	label := document.NewText(d.text.String(), encoding)
	out := make([]protocol.Offsets, len(d.params))
	for i, at := range d.params {
		out[i] = protocol.Offsets{label.Position(uint32(at[0])).Character, label.Position(uint32(at[1])).Character}
	}
	return out
}

var tagTitles = map[phpdoc.TagKind]string{
	phpdoc.TagReturn: "Returns", phpdoc.TagThrows: "Throws", phpdoc.TagDeprecated: "Deprecated", phpdoc.TagSince: "Since", phpdoc.TagRemoved: "Removed", phpdoc.TagInternal: "Internal",
}

// documentation writes what docblocks say about a symbol for a person to read.
func (v *view) documentation(of session.Symbol) string {
	found, err := v.Documentation(of)
	if err != nil {
		return ""
	}
	var parts, params []string
	if found.Text != "" {
		parts = append(parts, found.Text)
	}
	for _, tag := range found.Tags {
		title, titled := tagTitles[tag.Kind]
		switch {
		case tag.Kind == phpdoc.TagParam && tag.Text != "":
			params = append(params, "- `$"+tag.About+"` "+tag.Text)
		case titled && (tag.Text != "" || tag.Kind == phpdoc.TagDeprecated):
			parts = append(parts, strings.TrimSpace("**"+title+"** "+tag.Text))
		case tag.Kind == phpdoc.TagOther && tag.Text != "":
			parts = append(parts, "**"+tag.Name+"** "+tag.Text)
		}
	}
	if len(params) > 0 {
		parts = append(parts, strings.Join(params, "\n"))
	}
	return strings.Join(parts, "\n\n")
}
