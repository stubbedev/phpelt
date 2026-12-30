package server

import (
	"strings"

	"github.com/stubbedev/phpkit/phpdoc"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/signature"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

var symbolKinds = map[signature.Kind]protocol.SymbolKind{
	signature.Class: protocol.SymbolKindClass, signature.Interface: protocol.SymbolKindInterface,
	signature.Trait: protocol.SymbolKindStruct, signature.Enum: protocol.SymbolKindEnum,
	signature.Function: protocol.SymbolKindFunction, signature.Constant: protocol.SymbolKindConstant,
	signature.Method: protocol.SymbolKindMethod, signature.Constructor: protocol.SymbolKindConstructor,
	signature.Property: protocol.SymbolKindProperty, signature.ClassConstant: protocol.SymbolKindConstant,
	signature.EnumCase: protocol.SymbolKindEnumMember,
}

// offsets gives where the parameters are in the units of a client.
func offsets(of signature.Signature, encoding protocol.PositionEncodingKind) []protocol.Offsets {
	label := document.NewText(of.Text, encoding)
	out := make([]protocol.Offsets, len(of.Params))
	for i, at := range of.Params {
		out[i] = protocol.Offsets{label.Position(at.Start).Character, label.Position(at.End).Character}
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
