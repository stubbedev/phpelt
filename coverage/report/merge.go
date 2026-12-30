package report

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
)

// Input is a report to lay together with others, and its name for messages.
type Input struct {
	Name string
	From io.Reader
}

// fields are the parts of a header that have to be the same.
var fields = []struct {
	name string
	show func(h *Header) string
}{
	{"generator.opcov", func(h *Header) string { return string(appendText(nil, h.Generator.Opcov)) }},
	{"generator.php", func(h *Header) string { return string(appendText(nil, h.Generator.PHP)) }},
	{"generator.zts", func(h *Header) string { return strconv.FormatBool(h.Generator.ThreadSafe) }},
	{"generator.vm", func(h *Header) string { return string(appendText(nil, h.Generator.VM.String())) }},
	{"settings.collect_paths", func(h *Header) string { return string(appendTexts(nil, h.Settings.CollectPaths)) }},
	{"settings.exclude_paths", func(h *Header) string { return string(appendTexts(nil, h.Settings.ExcludePaths)) }},
	{"settings.exclude_pattern", func(h *Header) string { return string(appendOptional(nil, h.Settings.ExcludePattern)) }},
	{memberPaths, func(h *Header) string { return string(appendBase(nil, h.Base)) }},
}

// source reads one of several reports ahead of where they are laid together.
type source struct {
	name   string
	reader *Reader
	// to is where each test of the report goes in the table of the result. Nil leaves the hits as they
	// are.
	to []uint32

	// head is the file that is next, and nil after the last one.
	head        *File
	ready, free chan *File
	// failed is written before ready is closed.
	failed error
}

func openAll(inputs []Input) ([]*source, error) {
	if len(inputs) == 0 {
		return nil, errors.New("no reports to lay together")
	}
	all := make([]*source, len(inputs))
	for i, in := range inputs {
		reader, err := Open(in.From)
		if refusal, refused := errors.AsType[*Refusal](err); refused {
			return nil, &Refusal{in.Name + ": " + refusal.why}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", in.Name, err)
		}
		all[i] = &source{name: in.Name, reader: reader}
	}
	first := all[0]
	for _, other := range all[1:] {
		for _, field := range fields {
			if left, right := field.show(&first.reader.header), field.show(&other.reader.header); left != right {
				return nil, &Refusal{fmt.Sprintf("the reports do not fit together: %s is %s in %s, and %s in %s", field.name, left, first.name, right, other.name)}
			}
		}
	}
	return all, nil
}

// readAhead is how many files a source has decoded at most.
const readAhead = 2

// read starts the reading of the files, until done is closed.
func (s *source) read(done <-chan struct{}, reading *sync.WaitGroup) {
	s.ready, s.free = make(chan *File, readAhead), make(chan *File, readAhead)
	for range readAhead {
		s.free <- new(File)
	}
	reading.Go(func() {
		defer close(s.ready)
		var e Entry
		for {
			var into *File
			select {
			case into = <-s.free:
			case <-done:
				return
			}
			more, err := s.reader.Next(&e)
			if err == nil && more {
				err = s.reader.Decode(&e, into)
			}
			if err == nil && more && s.to != nil {
				into.renumber(s.to)
			}
			if err != nil {
				s.failed = fmt.Errorf("%s: %w", s.name, err)
			}
			if err != nil || !more {
				return
			}
			s.ready <- into
		}
	})
}

// next goes to the next file. The one before is written over.
func (s *source) next() error {
	if s.head != nil {
		s.free <- s.head
	}
	var more bool
	if s.head, more = <-s.ready; more {
		return nil
	}
	return s.failed
}

// lay writes a report from several: one decides what becomes of the files of each path, which are
// nil where a source has none.
func lay(out io.Writer, sources []*source, tests Tests, one func(files []*File, w *writer) error) error {
	header := sources[0].reader.header
	header.Tests = tests
	w := &writer{out: out}
	if err := w.begin(&header); err != nil {
		return err
	}
	done := make(chan struct{})
	var reading sync.WaitGroup
	defer reading.Wait()
	defer close(done)
	for _, s := range sources {
		s.read(done, &reading)
	}
	for _, s := range sources {
		if err := s.next(); err != nil {
			return err
		}
	}
	files := make([]*File, len(sources))
	for {
		path := ""
		for _, s := range sources {
			if s.head != nil && (path == "" || s.head.path < path) {
				path = s.head.path
			}
		}
		if path == "" {
			return w.end()
		}
		for i, s := range sources {
			if files[i] = nil; s.head != nil && s.head.path == path {
				files[i] = s.head
			}
		}
		if err := one(files, w); err != nil {
			return err
		}
		for i, s := range sources {
			if files[i] == nil {
				continue
			}
			if err := s.next(); err != nil {
				return err
			}
		}
	}
}

// Merge writes the report that one run would give for the parts of the inputs. The result is the
// same for every order of them. It is a Refusal where they are not of the same code and settings.
func Merge(out io.Writer, inputs ...Input) error {
	sources, err := openAll(inputs)
	if err != nil {
		return err
	}
	tests, err := mergeTests(sources)
	if err != nil {
		return err
	}
	united, spare := new(File), new(File)
	return lay(out, sources, tests, func(files []*File, w *writer) error {
		first := slices.IndexFunc(files, func(f *File) bool { return f != nil })
		all := files[first]
		for i, f := range files[first+1:] {
			if f == nil {
				continue
			}
			if c := spare.unite(all, f); c != nil {
				return c.refusal(all.path, sources[first].name, sources[first+1+i].name)
			}
			united, spare = spare, united
			all = united
		}
		return w.file(all)
	})
}

func (c *clash) refusal(path, first, second string) error {
	return &Refusal{fmt.Sprintf("the reports do not fit together: %s of %s is %s in %s, and %s in %s", c.at, path, c.left, first, c.right, second)}
}

// mergeTests gives the table with the tests of all, and tells each source where its own went.
func mergeTests(sources []*source) (all Tests, err error) {
	left := make([][]Subject, len(sources))
	for i, s := range sources {
		left[i] = s.reader.header.Tests.all
		s.to = make([]uint32, 0, len(left[i]))
	}
	for {
		var next *Subject
		for _, tests := range left {
			if len(tests) > 0 && (next == nil || tests[0].compare(*next) < 0) {
				next = &tests[0]
			}
		}
		if next == nil {
			return all, nil
		}
		to := uint32(all.Len())
		if err := all.add(*next); err != nil {
			return all, err
		}
		for i, s := range sources {
			if len(left[i]) > 0 && left[i][0] == *next {
				s.to, left[i] = append(s.to, to), left[i][1:]
			}
		}
	}
}
