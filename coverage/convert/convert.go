// Package convert writes coverage reports in the formats of other tools. Its counts are numbers of
// tests, as a report tells which tests ran a line and not how often.
package convert

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/ui"
)

// Annotations tells which lines of a source its authors do not want counted, sorted.
type Annotations interface {
	Ignored(path string, src []byte) ([]uint32, error)
}

// Scratch holds what cannot be written yet. It is empty at first.
type Scratch interface {
	io.Writer
	io.ReaderAt
}

// Options are how a report is converted.
type Options struct {
	Format Format
	// Version is that of the program, which some formats name.
	Version string
	// Read reads a source file by its path in the file system.
	Read func(path string) ([]byte, error)
	// Annotations is nil where every line is counted. Only then can a report be converted without its
	// sources.
	Annotations Annotations
	// Code and Warn are for the formats of php-code-coverage.
	Code func(path string, src []byte) (Code, error)
	Warn func(text string)
	// Deprecated leaves out what is marked as such, unless every line is counted, and Paths adds the
	// paths through functions.
	Deprecated, Paths bool
	// Detail, Bounds and Style are for Text, Threshold is the CRAP index from which Crap4J takes a
	// method for crap, and WithoutSource leaves the sources out of PHPUnitXML.
	Detail        Detail
	Bounds        Bounds
	Style         ui.Style
	Threshold     int
	WithoutSource bool
	// Targets is nil where all that a test ran counts for it.
	Targets *Targets
	// Wanted tells which files to convert, by their paths in the file system. Nil wants all.
	Wanted  func(path string) bool
	Scratch Scratch
}

type conversion struct {
	Options
	*format
	header report.Header
	// ran tells which tests ran anything that a format of php-code-coverage has, and loaded lists the
	// files for the older release, which names those without lines too.
	ran    []bool
	loaded []string
}

func converting(from *report.Reader, with Options) *conversion {
	header := from.Header()
	return &conversion{Options: with, format: &formats[with.Format], header: header, ran: make([]bool, len(header.Tests.Names()))}
}

// Write converts a report to a format of one file. The result depends on nothing but the report, the
// sources and the options.
func Write(to io.Writer, from *report.Reader, with Options) error {
	c := converting(from, with)
	if c.one == nil {
		return fmt.Errorf("%s is a directory", c.name)
	}
	return c.one(c, from, to)
}

// WriteSeveral is Write for a format that is a directory.
func WriteSeveral(to Directory, from *report.Reader, with Options) error {
	c := converting(from, with)
	if c.many == nil {
		return fmt.Errorf("%s is no directory", c.name)
	}
	return c.many(c, from, to)
}

// page is what a format makes of a file.
type page[T any] struct {
	view view
	// skipped files are not part of the result.
	skipped bool
	text    []byte
	of      T
}

// wants tells whether a file is part of the result. What eval ran has no file and is left out.
func (c *conversion) wants(f *report.File, path string) bool {
	_, evaluated := report.EvalHost(f.Path())
	return !evaluated && (c.Wanted == nil || c.Wanted(path))
}

// each makes a page of each file and takes them in order.
func each[T any](c *conversion, from *report.Reader, render func(p *page[T], src []byte) error, take func(p *page[T]) error) error {
	return report.Each(from, func(f *report.File, p *page[T]) error {
		path := c.header.Base.Disk(f.Path())
		if p.skipped = !c.wants(f, path); p.skipped {
			return nil
		}
		src, err := c.source(f, path)
		if err != nil {
			return err
		}
		c.target(f, path)
		p.text = p.text[:0]
		p.view.of(f, c.header.Tests)
		return render(p, src)
	}, func(p *page[T]) error {
		if p.skipped {
			return nil
		}
		return take(p)
	})
}

// source reads a source where it is needed, and takes out of the file what its annotations ignore.
func (c *conversion) source(f *report.File, path string) ([]byte, error) {
	if c.Annotations == nil && !c.sources {
		return nil, nil
	}
	src, err := c.unchanged(f, path)
	if err != nil || c.Annotations == nil {
		return src, err
	}
	ignored, err := c.Annotations.Ignored(path, src)
	if len(ignored) > 0 {
		f.Without(func(line uint32) bool {
			_, found := slices.BinarySearch(ignored, line)
			return found
		})
	}
	return src, err
}

// target leaves of a file only what counts for the tests that ran it.
func (c *conversion) target(f *report.File, path string) {
	if c.Targets != nil {
		f.Keep(func(ran, line uint32) bool { return c.Targets.counts(ran, path, line) })
	}
}

// unchanged reads the source that a file of the report is of.
func (c *conversion) unchanged(f *report.File, path string) ([]byte, error) {
	src, err := c.Read(path)
	if err == nil && report.DigestOf(src) != f.Digest() {
		err = fmt.Errorf("%s changed since the report was written", path)
	}
	return src, err
}

// spool puts pages aside, for a format that has the totals before them.
type spool struct {
	Scratch
	end int64
}

// span is the place of a page.
type span struct{ from, size int64 }

func (s *spool) put(text []byte) (span, error) {
	at := span{s.end, int64(len(text))}
	n, err := s.Write(text)
	s.end += int64(n)
	return at, err
}

func (s *spool) open(at span) *bufio.Reader {
	return bufio.NewReader(io.NewSectionReader(s, at.from, at.size))
}

func (s *spool) copy(to io.Writer, at span) error {
	n, err := io.Copy(to, io.NewSectionReader(s, at.from, at.size))
	if err == nil && n != at.size {
		err = errors.New("what was put aside is not all there")
	}
	return err
}
