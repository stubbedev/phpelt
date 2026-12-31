package report

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
)

// KeyKind is what kind of function a key names.
type KeyKind uint8

const (
	// MainKey is the code of a file outside every function.
	MainKey KeyKind = iota
	FunctionKey
	MethodKey
	HookKey
	// ClosureKey is a closure or an arrow function, which compiled code does not tell apart.
	ClosureKey
)

const (
	mainPrefix      = "{main}@"
	closurePrefix   = "{closure}@"
	anonymousPrefix = "class@anonymous@"
	scope           = "::"
	sigil           = "$"
	namespaceMark   = `\`
	hookGet         = "get"
	hookSet         = "set"
)

// Place is where something without a name is declared, and its rank among those of the same lines.
type Place struct {
	file                string
	start, end, ordinal uint32
}

func (p Place) compare(other Place) int {
	return cmp.Or(strings.Compare(p.file, other.file), cmp.Compare(p.start, other.start), cmp.Compare(p.end, other.end), cmp.Compare(p.ordinal, other.ordinal))
}

// String gives the lines and the rank, but not the file.
func (p Place) String() string {
	lines := fmt.Sprintf("%d-%d", p.start, p.end)
	if p.ordinal > 0 {
		lines += fmt.Sprintf("#%d", p.ordinal)
	}
	return lines
}

// Class is a class as the key of a member names it. Classes are the same when they are equal, and
// the zero value is no class.
type Class struct {
	text string
	// at is where an anonymous class is.
	at Place
}

func (c Class) String() string { return c.text }

// Named tells whether the class has a name.
func (c Class) Named() bool { return c.text != "" && c.at.file == "" }

// Place gives where an anonymous class is.
func (c Class) Place() (Place, bool) { return c.at, c.at.file != "" }

// Compare orders classes: those with a name first.
func (c Class) Compare(other Class) int {
	if c.at.file != "" && other.at.file != "" {
		return c.at.compare(other.at)
	}
	return cmp.Or(strings.Compare(c.at.file, other.at.file), strings.Compare(c.text, other.text))
}

// Key names a function of a file, the same in every run.
type Key struct {
	text string
	kind KeyKind
	// class is that of a method or hook.
	class Class
	// member is what the class has: the name of a method, or $property::get.
	member string
	// at is the place of a closure.
	at Place
}

func (k Key) String() string { return k.text }

// Kind tells what the key names.
func (k Key) Kind() KeyKind { return k.kind }

// Place gives where a closure is.
func (k Key) Place() (Place, bool) { return k.at, k.kind == ClosureKey }

// Class gives the class that a method or hook is of.
func (k Key) Class() Class { return k.class }

// Member gives the name of a function within its class, and the whole key of one without a class.
func (k Key) Member() string {
	if k.member == "" {
		return k.text
	}
	return k.member
}

// Hooked gives the property that a hook is of, without its $.
func (k Key) Hooked() (property string, is bool) {
	if k.kind != HookKey {
		return "", false
	}
	property, _, _ = strings.CutLast(k.member, scope)
	return property[len(sigil):], true
}

func (k Key) compare(other Key) int {
	if order := cmp.Compare(k.kind, other.kind); order != 0 {
		return order
	}
	switch k.kind {
	case MethodKey:
		return cmp.Or(k.class.Compare(other.class), strings.Compare(k.member, other.member))
	case HookKey:
		property, hook, _ := strings.CutLast(k.member, scope)
		theirs, last, _ := strings.CutLast(other.member, scope)
		return cmp.Or(k.class.Compare(other.class), strings.Compare(property, theirs), strings.Compare(hook, last))
	case ClosureKey:
		return k.at.compare(other.at)
	case MainKey, FunctionKey:
	}
	return strings.Compare(k.text, other.text)
}

// file gives the file that the key names, if it names one.
func (k Key) file() string {
	if k.kind == MainKey {
		return k.text[len(mainPrefix):]
	}
	return cmp.Or(k.at.file, k.class.at.file)
}

var (
	errKeyName  = errors.New("a name in it is none that PHP allows")
	errKeyPlace = errors.New("its place is not <file>:<start>-<end>, or that and #<rank>")
)

func parseKey(text string) (Key, error) {
	k, err := parseKeyParts(text)
	if err == nil && !canonical(text) {
		err = errors.New("it is not escaped as it should be")
	}
	if err != nil {
		return Key{}, fmt.Errorf("%q names no function: %w", text, err)
	}
	return k, nil
}

func parseKeyParts(text string) (k Key, err error) {
	k.text = text
	if file, found := strings.CutPrefix(text, mainPrefix); found {
		if file == "" {
			return k, errKeyPlace
		}
		return k, nil
	}
	if at, found := strings.CutPrefix(text, closurePrefix); found {
		k.kind = ClosureKey
		k.at, err = parsePlace(at)
		return k, err
	}
	owner, member, found := strings.CutLast(text, scope)
	if !found {
		k.kind = FunctionKey
		return k, checkName(text)
	}
	k.kind, k.member = MethodKey, member
	if class, property, found := strings.CutLast(owner, scope); found && (member == hookGet || member == hookSet) {
		if name, is := strings.CutPrefix(property, sigil); is && identifier(name) {
			k.kind, k.member, owner = HookKey, text[len(class)+len(scope):], class
		}
	}
	if k.kind == MethodKey && !identifier(member) {
		return k, errKeyName
	}
	k.class.text = owner
	if at, found := strings.CutPrefix(owner, anonymousPrefix); found {
		k.class.at, err = parsePlace(at)
		return k, err
	}
	return k, checkName(owner)
}

func parsePlace(text string) (at Place, err error) {
	file, lines, located := strings.CutLast(text, ":")
	lines, rank, ranked := strings.Cut(lines, "#")
	start, end, spanned := strings.Cut(lines, "-")
	var sound [3]bool
	at.file = file
	at.start, sound[0] = parseNumber([]byte(start))
	at.end, sound[1] = parseNumber([]byte(end))
	at.ordinal, sound[2] = parseNumber([]byte(rank))
	if file == "" || !located || !spanned || !sound[0] || !sound[1] || at.start == 0 || at.end < at.start ||
		ranked && (!sound[2] || at.ordinal == 0) {
		return at, errKeyPlace
	}
	return at, nil
}

func checkName(text string) error {
	for part := range strings.SplitSeq(text, namespaceMark) {
		if !identifier(part) {
			return errKeyName
		}
	}
	return nil
}

func identifier(name string) bool {
	name = Bytes(name)
	for i := range len(name) {
		c := name[i]
		letter := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return name != ""
}

// Lines are the first and last line of something without a name, and its rank among those of the
// same lines.
type Lines struct{ First, Last, Rank uint32 }

// Named is what tells the functions of a file apart.
type Named struct {
	Kind KeyKind
	// Class is that of a method or a hook, or empty where it is an anonymous one at Made.
	Class string
	Made  Lines
	// Name is that of a function or method, or of the property of a hook.
	Name string
	Hook string
	// At is the place of a closure.
	At Lines
}

// KeyOf gives the key that a function has in the report of a file.
func KeyOf(path string, of Named) (Key, error) {
	text := ""
	switch of.Kind {
	case MainKey:
		text = mainPrefix + path
	case FunctionKey:
		text = escape(of.Name)
	case MethodKey:
		text = classText(path, of) + scope + escape(of.Name)
	case HookKey:
		text = classText(path, of) + scope + sigil + escape(of.Name) + scope + of.Hook
	case ClosureKey:
		text = closurePrefix + placeText(path, of.At)
	}
	return parseKey(text)
}

func classText(path string, of Named) string {
	if of.Class != "" {
		return escape(of.Class)
	}
	return anonymousPrefix + placeText(path, of.Made)
}

func placeText(path string, at Lines) string {
	return path + ":" + Place{start: at.First, end: at.Last, ordinal: at.Rank}.String()
}
