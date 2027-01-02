package report

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"

	memory "github.com/stubbedev/memory-go"
)

// ErrNotStored is that of data that is no stored index.
var ErrNotStored = errors.New("this is no index of a report")

// storedFront begins a stored index. After it come the files, the bits of what ran anything, what ran each file, the subjects, the
// header but for these, the paths, and the names of the subjects, each as long as it tells.
type storedFront struct{ files, told, hits, subjects, header, text, names uint64 }

// storedHeader is what a report says before its files but for its subjects.
type storedHeader struct {
	Version   Version   `json:"version"`
	Generator Generator `json:"generator"`
	Settings  Settings  `json:"settings"`
	Root      string    `json:"root"`
	Ran       bool      `json:"ran"`
}

type storedSubject struct {
	length uint32
	kind   SubjectKind
	_      [3]byte
}

// Store writes the index for StoredIndex.
func (x *Index) Store(to io.Writer) error {
	header, err := json.Marshal(storedHeader{x.version, x.header.Generator, x.header.Settings, x.header.Base.root, x.ran})
	if err != nil {
		return err
	}
	subjects := make([]storedSubject, len(x.header.Tests.all))
	names := 0
	for i, s := range x.header.Tests.all {
		subjects[i] = storedSubject{length: uint32(len(s.Name)), kind: s.Kind}
		names += len(s.Name)
	}
	front := storedFront{uint64(len(x.files)), uint64(len(x.told)), uint64(len(x.hits)), uint64(len(subjects)), uint64(len(header)), uint64(len(x.text)), uint64(names)}
	for _, part := range [][]byte{memory.BorrowValueBytes(&front), memory.BorrowBytes(x.files), memory.BorrowBytes(x.told), memory.BorrowBytes(subjects), memory.BorrowBytes(x.hits), header, memory.BorrowStringBytes(x.text)} {
		if _, err := to.Write(part); err != nil {
			return err
		}
	}
	for _, s := range x.header.Tests.all {
		if _, err := io.WriteString(to, s.Name); err != nil {
			return err
		}
	}
	return nil
}

// StoredIndex gives the index of a report that Store wrote, by the same build. It refers to the data, which has to begin at a
// multiple of 8 bytes and to stay as it is. The report has to be as it was too.
func StoredIndex(from io.ReaderAt, data []byte) (*Index, error) {
	var front storedFront
	begins := len(memory.BorrowValueBytes(&front))
	if copy(memory.BorrowValueBytes(&front), data) < begins {
		return nil, ErrNotStored
	}
	left := data[begins:]
	x := &Index{from: from}
	var subjects []storedSubject
	var header []byte
	var names string
	if !take(&left, front.files, &x.files) || !take(&left, front.told, (*[]uint64)(&x.told)) || !take(&left, front.subjects, &subjects) || !take(&left, front.hits, &x.hits) || !take(&left, front.header, &header) ||
		uint64(len(left)) != front.text+front.names {
		return nil, ErrNotStored
	}
	x.text, names = memory.BorrowString(left[:front.text]), memory.BorrowString(left[front.text:])
	var has storedHeader
	if err := json.Unmarshal(header, &has); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrNotStored, err)
	}
	x.version, x.ran = has.Version, has.Ran
	x.header = Header{has.Generator, has.Settings, Base{has.Root}, Tests{all: make([]Subject, len(subjects))}}
	for i, s := range subjects {
		x.header.Tests.all[i], names = Subject{s.kind, names[:s.length]}, names[s.length:]
		if s.kind == Test {
			x.header.Tests.tests++
		}
	}
	return x, nil
}

// take takes so many records off the front of the data, and tells whether these were there.
func take[T any](data *[]byte, count uint64, into *[]T) bool {
	size := count * uint64(len(memory.BorrowValueBytes(new(T))))
	if size > uint64(len(*data)) {
		return false
	}
	*into, *data = memory.BorrowSlice[T]((*data)[:size]), (*data)[size:]
	return true
}
