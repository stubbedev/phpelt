package convert

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/stubbedev/phpelt/coverage/report"
)

func appendInteger(to []byte, n uint64) []byte {
	return append(strconv.AppendUint(append(to, "i:"...), n, 10), ';')
}

func appendText(to []byte, text string) []byte {
	to = append(strconv.AppendInt(append(to, "s:"...), int64(len(text)), 10), `:"`...)
	return append(append(to, text...), `";`...)
}

func appendArray(to []byte, size int) []byte {
	return append(strconv.AppendInt(append(to, "a:"...), int64(size), 10), ":{"...)
}

// serial is a value as PHP serializes it.
type serial struct{ buf []byte }

func (s *serial) raw(text string)         { s.buf = append(s.buf, text...) }
func (s *serial) integer(n uint64)        { s.buf = appendInteger(s.buf, n) }
func (s *serial) text(text string)        { s.buf = appendText(s.buf, text) }
func (s *serial) array(size int)          { s.buf = appendArray(s.buf, size) }
func (s *serial) null()                   { s.raw("N;") }
func (s *serial) close()                  { s.raw("}") }
func (s *serial) pair(k, v string)        { s.text(k); s.text(v) }
func (s *serial) private(of, name string) { s.text("\x00" + of + "\x00" + name) }

func (s *serial) boolean(is bool) {
	if is {
		s.raw("b:1;")
	} else {
		s.raw("b:0;")
	}
}

func (s *serial) flag(of, name string, is bool) {
	s.private(of, name)
	s.boolean(is)
}

func (s *serial) object(class string, size int) {
	s.buf = fmt.Appendf(s.buf, "O:%d:\"%s\":%d:{", len(class), class, size)
}

// key writes the key of an array, which PHP makes a number of where it reads as one.
func (s *serial) key(text string) {
	if n, err := strconv.ParseInt(text, 10, 64); err == nil && strconv.FormatInt(n, 10) == text {
		s.raw("i:" + text + ";")
		return
	}
	s.text(text)
}

// pieces is a value with hits in it, for which the numbers of the tests are not known yet: the size
// of a text, the text, how many hits follow, and those.
type pieces struct {
	serial
	done []byte
}

func (p *pieces) reset() { p.buf, p.done = p.buf[:0], p.done[:0] }

func (p *pieces) hits(tests report.Hits) {
	p.array(len(tests))
	p.cut(tests)
	p.close()
}

func (p *pieces) cut(tests report.Hits) {
	p.done = binary.AppendUvarint(p.done, uint64(len(p.buf)))
	p.done = append(p.done, p.buf...)
	p.done = binary.AppendUvarint(p.done, uint64(len(tests)))
	for _, test := range tests {
		p.done = binary.AppendUvarint(p.done, uint64(test))
	}
	p.buf = p.buf[:0]
}

// end gives all of it, or nothing where there is none.
func (p *pieces) end() []byte {
	if len(p.buf) > 0 {
		p.cut(nil)
	}
	return p.done
}

// php writes a serialized value.
type php struct {
	serial
	to  io.Writer
	hit func(to []byte, i int, test uint32) []byte
	err error
}

const errAside = "reading what was put aside: %w"

// enough is how much is written at a time.
const enough = 1 << 16

// spill writes what there is, once it is enough to be worth it.
func (p *php) spill() {
	if len(p.buf) >= enough {
		p.err = p.flush()
	}
}

func (p *php) flush() error {
	if p.err == nil {
		_, p.err = p.to.Write(p.buf)
	}
	p.buf = p.buf[:0]
	return p.err
}

// pieces writes a value that was put aside.
func (p *php) pieces(from *bufio.Reader) {
	for p.err == nil {
		size, err := binary.ReadUvarint(from)
		if errors.Is(err, io.EOF) {
			return
		}
		at := len(p.buf)
		if err == nil {
			p.buf = append(p.buf, make([]byte, size)...)
			_, err = io.ReadFull(from, p.buf[at:])
		}
		var tests, test uint64
		if err == nil {
			tests, err = binary.ReadUvarint(from)
		}
		for i := 0; err == nil && i < int(tests); i++ {
			if test, err = binary.ReadUvarint(from); err == nil {
				p.buf = p.hit(p.buf, i, uint32(test))
			}
		}
		if err != nil {
			p.err = fmt.Errorf(errAside, err)
			return
		}
		p.spill()
	}
}
