package convert

import (
	"fmt"
	"strconv"
	"unicode/utf8"
)

const (
	xmlStart = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"

	tagCoverage = "coverage"
	tagPackage  = "package"
	tagClass    = "class"
	tagLine     = "line"

	attrName       = "name"
	attrComplexity = "complexity"
	attrTimestamp  = "timestamp"

	// A report says neither when it was made nor how complex the code is, which these formats ask for.
	noTimestamp  = "0"
	noComplexity = "0"

	entityAmpersand = "&amp;"
	entityLess      = "&lt;"
	entityGreater   = "&gt;"
	entityQuote     = "&quot;"
)

// xml writes elements, each on its own line.
type xml struct {
	buf   []byte
	depth int
	// err is the first text that XML cannot hold.
	err error
}

type attribute struct{ name, value string }

func count(name string, n int) attribute { return attribute{name, strconv.Itoa(n)} }

func (x *xml) indent() {
	for range x.depth {
		x.buf = append(x.buf, "  "...)
	}
}

func (x *xml) tag(name string, attributes []attribute) {
	x.indent()
	x.buf = append(append(x.buf, '<'), name...)
	for _, a := range attributes {
		x.buf = append(append(append(x.buf, ' '), a.name...), `="`...)
		x.value(a.value)
		x.buf = append(x.buf, '"')
	}
}

func (x *xml) open(name string, attributes ...attribute) {
	x.tag(name, attributes)
	x.buf = append(x.buf, ">\n"...)
	x.depth++
}

func (x *xml) empty(name string, attributes ...attribute) {
	x.tag(name, attributes)
	x.buf = append(x.buf, "/>\n"...)
}

func (x *xml) close(name string) {
	x.depth--
	x.indent()
	x.buf = append(append(append(x.buf, "</"...), name...), ">\n"...)
}

// value writes the text of an attribute.
func (x *xml) value(text string) {
	for _, r := range text {
		if entity := entityOf(r); entity != "" {
			x.buf = append(x.buf, entity...)
			continue
		}
		switch r {
		case '"':
			x.buf = append(x.buf, entityQuote...)
		case '\'':
			x.buf = append(x.buf, "&apos;"...)
		case '\t':
			x.buf = append(x.buf, "&#9;"...)
		case '\n':
			x.buf = append(x.buf, "&#10;"...)
		default:
			x.rune(r, text)
		}
	}
}

// text writes an element with nothing but text in it.
func (x *xml) text(name, text string) {
	x.indent()
	x.buf = append(append(append(x.buf, '<'), name...), '>')
	for _, r := range text {
		if entity := entityOf(r); entity != "" {
			x.buf = append(x.buf, entity...)
		} else {
			x.rune(r, text)
		}
	}
	x.buf = append(append(append(x.buf, "</"...), name...), ">\n"...)
}

func entityOf(r rune) string {
	switch r {
	case '&':
		return entityAmpersand
	case '<':
		return entityLess
	case '>':
		return entityGreater
	case '\r':
		return "&#13;"
	}
	return ""
}

func (x *xml) rune(r rune, of string) {
	if r < ' ' && r != '\t' && r != '\n' || r == 0xFFFE || r == 0xFFFF {
		if x.err == nil {
			x.err = fmt.Errorf("%q cannot be written as XML 1.0, which does not allow the character U+%04X", of, r)
		}
		return
	}
	x.buf = utf8.AppendRune(x.buf, r)
}
