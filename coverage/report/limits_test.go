//go:build !race

package report

import (
	"fmt"
	"io"
	"runtime"
	"testing"
)

const (
	limitFiles = 1000
	limitTests = 2000

	// Allocations hold what a file of 40 lines and 8 functions costs, and heap what is alive in the
	// middle of a report, however many files it has.
	limitAllocations = 8
	limitHeap        = 4 << 20
)

// large streams a report of many files, so that nothing but the reader holds any of it.
func large(files int) io.Reader {
	from, to := io.Pipe()
	h := Header{Generator: Generator{Opcov: "1.0.0", PHP: "8.5.12"}, Base: Base{"/srv/app"}}
	for i := range limitTests {
		h.Tests.all = append(h.Tests.all, Subject{Test, fmt.Sprintf("Tests\\C%05d::test", i)})
	}
	hits := make(Hits, 0, limitTests/20)
	for i := uint32(0); i < limitTests; i += 20 {
		hits = append(hits, i)
	}
	go func() {
		w := &writer{out: to}
		err := w.begin(&h)
		for i := 0; i < files && err == nil; i++ {
			f := File{path: fmt.Sprintf("app/C%07d.php", i)}
			for line := range uint32(40) {
				f.lines = append(f.lines, Line{line + 1, hits})
			}
			for fn := range uint32(8) {
				key, _ := parseKey(fmt.Sprintf("App\\C%07d::f%d", i, fn))
				f.functions = append(f.functions, Function{
					Key: key, Span: Span{fn*5 + 1, 1, fn*5 + 5, 2},
					Outcomes: []Outcome{{ID: 0, Line: fn*5 + 2, Kind: IfTrue, Hits: hits}, {ID: 1, Line: fn*5 + 2, Kind: IfFalse}},
				})
			}
			err = w.file(&f)
		}
		if err == nil {
			err = w.end()
		}
		_ = to.CloseWithError(err)
	}()
	return from
}

// watcher takes what is written, and measures what is alive now and then.
type watcher struct {
	writes int
	most   uint64
}

func (w *watcher) Write(p []byte) (int, error) {
	if w.writes++; w.writes%250 == 0 {
		runtime.GC()
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		w.most = max(w.most, now.HeapAlloc)
	}
	return len(p), nil
}

func TestLimitsOfAMerge(t *testing.T) {
	measure := func(out io.Writer, inputs ...Input) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if err := Merge(out, inputs...); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		return after.Mallocs - before.Mallocs
	}
	writing := func(files int) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _ = io.Copy(io.Discard, large(files))
		runtime.ReadMemStats(&after)
		return after.Mallocs - before.Mallocs
	}
	merging := func(files int) uint64 {
		return measure(io.Discard, Input{"a", large(files)}, Input{"b", large(files)}) - 2*writing(files)
	}
	each := (merging(limitFiles) - merging(limitFiles/2)) / limitFiles
	t.Logf("%d allocations for each file of two reports", each)
	if each > limitAllocations {
		t.Errorf("%d allocations for each file, over the limit of %d", each, limitAllocations)
	}

	var seen watcher
	measure(&seen, Input{"a", large(4 * limitFiles)}, Input{"b", large(4 * limitFiles)})
	t.Logf("%d KB alive at most", seen.most>>10)
	if seen.writes < 4*limitFiles || seen.most > limitHeap {
		t.Errorf("%d bytes alive, over the limit of %d", seen.most, limitHeap)
	}
}
