package main

import (
	"encoding/json/v2"
	"fmt"
	"slices"
	"strings"
)

var baseTypes = map[string]string{
	"string": "string", "integer": "int32", "uinteger": "uint32", "decimal": "float64", "boolean": "bool",
	"DocumentUri": "DocumentURI", "URI": "URI",
}

// boxes are the base types as arms of a union, which need methods.
var boxes = map[string]string{"string": "String", "integer": "Integer", "boolean": "Boolean", "URI": "URI"}

// jsonKinds are the first characters of a value of a base type.
var jsonKinds = map[string]string{"string": `"`, "URI": `"`, "integer": "0", "uinteger": "0", "boolean": "t"}

const (
	objectKind = "{"
	arrayKind  = "["

	emptyObject = "EmptyObject"
	pairName    = "Offsets"
)

type goType struct {
	name string
	// union tells that the type is an interface, which is absent as nil.
	union bool
	// list tells that the type is a slice or a map.
	list bool
	// structure tells that an optional value is a pointer.
	structure bool
}

type arm struct {
	name string
	// target is the name without a pointer.
	target   string
	pointer  bool
	kind     string
	required []string
	known    []string
	literals map[string]string
	// element is what the items of an array are.
	element *arm
}

type union struct {
	name string
	arms []arm
}

type generator struct {
	model      model
	structures map[string]structure
	enums      map[string]enumeration
	aliases    map[string]alias

	unions  map[string]*union
	order   []*union
	renamed map[string]string
	slices  map[string]string
	kinds   map[string]string
}

func newGenerator(m model) *generator {
	g := &generator{
		model: m, structures: map[string]structure{}, enums: map[string]enumeration{}, aliases: map[string]alias{},
		unions: map[string]*union{}, renamed: map[string]string{}, slices: map[string]string{}, kinds: map[string]string{},
	}
	for _, s := range m.Structures {
		g.structures[s.Name] = s
	}
	for _, e := range m.Enumerations {
		g.enums[e.Name] = e
	}
	for _, a := range m.TypeAliases {
		g.aliases[a.Name] = a
	}
	return g
}

// properties gives those of a structure with what it extends, its own first.
func (g *generator) properties(s structure) []property {
	all := slices.Clone(s.Properties)
	for _, from := range slices.Concat(s.Extends, s.Mixins) {
		for _, p := range g.properties(g.structures[from.Name]) {
			if !slices.ContainsFunc(all, func(q property) bool { return q.Name == p.Name }) {
				all = append(all, p)
			}
		}
	}
	return all
}

// flat gives the arms of a union without null, those of nested unions among them.
func (g *generator) flat(t typ) (arms []typ, nullable bool) {
	if t.Kind == kindReference && t.Name != aliasAny {
		if a, ok := g.aliases[t.Name]; ok && a.Type.Kind == kindOr {
			t = a.Type
		}
	}
	if t.Kind != kindOr {
		return []typ{t}, false
	}
	for _, item := range t.Items {
		if item.isNull() {
			nullable = true
			continue
		}
		more, null := g.flat(item)
		nullable = nullable || null
		for _, a := range more {
			if !slices.ContainsFunc(arms, func(b typ) bool { return key(a) == key(b) }) {
				arms = append(arms, a)
			}
		}
	}
	return arms, nullable
}

func key(t typ) string {
	text, err := json.Marshal(t, json.Deterministic(true))
	if err != nil {
		panic(err)
	}
	return string(text)
}

// goType gives the Go type of a type that is found at a place, whose name a new type gets.
func (g *generator) goType(t typ, place string) goType {
	switch t.Kind {
	case kindBase:
		return goType{name: must(baseTypes, t.Name)}
	case kindReference:
		return g.reference(t)
	case kindArray:
		return goType{name: "[]" + g.goType(*t.Element, singular(place)).name, list: true}
	case kindMap:
		var value typ
		remarshal(t.Value, &value)
		return goType{name: "map[" + g.goType(*t.Key, place).name + "]" + g.goType(value, singular(place)).name, list: true}
	case kindString:
		name := place
		g.kinds[name] = t.Value.(string)
		return goType{name: name}
	case kindTuple:
		return goType{name: pairName}
	case kindLiteral:
		return goType{name: emptyObject, structure: true}
	case kindOr:
		return g.or(t, place)
	}
	panic(fmt.Sprintf("%s: no Go type for the kind %s", place, t.Kind))
}

func (g *generator) reference(t typ) goType {
	name := exported(t.Name)
	a, ok := g.aliases[t.Name]
	switch {
	case t.Name == aliasAny:
		return goType{name: name, list: true}
	case !ok:
		_, enum := g.enums[t.Name]
		return goType{name: name, structure: !enum}
	case a.Type.Kind == kindOr:
		return g.or(a.Type, name)
	}
	of := g.goType(a.Type, name)
	of.name = name
	return of
}

func (g *generator) or(t typ, place string) goType {
	arms, nullable := g.flat(t)
	if len(arms) == 1 {
		of := g.goType(arms[0], place)
		if nullable && !of.list && !of.union {
			of.name, of.list = "*"+of.name, true
		}
		return of
	}
	keys := make([]string, len(arms))
	for i, a := range arms {
		keys[i] = key(g.resolved(a))
	}
	slices.Sort(keys)
	id := strings.Join(keys, "|")
	if u, ok := g.unions[id]; ok {
		if u.name != place {
			g.renamed[place] = u.name
		}
		return goType{name: place, union: true}
	}
	u := &union{name: place}
	g.unions[id] = u
	g.order = append(g.order, u)
	for _, a := range arms {
		u.arms = append(u.arms, g.arm(a, place))
	}
	return goType{name: place, union: true}
}

// resolved replaces the names that stand for another structure.
func (g *generator) resolved(t typ) typ {
	if a, ok := g.aliases[t.Name]; ok && t.Kind == kindReference && a.Type.Kind == kindReference {
		return g.resolved(a.Type)
	}
	if t.Kind == kindArray {
		element := g.resolved(*t.Element)
		t.Element = &element
	}
	return t
}

func (g *generator) arm(t typ, place string) arm {
	t = g.resolved(t)
	switch t.Kind {
	case kindBase:
		name := must(boxes, t.Name)
		return arm{name: name, target: name, kind: must(jsonKinds, t.Name)}
	case kindArray:
		element := g.goType(*t.Element, singular(place)).name
		name := plural(exported(element))
		g.slices[name] = element
		of := arm{name: name, target: name, kind: arrayKind}
		if t.Element.Kind == kindReference && !g.isUnion(*t.Element) {
			item := g.arm(*t.Element, place)
			of.element = &item
		}
		return of
	case kindTuple:
		return arm{name: pairName, target: pairName, kind: arrayKind}
	case kindLiteral:
		return arm{name: "*" + emptyObject, target: emptyObject, pointer: true, kind: objectKind}
	case kindReference:
		return g.referenceArm(t)
	}
	panic(fmt.Sprintf("%s: no arm for the kind %s", place, t.Kind))
}

func (g *generator) isUnion(t typ) bool {
	arms, _ := g.flat(t)
	return len(arms) > 1
}

func (g *generator) referenceArm(t typ) arm {
	name := exported(t.Name)
	if e, ok := g.enums[t.Name]; ok {
		return arm{name: name, target: name, kind: must(jsonKinds, e.Type.Name)}
	}
	if a, ok := g.aliases[t.Name]; ok {
		return arm{name: name, target: name, kind: must(jsonKinds, a.Type.Name)}
	}
	of := arm{name: "*" + name, target: name, pointer: true, kind: objectKind, literals: map[string]string{}}
	for _, p := range g.properties(g.structures[t.Name]) {
		of.known = append(of.known, p.Name)
		if !p.Optional {
			of.required = append(of.required, p.Name)
		}
		if p.Type.Kind == kindString {
			of.literals[p.Name] = p.Type.Value.(string)
		}
	}
	return of
}

func singular(name string) string {
	if s, ok := strings.CutSuffix(name, "s"); ok {
		return s
	}
	return name + "Item"
}

func plural(name string) string { return name + "s" }

func must(names map[string]string, name string) string {
	found, ok := names[name]
	if !ok {
		panic("no Go type for " + name)
	}
	return found
}

func remarshal(from any, to *typ) {
	text, err := json.Marshal(from)
	if err == nil {
		err = json.Unmarshal(text, to, json.MatchCaseInsensitiveNames(true))
	}
	if err != nil {
		panic(err)
	}
}
