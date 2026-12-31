//go:build !race

package server_test

import (
	"crypto/sha256"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpelt/protocol"
)

// limits of what a report of many files may add to an open file.
const (
	coveredFiles       = 20000
	mostHeldOfReport   = 24 << 20
	mostAllocatedByKey = 1 << 20
	mostTimeOfKey      = 50 * time.Millisecond
)

func TestLimitsOfAKeystrokeWithAReport(t *testing.T) {
	e := edit(t, everything(), tested(nil))
	e.open(cartFile, cart)
	live := func() int64 {
		var now runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&now)
		return int64(now.HeapAlloc)
	}
	e.hinted(cartFile)
	before := live()
	var files strings.Builder
	for i := range coveredFiles {
		fmt.Fprintf(&files, `,"src/Other%05d.php":{"sha256":"%x","lines":{"5":[2]},"functions":{}}`, i, sha256.Sum256(nil))
	}
	e.renew(strings.Replace(e.report(cart, cartLines), `,"src/Page.php"`, files.String()+`,"src/Page.php"`, 1))
	files.Reset()
	hints := func() string { return e.hinted(cartFile) }
	e.awaits("the report", hints, "15:9-18 uncovered line")
	held := live() - before
	const keys = 40
	var was, is runtime.MemStats
	runtime.ReadMemStats(&was)
	began := time.Now()
	for i := range keys {
		e.replace(cartFile, "return 1;", fmt.Sprintf("return 1%d;", i))
		if got := hints(); !strings.Contains(got, "15:9-18 uncovered line") {
			t.Fatal(got)
		}
		e.replace(cartFile, fmt.Sprintf("return 1%d;", i), "return 1;")
	}
	took := time.Since(began) / keys
	runtime.ReadMemStats(&is)
	allocated := (is.TotalAlloc - was.TotalAlloc) / keys
	t.Logf("a report of %d files holds %d bytes; a key takes %s and allocates %d bytes", coveredFiles, held, took, allocated)
	if held > mostHeldOfReport || allocated > mostAllocatedByKey || took > mostTimeOfKey {
		t.Errorf("more than %d, %s and %d", mostHeldOfReport, mostTimeOfKey, mostAllocatedByKey)
	}
	if _, err := try(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: e.id(cartFile)}); err != nil {
		t.Error(err)
	}
}
