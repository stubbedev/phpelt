package report

import (
	"bytes"
	"math/rand/v2"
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
