//go:build !race

package convert

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	limitFiles = 3000

	// Allocations hold what a file of 40 lines and 8 methods costs, and heap what is alive in the
	// middle of a report, however many files it has.
	limitAllocations = 130
	limitHeap        = 8 << 20
)

var limitSource = bytes.Repeat([]byte("a line;\n"), 41)

// large streams a report of many files, so that nothing but the reader holds any of it.
func large(tb testing.TB, files int) *report.Reader {
	from, to := io.Pipe()
	head, _, _ := strings.Cut(testdata(tb, "report.json"), `"app/Foo.php":{`)
	var file strings.Builder
	file.WriteString(`":{"sha256":"` + report.DigestOf(limitSource).String() + `","lines":{`)
	for line := 1; line <= 40; line++ {
		fmt.Fprintf(&file, `"%d":[0,1],`, line)
	}
	file.WriteString(`"41":[]},"functions":{`)
	for i := range 8 {
		fmt.Fprintf(&file, `"App\\Foo::f%d":{"span":[%d,1,%d,2],"outcomes":[{"id":"o0","site":1,"kind":"IfTrue","line":%d,"span":null,"hits":[0]},{"id":"o1","site":1,"kind":"IfFalse","line":%d,"span":null,"hits":[]}],"loops":[]},`,
			i, i*5+1, i*5+5, i*5+2, i*5+2)
	}
	file.WriteString(`"App\\Foo::last":{"span":[41,1,41,9],"outcomes":[],"loops":[]}}}`)
	go func() {
		_, err := io.WriteString(to, head)
		for i := 0; i < files && err == nil; i++ {
			comma := ","
			if i == 0 {
				comma = ""
			}
			_, err = fmt.Fprintf(to, `%s"app/C%07d.php%s`, comma, i, file.String())
		}
		if err == nil {
			_, err = io.WriteString(to, "}}\n")
		}
		_ = to.CloseWithError(err)
	}()
	r, err := report.Open(from)
	if err != nil {
		tb.Fatal(err)
	}
	return r
}

// watcher measures what is alive as every hundredth file is read.
type watcher struct {
	read int
	most uint64
}

func (w *watcher) wanted(string) bool {
	if w.read++; w.read%100 == 0 {
		runtime.GC()
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		w.most = max(w.most, now.HeapAlloc)
	}
	return true
}

func TestLimitsOfAConversion(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	for format := range formats {
		run := func(files int, seen *watcher) uint64 {
			aside, err := os.Create(t.TempDir() + "/aside")
			if err != nil {
				t.Fatal(err)
			}
			defer aside.Close()
			with := Options{Format: Format(format), Code: everyLineOf, Threshold: DefaultThreshold, Scratch: aside, Read: func(string) ([]byte, error) { return limitSource, nil }}
			if seen != nil {
				with.Wanted = seen.wanted
			}
			from := large(t, files)
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if err := writeAny(io.Discard, from, with); err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			return after.Mallocs - before.Mallocs
		}
		each := (run(limitFiles, nil) - run(limitFiles/2, nil)) / (limitFiles / 2)
		var seen watcher
		run(limitFiles, &seen)
		t.Logf("%s: %d allocations for each file, %d KB alive at most", Format(format), each, seen.most>>10)
		if each > limitAllocations {
			t.Errorf("%s: %d allocations for each file, over the limit of %d", Format(format), each, limitAllocations)
		}
		if seen.read != limitFiles || seen.most > limitHeap {
			t.Errorf("%s: %d bytes alive, over the limit of %d", Format(format), seen.most, limitHeap)
		}
	}
}
