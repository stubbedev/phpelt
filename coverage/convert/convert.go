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
)

// Format is a format that a report is written in.
type Format uint8

const (
	Clover Format = iota
	Cobertura
	HTML
	Lcov
	// CodeCoverage is the .cov of php-code-coverage 14, and CodeCoverage12 that of 12 and 13.
	CodeCoverage
	CodeCoverage12
)

var names = []string{
	Clover: "clover", Cobertura: "cobertura", HTML: "html", Lcov: "lcov",
	CodeCoverage: "php", CodeCoverage12: "php-12",
}

func (f Format) String() string { return names[f] }

// Names gives the names of all formats.
func Names() []string { return slices.Clone(names) }

// ParseFormat gives the format of a name.
func ParseFormat(name string) (Format, error) {
	i := slices.Index(names, name)
	if i < 0 {
		return 0, fmt.Errorf("no such format: %q", name)
	}
	return Format(i), nil
}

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
	// Statements, Deprecated, Paths and Warn are for the .cov formats only. Deprecated leaves out what
	// is marked as such, unless every line is counted, and Paths adds the paths through functions.
	Statements        Statements
	Deprecated, Paths bool
	Warn              func(text string)
	// Targets is nil where all that a test ran counts for it.
	Targets *Targets
	// Wanted tells which files to convert, by their paths in the file system. Nil wants all.
	Wanted  func(path string) bool
	Scratch Scratch
}

type conversion struct {
	Options
	header report.Header
}

// Write converts a report. The result depends on nothing but the report, the sources and the options.
func Write(to io.Writer, from *report.Reader, with Options) error {
	c := &conversion{with, from.Header()}
	switch with.Format {
	case Clover:
		return c.clover(from, to)
	case Cobertura:
		return c.cobertura(from, to)
	case HTML:
		return c.html(from, to)
	case Lcov:
		return c.lcov(from, to)
	case CodeCoverage, CodeCoverage12:
		return c.codeCoverage(from, to)
	}
	return fmt.Errorf("no such format: %d", with.Format)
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
	if c.Annotations == nil && c.Format != HTML {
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
