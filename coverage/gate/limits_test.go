//go:build !race

package gate_test

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
)

const (
	limitFiles = 20000
	limitTests = 200

	// Allocations hold what a file costs that is not asked for, with those of writing it here, and heap what is alive of a report
	// with so many files.
	limitAllocations = 7
	limitHeap        = 8 << 20

	limitSource = "<?php\nfunction last(int $a): int\n{\n    return $a ? 1 : 2;\n}\n"
	limitHead   = `{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":true,"vm":"HYBRID"},"settings":{"collect_paths":["app"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":"/srv/app"},"tests":[`
)

// stream writes a report of many files, the last of which has a function to check.
func stream(to io.Writer, files int) error {
	var tests, hits strings.Builder
	for i := range limitTests {
		if i > 0 {
			tests.WriteString(",")
			hits.WriteString(",")
		}
		fmt.Fprintf(&tests, `"T::t%04d"`, i)
		fmt.Fprint(&hits, i)
	}
	body := fmt.Sprintf(`":{"sha256":"%s","lines":{"4":[%s]},"functions":{"last":{"span":null,"outcomes":[{"id":"o0","site":1,"kind":"IfTrue","line":4,"span":null,"hits":[%[2]s]},{"id":"o1","site":1,"kind":"IfFalse","line":4,"span":null,"hits":[]}],"loops":[]}}}`,
		report.DigestOf([]byte(limitSource)), hits.String())
	_, err := io.WriteString(to, limitHead+tests.String()+`],"files":{`)
	for i := 0; i < files && err == nil; i++ {
		comma := ","
		if i == 0 {
			comma = ""
		}
		_, err = fmt.Fprintf(to, `%s"app/C%07d.php%s`, comma, i, body)
	}
	if err == nil {
		_, err = io.WriteString(to, "}}\n")
	}
	return err
}

type oneFile struct{ gate.Declarations }

func (p oneFile) Read(_ string, use func(*gate.Code) error) error {
	tree, err := parser.Parse(limitSource, token.PHP85)
	if err != nil {
		return err
	}
	return use(gate.Parsed(compiled.Source{Tree: tree, Text: limitSource, Names: names.Resolve(tree, limitSource), Branches: branches.Find(tree, limitSource)}, p.Declarations))
}

func TestLimitsOfTheGate(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var alive uint64
	run := func(files int) uint64 {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		in, err := os.Create(filepath.Join(t.TempDir(), "report.json"))
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		if err := stream(in, files); err != nil {
			t.Fatal(err)
		}
		size, err := in.Seek(0, io.SeekCurrent)
		if err != nil {
			t.Fatal(err)
		}
		from, err := report.IndexOf(in, size)
		if err != nil {
			t.Fatal(err)
		}
		last := touched.File{Path: fmt.Sprintf("/srv/app/app/C%07d.php", files-1), Extent: touched.Parts, Lines: []touched.Lines{{First: 4, Last: 4}}}
		found, err := gate.Check(from, gate.Request{Files: []gate.Wanted{{File: last}}}, oneFile{})
		if err != nil {
			t.Fatal(err)
		}
		if found.Functions() != 1 || found.Findings() != 1 {
			t.Errorf("%d findings in %d functions", found.Findings(), found.Functions())
		}
		runtime.ReadMemStats(&after)
		runtime.GC()
		var now runtime.MemStats
		runtime.ReadMemStats(&now)
		alive = now.HeapAlloc
		runtime.KeepAlive(from)
		return after.Mallocs - before.Mallocs
	}
	each := float64(run(limitFiles)-run(limitFiles/2)) / (limitFiles / 2)
	run(limitFiles)
	t.Logf("%.2f allocations for each file, %d KB alive", each, alive>>10)
	if each > limitAllocations {
		t.Errorf("%.2f allocations for each file, over the limit of %d", each, limitAllocations)
	}
	if alive > limitHeap {
		t.Errorf("%d bytes alive, over the limit of %d", alive, limitHeap)
	}
}
