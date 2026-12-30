package report

import (
	"bytes"
	"encoding/json/jsontext"
	"fmt"
	"slices"
)

// cursor goes through a JSON value that is known to be well formed, so it looks only for what it
// expects and never past the end.
type cursor struct {
	src []byte
	at  int
}

func (c *cursor) peek() byte {
	for {
		switch b := c.src[c.at]; b {
		case ' ', '\t', '\r', '\n':
			c.at++
		default:
			return b
		}
	}
}

// open enters an object or array, which begins with a byte.
func (c *cursor) open(with byte) error {
	if c.peek() != with {
		return fmt.Errorf("%s where %c should be", c.found(), with)
	}
	c.at++
	return nil
}

// more goes to the next part of an object or array, or leaves it at its end.
func (c *cursor) more(end byte) bool {
	switch c.peek() {
	case end:
		c.at++
		return false
	case ',':
		c.at++
	}
	return true
}

// found gives the start of what is next, for a message.
func (c *cursor) found() string {
	c.peek()
	const most = 20
	rest := c.src[c.at:]
	return string(rest[:min(len(rest), most)])
}

// quoted gives the string that is next, with its quotes and escapes.
func (c *cursor) quoted() ([]byte, error) {
	if c.peek() != '"' {
		return nil, fmt.Errorf("%s where a string should be", c.found())
	}
	from := c.at
	for c.at++; c.src[c.at] != '"'; c.at++ {
		if c.src[c.at] == '\\' {
			c.at++
		}
	}
	c.at++
	return c.src[from:c.at], nil
}

func unquote(dst, quoted []byte) ([]byte, error) {
	if bytes.IndexByte(quoted, '\\') < 0 {
		return append(dst, quoted[1:len(quoted)-1]...), nil
	}
	return jsontext.AppendUnquote(dst, quoted)
}

func (c *cursor) text() (string, error) {
	quoted, err := c.quoted()
	if err != nil {
		return "", err
	}
	text, err := unquote(nil, quoted)
	return string(text), err
}

func (c *cursor) number() (uint32, error) {
	c.peek()
	from := c.at
	for c.at < len(c.src) {
		switch c.src[c.at] {
		case ' ', '\t', '\r', '\n', ',', ']', '}':
		default:
			c.at++
			continue
		}
		break
	}
	n, sound := parseNumber(c.src[from:c.at])
	if !sound {
		return 0, fmt.Errorf("%q is no number from 0 to 4294967295", c.src[from:c.at])
	}
	return n, nil
}

// literal goes past a word if it is next.
func (c *cursor) literal(word string) bool {
	c.peek()
	found := bytes.HasPrefix(c.src[c.at:], []byte(word))
	if found {
		c.at += len(word)
	}
	return found
}

func (c *cursor) null() bool { return c.literal("null") }

func (c *cursor) flag() (bool, error) {
	switch {
	case c.literal("true"):
		return true, nil
	case c.literal("false"):
		return false, nil
	}
	return false, fmt.Errorf("%s where true or false should be", c.found())
}

// word reads one of the names of a closed set and gives its position.
func (c *cursor) word(of []string) (int, error) {
	quoted, err := c.quoted()
	if err != nil {
		return 0, err
	}
	i := position(of, quoted)
	if i < 0 {
		return 0, fmt.Errorf("%s is none of %v", quoted, of)
	}
	return i, nil
}

func position(of []string, quoted []byte) int {
	if bytes.IndexByte(quoted, '\\') >= 0 {
		text, err := unquote(nil, quoted)
		if err != nil {
			return -1
		}
		return slices.Index(of, string(text))
	}
	return slices.IndexFunc(of, func(name string) bool { return name == string(quoted[1:len(quoted)-1]) })
}

// name reads the name of a member, up to its value.
func (c *cursor) name() ([]byte, error) {
	quoted, err := c.quoted()
	if err == nil {
		c.peek()
		c.at++
	}
	return quoted, err
}

// members are the names that an object has, and how many of the last ones it may leave out.
type members struct {
	names    []string
	optional int
}

// object reads an object that has each of its members once, in any order.
func (c *cursor) object(of members, read func(member int) error) error {
	if err := c.open('{'); err != nil {
		return err
	}
	seen := uint(0)
	for c.more('}') {
		quoted, err := c.name()
		if err != nil {
			return err
		}
		i := position(of.names, quoted)
		switch {
		case i < 0:
			return fmt.Errorf("the member %s is not known", quoted)
		case seen&(1<<i) != 0:
			return fmt.Errorf("the member %s is there twice", quoted)
		}
		seen |= 1 << i
		if err := read(i); err != nil {
			return fmt.Errorf("%s: %w", of.names[i], err)
		}
	}
	for i, name := range of.names[:len(of.names)-of.optional] {
		if seen&(1<<i) == 0 {
			return fmt.Errorf("the member %q is missing", name)
		}
	}
	return nil
}

// array reads each element of an array.
func (c *cursor) array(read func() error) error {
	if err := c.open('['); err != nil {
		return err
	}
	for c.more(']') {
		if err := read(); err != nil {
			return err
		}
	}
	return nil
}

// optional reads a value that may be null.
func optional[T any](c *cursor, read func() (T, error)) (*T, error) {
	if c.null() {
		return nil, nil
	}
	v, err := read()
	return &v, err
}
