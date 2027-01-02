package report

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
)

// Reader reads a report file by file.
type Reader struct {
	in      *jsontext.Decoder
	version Version
	header  Header
	// last is the path of the file before.
	last string
	done bool
}

// Entry is the file of a report before it is decoded. Reading into an entry again reuses its memory.
type Entry struct {
	path string
	raw  []byte
	// end is where it ends in the report.
	end int64
}

// Path gives the path of the file as the report has it.
func (e *Entry) Path() string { return e.path }

func (e *Entry) extent() extent {
	return extent{e.end - int64(len(e.raw)), int64(len(e.raw))}
}

// Open reads the start of a report, up to its files.
func Open(from io.Reader) (*Reader, error) {
	r := &Reader{in: jsontext.NewDecoder(from, jsontext.AllowDuplicateNames(true))}
	if err := r.enter('{'); err != nil {
		return nil, err
	}
	var schema string
	for _, member := range []struct {
		name string
		read func(c *cursor) error
	}{
		{memberSchema, func(c *cursor) (err error) { schema, err = c.text(); return err }},
		{memberGenerator, func(c *cursor) (err error) { r.header.Generator, err = c.generator(); return err }},
		{memberSettings, func(c *cursor) (err error) { r.header.Settings, err = c.settings(); return err }},
		{memberPaths, func(c *cursor) (err error) { r.header.Base, err = c.base(); return err }},
	} {
		if err := r.member(member.name); err != nil {
			return nil, err
		}
		if err := r.value(member.read); err != nil {
			return nil, fmt.Errorf("%s: %w", member.name, err)
		}
		if member.name == memberSchema {
			var err error
			if r.version, err = parseVersion(schema); err != nil {
				return nil, err
			}
		}
	}
	if err := r.tests(); err != nil {
		return nil, err
	}
	if err := r.member(memberFiles); err != nil {
		return nil, err
	}
	return r, r.enter('{')
}

// Version gives the version that the report is in.
func (r *Reader) Version() Version { return r.version }

// Header gives what the report says before its files.
func (r *Reader) Header() Header { return r.header }

func (r *Reader) enter(with jsontext.Kind) error {
	if kind := r.in.PeekKind(); kind != with && kind != 0 {
		return fmt.Errorf("%s at byte %d where %s should be", kind, r.in.InputOffset(), with)
	}
	_, err := r.in.ReadToken()
	return err
}

func (r *Reader) value(read func(c *cursor) error) error {
	raw, err := r.in.ReadValue()
	if err != nil {
		return err
	}
	return read(&cursor{src: raw})
}

// member goes to the value of a member, which has its fixed place.
func (r *Reader) member(name string) error {
	if r.in.PeekKind() == '}' {
		return fmt.Errorf("the member %q is missing", name)
	}
	return r.value(func(c *cursor) error {
		if found, err := c.text(); err != nil || found != name {
			return errors.Join(fmt.Errorf("the member %q where %q should be", found, name), err)
		}
		return nil
	})
}

func (r *Reader) tests() error {
	if err := r.member(memberTests); err != nil {
		return err
	}
	if err := r.enter('['); err != nil {
		return err
	}
	for r.in.PeekKind() != ']' {
		err := r.value(func(c *cursor) error {
			s, err := c.subject(r.version)
			if err != nil {
				return err
			}
			return r.header.Tests.add(s)
		})
		if err != nil {
			return fmt.Errorf("%s: %w", memberTests, err)
		}
	}
	return r.enter(']')
}

// Next reads the next file into an entry, and tells whether there was one. At the end it checks that
// nothing follows.
func (r *Reader) Next(e *Entry) (bool, error) {
	if r.done {
		return false, nil
	}
	if r.in.PeekKind() == '}' {
		r.done = true
		return false, r.end()
	}
	err := r.value(func(c *cursor) (err error) {
		e.path, err = c.text()
		return err
	})
	if err != nil {
		return false, fmt.Errorf("%s: %w", memberFiles, err)
	}
	if err := r.header.Base.check(e.path); err != nil {
		return false, err
	}
	if r.last != "" && e.path <= r.last {
		return false, fmt.Errorf("the file %q does not come before %q", r.last, e.path)
	}
	r.last = e.path
	raw, err := r.in.ReadValue()
	if err != nil {
		return false, fmt.Errorf("%s: %w", e.path, err)
	}
	e.raw, e.end = append(e.raw[:0], raw...), r.in.InputOffset()
	return true, nil
}

func (r *Reader) end() error {
	if _, err := r.in.ReadToken(); err != nil {
		return err
	}
	switch r.in.PeekKind() {
	case '"':
		return r.value(func(c *cursor) error { return fmt.Errorf("the member %s after %q", c.src, memberFiles) })
	case '}':
		if _, err := r.in.ReadToken(); err != nil {
			return err
		}
	}
	switch _, err := r.in.ReadToken(); {
	case err == nil:
		return errors.New("more after the end of the report")
	case !errors.Is(err, io.EOF):
		return err
	}
	return nil
}

// Decode reads an entry of the report into a file. Entries may be decoded at the same time.
func (r *Reader) Decode(e *Entry, into *File) error {
	return e.decode(into, r.version, r.header.Tests.Len())
}

// decode reads the entry of a report with so many subjects.
func (e *Entry) decode(into *File, version Version, subjects int) error {
	into.reset(e.path)
	into.place = e.extent()
	d := decoder{cursor{src: e.raw}, into, version, subjects}
	if err := d.file(); err != nil {
		return fmt.Errorf("%s: %w", e.path, err)
	}
	return nil
}
