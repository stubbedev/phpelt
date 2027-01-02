package report

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func written(tb testing.TB, f *File) string {
	tb.Helper()
	var out bytes.Buffer
	w := &writer{out: &out}
	if err := w.file(f); err != nil {
		tb.Fatal(err)
	}
	return out.String()
}

func TestIndexReadsAnyFile(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		document := spaced(newWorld(t, r).run(everybody, 7))
		index, err := IndexOf(strings.NewReader(document), int64(len(document)))
		if err != nil {
			t.Fatal(err)
		}
		reader, err := Open(strings.NewReader(document))
		if err != nil {
			t.Fatal(err)
		}
		all := map[string]string{}
		var e Entry
		for {
			more, err := reader.Next(&e)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				break
			}
			var f File
			if err := reader.Decode(&e, &f); err != nil {
				t.Fatal(err)
			}
			all[e.Path()] = written(t, &f)
		}
		var f File
		for path, want := range all {
			if err := index.Read(path, &f); err != nil || !index.Has(path) {
				t.Fatal(path, err)
			}
			same(t, written(t, &f), want)
		}
		if err := index.Read("no/such.php", &f); err == nil || index.Has("no/such.php") {
			t.Error("a file that is not in the report was read")
		}
	})
}

func TestStoredIndex(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		document := spaced(newWorld(t, r).run(everybody, 7))
		made, err := IndexOfRun(strings.NewReader(document), int64(len(document)))
		if err != nil {
			t.Fatal(err)
		}
		var data bytes.Buffer
		if err := made.Store(&data); err != nil {
			t.Fatal(err)
		}
		stored, err := StoredIndex(strings.NewReader(document), data.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := StoredIndex(nil, data.Bytes()[:data.Len()-1]); !errors.Is(err, ErrNotStored) {
			t.Error("half an index was taken", err)
		}
		reader, err := Open(strings.NewReader(document))
		if err != nil {
			t.Fatal(err)
		}
		ran, digests, files := map[string]map[uint32]bool{}, map[string]Digest{}, map[string]string{}
		var e Entry
		for {
			more, err := reader.Next(&e)
			if err != nil {
				t.Fatal(err)
			}
			if !more {
				break
			}
			var f File
			if err := reader.Decode(&e, &f); err != nil {
				t.Fatal(err)
			}
			path := f.Path()
			if host, made := EvalHost(path); made {
				path = host
			} else {
				digests[path], files[path] = f.Digest(), written(t, &f)
			}
			if ran[path] == nil {
				ran[path] = map[uint32]bool{}
			}
			for hits := range f.Ran() {
				for _, hit := range hits {
					ran[path][hit] = true
				}
			}
		}
		for _, index := range []*Index{made, stored} {
			if !index.HasRun() || index.Header().Base != reader.Header().Base || index.Header().Tests.Len() != reader.Header().Tests.Len() {
				t.Error("the header is another")
			}
			for i := range uint32(reader.Header().Tests.Len()) {
				told := false
				for _, by := range ran {
					told = told || by[i]
				}
				if index.Header().Tests.At(i) != reader.Header().Tests.At(i) || index.RanAny(i) != told {
					t.Error("a subject is another", i)
				}
			}
			for path, by := range ran {
				got, has := index.RanIn(path)
				if !has || len(got) != len(by) || !slices.IsSorted(got) || slices.ContainsFunc(got, func(hit uint32) bool { return !by[hit] }) {
					t.Errorf("%s was run by %v, not %v", path, got, by)
				}
			}
			for path, digest := range index.Digests() {
				if digests[path] != digest {
					t.Error("another digest of", path)
				}
				var f File
				if err := index.Read(path, &f); err != nil {
					t.Fatal(err)
				}
				same(t, written(t, &f), files[path])
			}
		}
	})
}
