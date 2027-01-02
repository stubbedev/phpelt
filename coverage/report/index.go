package report

import (
	"cmp"
	"encoding/json/jsontext"
	"fmt"
	"io"
	"iter"
	"math/bits"
	"slices"
	"strings"
)

// Index has where the files of a report are, so that one can be read without the others. Of what the report says of them it
// only has what an index of what ran has.
type Index struct {
	from    io.ReaderAt
	version Version
	header  Header
	// files are sorted by path. Their paths are in text, and what ran each is in hits.
	files []indexed
	hits  []uint32
	text  string
	// ran tells that the files have what ran them, and told has a bit for each subject that ran something of any.
	ran  bool
	told bitset
}

// indexed is a file of the index. One that the report only has code of that it made at run time has no place.
type indexed struct {
	place           extent
	digest          Digest
	path, length    uint32
	hits, countHits uint32
}

// extent is where the value of a file is.
type extent struct{ start, size int64 }

// bitset has a bit for each subject of a report.
type bitset []uint64

const wordBits = 64

func newBitset(size int) bitset { return make(bitset, (size+wordBits-1)/wordBits) }

func (b bitset) add(hits Hits) {
	for _, hit := range hits {
		b[hit/wordBits] |= 1 << (hit % wordBits)
	}
}

func (b bitset) has(hit uint32) bool { return b[hit/wordBits]&(1<<(hit%wordBits)) != 0 }

// appendTo adds the subjects that have a bit, in order.
func (b bitset) appendTo(hits Hits) Hits {
	for at, word := range b {
		for ; word != 0; word &= word - 1 {
			hits = append(hits, uint32(at*wordBits+bits.TrailingZeros64(word)))
		}
	}
	return hits
}

// IndexOf goes over a report once.
func IndexOf(from io.ReaderAt, size int64) (*Index, error) {
	x, reader, err := indexing(from, size)
	if err != nil {
		return nil, err
	}
	var text strings.Builder
	var e Entry
	for {
		more, err := reader.Next(&e)
		if err != nil {
			return nil, err
		}
		if !more {
			x.text = text.String()
			return x, nil
		}
		x.add(&text, e.path, indexed{place: e.extent()})
	}
}

// IndexOfRun goes over a report once, and has the digest of each file and what ran it. What ran code that a file made at run
// time ran the file, which may have no other code in the report.
func IndexOfRun(from io.ReaderAt, size int64) (*Index, error) {
	x, reader, err := indexing(from, size)
	if err != nil {
		return nil, err
	}
	subjects := x.header.Tests.Len()
	x.ran, x.told = true, newBitset(subjects)
	type surveyed struct {
		path, host string
		indexed
		by bitset
	}
	var text strings.Builder
	made := map[string]bitset{}
	err = Each(reader, func(f *File, into *surveyed) error {
		if into.by == nil {
			into.by = newBitset(subjects)
		}
		clear(into.by)
		into.path, into.indexed = f.path, indexed{place: f.place, digest: f.digest}
		into.host, _ = EvalHost(f.path)
		for hits := range f.Ran() {
			into.by.add(hits)
		}
		return nil
	}, func(f *surveyed) error {
		for at, word := range f.by {
			x.told[at] |= word
		}
		if f.host != "" {
			by := made[f.host]
			if by == nil {
				by = newBitset(subjects)
				made[f.host] = by
			}
			for at, word := range f.by {
				by[at] |= word
			}
			return nil
		}
		x.hold(&f.indexed, f.by)
		x.add(&text, f.path, f.indexed)
		return nil
	})
	if err != nil {
		return nil, err
	}
	x.text = text.String()
	own := len(x.files)
	for path, by := range made {
		if at, has := x.find(path, own); has {
			by.add(x.hitsOf(&x.files[at]))
			x.hold(&x.files[at], by)
			continue
		}
		var of indexed
		x.hold(&of, by)
		x.add(&text, path, of)
	}
	x.text = text.String()
	slices.SortFunc(x.files, func(a, b indexed) int { return strings.Compare(x.pathOf(&a), x.pathOf(&b)) })
	return x, nil
}

func indexing(from io.ReaderAt, size int64) (*Index, *Reader, error) {
	reader, err := Open(io.NewSectionReader(from, 0, size))
	if err != nil {
		return nil, nil, err
	}
	return &Index{from: from, version: reader.version, header: reader.header}, reader, nil
}

func (x *Index) add(text *strings.Builder, path string, of indexed) {
	of.path, of.length = uint32(text.Len()), uint32(len(path))
	text.WriteString(path)
	x.files = append(x.files, of)
}

// hold gives a file what ran it.
func (x *Index) hold(of *indexed, by bitset) {
	of.hits = uint32(len(x.hits))
	x.hits = by.appendTo(x.hits)
	of.countHits = uint32(len(x.hits)) - of.hits
}

func (x *Index) pathOf(f *indexed) string { return x.text[f.path:][:f.length] }

func (x *Index) hitsOf(f *indexed) Hits { return x.hits[f.hits:][:f.countHits:f.countHits] }

// find gives the place of a path among the first files.
func (x *Index) find(path string, among int) (int, bool) {
	return slices.BinarySearchFunc(x.files[:among], path, func(f indexed, path string) int { return cmp.Compare(x.pathOf(&f), path) })
}

// Header gives what the report says before its files.
func (x *Index) Header() Header { return x.header }

// HasRun tells whether the index is one of what ran.
func (x *Index) HasRun() bool { return x.ran }

// Has tells whether a file is in the report, by the path that the report has for it.
func (x *Index) Has(path string) bool {
	at, has := x.find(path, len(x.files))
	return has && x.files[at].isThere()
}

func (f *indexed) isThere() bool { return f.place.size > 0 }

// RanIn gives what ran a file by an index of what ran, and tells whether anything of the file is in the report.
func (x *Index) RanIn(path string) (Hits, bool) {
	at, has := x.find(path, len(x.files))
	if !has {
		return nil, false
	}
	return x.hitsOf(&x.files[at]), true
}

// RanAny tells whether a subject ran anything, by an index of what ran.
func (x *Index) RanAny(hit uint32) bool { return x.told.has(hit) }

// Digests gives the files that are in the report, sorted, with their digests, by an index of what ran.
func (x *Index) Digests() iter.Seq2[string, Digest] {
	return func(yield func(string, Digest) bool) {
		for i := range x.files {
			if f := &x.files[i]; f.isThere() && !yield(x.pathOf(f), f.digest) {
				return
			}
		}
	}
}

// Read reads a file of the report, by the path that the report has for it. Files may be read at the same
// time.
func (x *Index) Read(path string, into *File) error {
	at, has := x.find(path, len(x.files))
	if !has || !x.files[at].isThere() {
		return fmt.Errorf("the file %q is not in the report", path)
	}
	place := x.files[at].place
	raw := make([]byte, place.size)
	if n, err := x.from.ReadAt(raw, place.start); n < len(raw) {
		return fmt.Errorf("%s: %w", path, err)
	}
	// Who decodes trusts that this is a value, which it is not where somebody wrote to the report since.
	if !jsontext.Value(raw).IsValid() {
		return fmt.Errorf("the report has something else in the place of %s", path)
	}
	return (&Entry{path: path, raw: raw}).decode(into, x.version, x.header.Tests.Len())
}
