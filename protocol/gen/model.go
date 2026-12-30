package main

import "strings"

const (
	kindBase      = "base"
	kindReference = "reference"
	kindArray     = "array"
	kindMap       = "map"
	kindOr        = "or"
	kindTuple     = "tuple"
	kindLiteral   = "literal"
	kindString    = "stringLiteral"

	baseNull = "null"

	aliasAny = "LSPAny"
)

type model struct {
	MetaData      struct{ Version string }
	Requests      []message
	Notifications []message
	Structures    []structure
	Enumerations  []enumeration
	TypeAliases   []alias
}

type message struct {
	Method           string
	TypeName         string
	MessageDirection string
	Params           *typ
	Result           *typ
	PartialResult    *typ
}

type structure struct {
	Name       string
	Properties []property
	Extends    []typ
	Mixins     []typ
}

type property struct {
	Name     string
	Type     typ
	Optional bool
}

type enumeration struct {
	Name   string
	Type   typ
	Values []struct {
		Name  string
		Value any
	}
}

type alias struct {
	Name string
	Type typ
}

// typ is a type of the meta model. Which fields count depends on the kind.
type typ struct {
	Kind    string
	Name    string
	Element *typ
	Items   []typ
	Key     *typ
	// Value is the type of a map's values, the text of a literal, or a literal structure.
	Value any
}

func (t typ) isNull() bool { return t.Kind == kindBase && t.Name == baseNull }

var initialisms = strings.NewReplacer("Uri", "URI")

// exported gives the Go name of a name in the meta model.
func exported(name string) string {
	name = strings.TrimPrefix(name, "_")
	name = initialisms.Replace(strings.ToUpper(name[:1]) + name[1:])
	if name == "Id" || strings.HasSuffix(name, "Id") {
		name = name[:len(name)-1] + "D"
	}
	return name
}
