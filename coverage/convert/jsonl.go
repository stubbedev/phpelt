package convert

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math/bits"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	jsonlCoverage = "coverage.jsonl"
	jsonlTests    = "tests.jsonl"
	jsonlMeta     = "meta.json"
)

var jsonlFiles = []string{jsonlCoverage, jsonlTests, jsonlMeta}

// ranges are sorted lines, of which those that follow each other are written as one.
type ranges []uint32

func (r ranges) append(to []byte) []byte {
	to = append(to, '[')
	for i := 0; i < len(r); {
		first := i
		for i++; i < len(r) && r[i] == r[i-1]+1; i++ {
		}
		if first > 0 {
			to = append(to, ',')
		}
		to = appendRange(append(to, '"'), r[first], r[i-1])
		to = append(to, '"')
	}
	return append(to, ']')
}

func appendRange(to []byte, first, last uint32) []byte {
	to = strconv.AppendUint(to, uint64(first), 10)
	if last > first {
		to = strconv.AppendUint(append(to, '-'), uint64(last), 10)
	}
	return to
}

func (r ranges) MarshalJSON() ([]byte, error) { return r.append(nil), nil }

type jsonlBranches struct {
	Executed  int    `json:"executed"`
	Total     int    `json:"total"`
	Uncovered ranges `json:"uncovered,omitempty"`
}

type jsonlSymbol struct {
	Name      string         `json:"name"`
	Lines     string         `json:"lines"`
	State     string         `json:"state"`
	Uncovered ranges         `json:"uncovered,omitempty"`
	Branches  *jsonlBranches `json:"branches,omitempty"`
}

// jsonlFile is the record of a file but for its path.
type jsonlFile struct {
	Executable int           `json:"executable"`
	Executed   int           `json:"executed"`
	Uncovered  ranges        `json:"uncovered,omitempty"`
	Symbols    []jsonlSymbol `json:"symbols,omitempty"`
}

type jsonlSummary struct {
	SchemaVersion   int    `json:"schemaVersion"`
	Generator       string `json:"generator"`
	GeneratedAt     string `json:"generatedAt"`
	SourceRoot      string `json:"sourceRoot"`
	BranchCoverage  bool   `json:"branchCoverage"`
	Files           int    `json:"files"`
	ExecutableLines int    `json:"executableLines"`
	ExecutedLines   int    `json:"executedLines"`
}

// jsonlKept is what the text of a file has: its record, and then the lines that each test ran.
type jsonlKept struct {
	sum    summed
	record int64
}

// jsonl writes what php-code-coverage writes for programs: a record for each file, one for each test
// with the lines that it ran, and what they are of. A report has its tests in order already.
func (c *conversion) jsonl(from *report.Reader, to Directory) error {
	files, aside, err := accounts(c, from, func(p *sheet[account[jsonlKept]]) error {
		record, err := appendJSON(p.text, p.of.record())
		if err != nil {
			return err
		}
		p.of.kept = jsonlKept{p.of.summed, int64(len(record))}
		p.text = appendRan(record, p)
		return nil
	})
	if err != nil {
		return err
	}
	root, below := rootOf(files, func(f *filed[jsonlKept]) string { return f.disk })
	var all summed
	branched := false
	covered := &covers{aside: aside, tests: c.header.Tests, in: bufio.NewReader(nil)}
	err = to.Create(jsonlCoverage, func(to io.Writer) error {
		var buf []byte
		for i := range files {
			f := &files[i]
			all.add(&f.kept.sum)
			if f.kept.sum.lines.total == 0 {
				continue
			}
			branched = branched || f.kept.sum.unbranched == 0
			name, err := appendJSON(nil, legible(filepath.ToSlash(below(f.disk))))
			if err != nil {
				return err
			}
			covered.files = append(covered.files, coversOf{name: name, left: span{f.at.from + f.kept.record, f.at.size - f.kept.record}})
			buf = append(append(append(buf[:0], `{"file":`...), name...), ',')
			if _, err := to.Write(buf); err != nil {
				return err
			}
			if err := aside.copy(to, span{f.at.from + 1, f.kept.record - 1}); err != nil {
				return err
			}
			if _, err := io.WriteString(to, "\n"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err := to.Create(jsonlTests, covered.write); err != nil {
		return err
	}
	return to.Create(jsonlMeta, func(to io.Writer) error {
		out := json.NewEncoder(to)
		out.SetEscapeHTML(false)
		out.SetIndent("", "    ")
		return out.Encode(jsonlSummary{
			SchemaVersion: 1, Generator: "php-code-coverage " + rulesVersion, GeneratedAt: "1970-01-01T00:00:00+00:00",
			SourceRoot: legible(cmp.Or(root, ".")), BranchCoverage: branched, Files: len(covered.files),
			ExecutableLines: all.lines.total, ExecutedLines: all.lines.covered,
		})
	})
}

func appendJSON(to []byte, value any) ([]byte, error) {
	buf := bytes.NewBuffer(to)
	out := json.NewEncoder(buf)
	out.SetEscapeHTML(false)
	err := out.Encode(value)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), err
}

func (o *outline) record() *jsonlFile {
	type placed struct {
		*callable
		name string
	}
	all := make([]placed, 0, len(o.callables))
	for i := range o.units {
		u := &o.units[i]
		for j := range u.methods {
			all = append(all, placed{&u.methods[j], u.Name + "::" + u.methods[j].Name})
		}
	}
	for i := range o.functions {
		all = append(all, placed{&o.functions[i], o.functions[i].Name})
	}
	slices.SortStableFunc(all, func(a, b placed) int { return cmp.Or(cmp.Compare(a.Start, b.Start), strings.Compare(a.name, b.name)) })
	r := &jsonlFile{Executable: o.lines.total, Executed: o.lines.covered, Uncovered: o.missed(0, len(o.tests)-1)}
	for _, each := range all {
		if symbol, counts := o.symbol(each.callable); counts {
			symbol.Name = legible(each.name)
			r.Symbols = append(r.Symbols, symbol)
		}
	}
	return r
}

// symbol tells of a callable, unless no line of it can run.
func (o *outline) symbol(of *callable) (is jsonlSymbol, counts bool) {
	const fewest = 2
	executable := 0
	for _, tests := range o.tests[of.Start : of.End+1] {
		if tests != none {
			executable++
		}
	}
	if executable == 0 {
		return is, false
	}
	is.Lines = string(appendRange(nil, of.Start, of.End))
	missed := o.missed(int(of.Start), int(of.End))
	var ways ranges
	if choices := o.choices[of.from:of.to]; len(choices) >= fewest {
		for _, way := range choices {
			if !way.taken {
				ways = append(ways, way.line)
			}
		}
		slices.Sort(ways)
		is.Branches = &jsonlBranches{Executed: of.branches.covered, Total: of.branches.total}
	}
	switch {
	case len(missed) == executable:
		is.State = "uncovered"
		return is, true
	case len(missed) > 0 || len(ways) > 0:
		is.State = "partial"
	default:
		is.State = "covered"
	}
	is.Uncovered = missed
	if is.Branches != nil {
		is.Branches.Uncovered = slices.Compact(ways)
	}
	return is, true
}

// missed gives the lines of a part that no test ran.
func (o *outline) missed(from, to int) (missed ranges) {
	for number := from; number <= to; number++ {
		if o.tests[number] == 0 {
			missed = append(missed, uint32(number))
		}
	}
	return missed
}

// appendRan writes for each test that ran a line of the file its number, how long its lines are, and
// these.
func appendRan(to []byte, p *sheet[account[jsonlKept]]) []byte {
	p.saw = p.saw[:0]
	for i := range p.counted {
		for _, test := range p.counted[i].hits {
			p.saw = append(p.saw, saw{test, p.counted[i].number})
		}
	}
	slices.SortFunc(p.saw, saw.compare)
	var lines ranges
	var text []byte
	for left := p.saw; len(left) > 0; {
		test := left[0].test
		lines = lines[:0]
		for ; len(left) > 0 && left[0].test == test; left = left[1:] {
			lines = append(lines, left[0].line)
		}
		text = lines.append(text[:0])
		to = binary.AppendUvarint(binary.AppendUvarint(to, uint64(test)), uint64(len(text)))
		to = append(to, text...)
	}
	return to
}

// coversOf is what tests ran of a file that is not written yet.
type coversOf struct {
	name []byte
	left span
}

// covers writes what each test ran of all files. What is put aside is by file, so it takes some tests
// at a time and goes over all files for each lot of them.
type covers struct {
	aside spool
	files []coversOf
	tests report.Tests
	in    *bufio.Reader
}

func (c *covers) write(to io.Writer) error {
	sizes, err := c.sizes()
	if err != nil {
		return err
	}
	var texts [][]byte
	var buf []byte
	for first := 0; first < len(sizes); {
		end, size := first, 0
		for ; end < len(sizes) && (end == first || size+sizes[end] <= enough); end++ {
			size += sizes[end]
		}
		texts = slices.Grow(texts[:0], end-first)[:end-first]
		for i := range texts {
			texts[i] = texts[i][:0]
		}
		if err := c.lot(uint32(first), texts); err != nil {
			return err
		}
		for i, text := range texts {
			if len(text) == 0 {
				continue
			}
			if buf, err = appendJSON(append(buf[:0], `{"test":`...), legible(c.tests.At(uint32(first+i)).Name)); err != nil {
				return err
			}
			buf = append(append(append(buf, `,"covers":{`...), text...), "}}\n"...)
			if _, err := to.Write(buf); err != nil {
				return err
			}
		}
		first = end
	}
	return nil
}

// sizes gives how long the text of each test is about.
func (c *covers) sizes() ([]int, error) {
	sizes := make([]int, len(c.tests.Names()))
	for i := range c.files {
		f := &c.files[i]
		if _, err := c.each(f.left, uint32(len(sizes)), func(test uint32, size int) error {
			sizes[test] += len(f.name) + size
			_, err := c.in.Discard(size)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return sizes, nil
}

// lot adds to the texts of some tests in a row what they ran of each file.
func (c *covers) lot(first uint32, texts [][]byte) error {
	for i := range c.files {
		f := &c.files[i]
		left, err := c.each(f.left, first+uint32(len(texts)), func(test uint32, size int) error {
			text := texts[test-first]
			if len(text) > 0 {
				text = append(text, ',')
			}
			text = append(append(text, f.name...), ':')
			at := len(text)
			text = append(text, make([]byte, size)...)
			texts[test-first] = text
			_, err := io.ReadFull(c.in, text[at:])
			return err
		})
		if err != nil {
			return err
		}
		f.left = left
	}
	return nil
}

// each goes over what is put aside of the tests before one, whose lines are then to be read, and gives
// what is left.
func (c *covers) each(at span, before uint32, read func(test uint32, size int) error) (left span, err error) {
	c.in.Reset(io.NewSectionReader(c.aside, at.from, at.size))
	for at.size > 0 {
		test, err := binary.ReadUvarint(c.in)
		if err != nil {
			return at, fmt.Errorf(errAside, err)
		}
		if test >= uint64(before) {
			break
		}
		size, err := binary.ReadUvarint(c.in)
		if err == nil {
			err = read(uint32(test), int(size))
		}
		if err != nil {
			return at, fmt.Errorf(errAside, err)
		}
		done := int64(uvarintSize(test)+uvarintSize(size)) + int64(size)
		at.from, at.size = at.from+done, at.size-done
	}
	return at, nil
}

func uvarintSize(n uint64) int { return (bits.Len64(n|1) + 6) / 7 }
