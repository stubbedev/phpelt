package report

import (
	"fmt"
	"io"
)

// Index has where the files of a report are, so that one can be read without the others. It holds none
// of what the report says of them.
type Index struct {
	from   io.ReaderAt
	reader *Reader
	places map[string]extent
}

// extent is where the value of a file is.
type extent struct{ start, size int64 }

// IndexOf goes over a report once.
func IndexOf(from io.ReaderAt, size int64) (*Index, error) {
	reader, err := Open(io.NewSectionReader(from, 0, size))
	if err != nil {
		return nil, err
	}
	x := &Index{from, reader, map[string]extent{}}
	var e Entry
	for {
		more, err := reader.Next(&e)
		if err != nil {
			return nil, err
		}
		if !more {
			return x, nil
		}
		x.places[e.path] = extent{e.end - int64(len(e.raw)), int64(len(e.raw))}
	}
}

// Header gives what the report says before its files.
func (x *Index) Header() Header { return x.reader.Header() }

// Has tells whether a file is in the report, by the path that the report has for it.
func (x *Index) Has(path string) bool {
	_, ok := x.places[path]
	return ok
}

// Read reads a file of the report, by the path that the report has for it. Files may be read at the same
// time.
func (x *Index) Read(path string, into *File) error {
	at, ok := x.places[path]
	if !ok {
		return fmt.Errorf("the file %q is not in the report", path)
	}
	raw := make([]byte, at.size)
	if _, err := x.from.ReadAt(raw, at.start); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return x.reader.Decode(&Entry{path: path, raw: raw}, into)
}
