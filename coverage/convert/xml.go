package convert

import (
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

const (
	xmlStart = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
	// xmlStreamStart is how what PHP's XMLWriter writes begins.
	xmlStreamStart = "<?xml version=\"1.0\"?>\n"

	tagCoverage = "coverage"
	tagPackage  = "package"
	tagClass    = "class"
	tagLine     = "line"

	attrName       = "name"
	attrPath       = "path"
	attrCount      = "count"
	attrSignature  = "signature"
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

// dialect is how a writer of XML shows what is not plain text.
type dialect uint8

const (
	// strict gives an error for what XML cannot hold.
	strict dialect = iota
	// document writes as PHP's DOM does, and stream as its XMLWriter.
	document
	stream
)

// xml writes elements, each on its own line.
type xml struct {
	buf   []byte
	depth int
	as    dialect
	// bare tells that nothing is in the element that was opened last.
	bare bool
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
	x.bare = false
	x.indent()
	x.buf = append(append(x.buf, '<'), name...)
	for _, a := range attributes {
		x.buf = append(append(append(x.buf, ' '), a.name...), `="`...)
		x.value(x.legible(a.value))
		x.buf = append(x.buf, '"')
	}
}

func (x *xml) open(name string, attributes ...attribute) {
	x.tag(name, attributes)
	x.buf = append(x.buf, ">\n"...)
	x.depth++
	x.bare = true
}

func (x *xml) empty(name string, attributes ...attribute) {
	x.tag(name, attributes)
	x.buf = append(x.buf, "/>\n"...)
}

// flush writes what there is.
func (x *xml) flush(to io.Writer) error {
	if x.err != nil {
		return x.err
	}
	_, err := to.Write(x.buf)
	x.buf, x.bare = x.buf[:0], false
	return err
}

// spill is flush once there is enough for it to be worth it.
func (x *xml) spill(to io.Writer) error {
	if len(x.buf) < enough {
		return nil
	}
	return x.flush(to)
}

func (x *xml) close(name string) {
	x.depth--
	if x.bare && x.as != strict {
		x.bare = false
		x.buf = append(x.buf[:len(x.buf)-len(">\n")], "/>\n"...)
		return
	}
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
			if x.as == strict {
				x.buf = append(x.buf, "&apos;"...)
			} else {
				x.buf = append(x.buf, '\'')
			}
		case '\t':
			x.buf = append(x.buf, "&#9;"...)
		case '\n':
			x.buf = append(x.buf, "&#10;"...)
		default:
			if x.as == stream && r >= utf8.RuneSelf && allowed(r) {
				x.buf = fmt.Appendf(x.buf, "&#x%X;", r)
			} else {
				x.rune(r, text)
			}
		}
	}
}

// text writes an element with nothing but text in it.
func (x *xml) text(name, text string, attributes ...attribute) {
	x.tag(name, attributes)
	if text == "" && x.as != strict {
		x.buf = append(x.buf, "/>\n"...)
		return
	}
	x.buf = append(x.buf, '>')
	for _, r := range x.legible(text) {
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

// allowed tells whether XML 1.0 can hold a character.
func allowed(r rune) bool {
	return (r >= ' ' || r == '\t' || r == '\n' || r == '\r') && r != 0xFFFE && r != 0xFFFF
}

func (x *xml) rune(r rune, of string) {
	if allowed(r) {
		x.buf = utf8.AppendRune(x.buf, r)
		return
	}
	if x.as != strict {
		x.buf = append(x.buf, "&#xFFFD;"...)
		return
	}
	if x.err == nil {
		x.err = fmt.Errorf("%q cannot be written as XML 1.0, which does not allow the character U+%04X", of, r)
	}
}

// legible gives a text as php-code-coverage shows it, for the dialects of PHP.
func (x *xml) legible(text string) string {
	if x.as == strict {
		return text
	}
	return legible(text)
}

// windows1252 are the characters from 0x80 on in which the encoding is not that of Latin-1.
var windows1252 = [...]rune{
	0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
	0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178,
}

// legible gives a text that is not UTF-8 as if it were in Windows-1252, or else in Latin-1, as
// php-code-coverage does with the names in its reports.
func legible(text string) string {
	if utf8.ValidString(text) {
		return text
	}
	of := func(b byte) rune {
		if at := int(b) - utf8.RuneSelf; at >= 0 && at < len(windows1252) {
			return windows1252[at]
		}
		return rune(b)
	}
	latin := false
	for i := range len(text) {
		latin = latin || of(text[i]) == 0 && text[i] != 0
	}
	out := make([]byte, 0, len(text)+len(text)/2)
	for i := range len(text) {
		r := of(text[i])
		if latin {
			r = rune(text[i])
		}
		out = utf8.AppendRune(out, r)
	}
	return string(out)
}
