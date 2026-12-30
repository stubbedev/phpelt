package convert

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	version  = "1.2.3"
	root     = "/srv/app"
	foo      = "/srv/app/app/Foo.php"
	evalFile = "app/Foo.php(12) : eval()'d code #0123456789abcdef"
)

func testdata(tb testing.TB, name string) string {
	tb.Helper()
	src, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		tb.Fatal(err)
	}
	return string(src)
}

// memory is scratch that is not a file.
type memory struct{ bytes.Buffer }

func (m *memory) ReadAt(p []byte, at int64) (int, error) {
	n := copy(p, m.Bytes()[at:])
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

// ignoring leaves out the same lines of every file.
type ignoring []uint32

func (i ignoring) Ignored(string, []byte) ([]uint32, error) { return i, nil }

// everyLine has each line of a source run on its own.
type everyLine struct{}

func (everyLine) Statements(_ string, src []byte, _ codecoverage.Release) (is codecoverage.File, err error) {
	is.Lines = bytes.Count(src, []byte("\n")) + 1
	for i := range is.Lines {
		is.Executable = append(is.Executable, codecoverage.Line{Number: uint32(i) + 1, Group: uint32(i) + 1})
	}
	return is, nil
}

func converted(document string, with Options) (string, error) {
	from, err := report.Open(strings.NewReader(document))
	if err != nil {
		return "", err
	}
	with.Version, with.Scratch = cmp.Or(with.Version, version), &memory{}
	with.Statements = everyLine{}
	if with.Read == nil {
		with.Read = func(path string) ([]byte, error) {
			return os.ReadFile(filepath.Join("testdata", strings.TrimPrefix(path, root)))
		}
	}
	var out bytes.Buffer
	err = Write(&out, from, with)
	return out.String(), err
}

func must(tb testing.TB, document string, with Options) string {
	tb.Helper()
	out, err := converted(document, with)
	if err != nil {
		tb.Fatal(err)
	}
	return out
}

func swap(tb testing.TB, text string, pairs ...string) string {
	tb.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			tb.Fatalf("no %q in %s", pairs[i], text)
		}
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

// withBuckets has buckets that ran what no test did.
func withBuckets(tb testing.TB) string {
	return swap(tb, testdata(tb, "report.json"),
		`"T\\B::two"]`, `"T\\B::two",{"bucket":"providers","class":"T\\A"},{"bucket":"between_tests"}]`,
		`"9":[0,1]`, `"9":[0,1,2,3]`, `"21":[]`, `"21":[2,3]`,
		`"kind":"LoopExit","line":13,"span":null,"hits":[]`, `"kind":"LoopExit","line":13,"span":null,"hits":[3]`)
}

func TestFormats(t *testing.T) {
	for name, document := range map[string]string{"plain": testdata(t, "report.json"), "buckets": withBuckets(t)} {
		for format, golden := range map[Format]string{Clover: "report.clover.xml", Cobertura: "report.cobertura.xml", Lcov: "report.lcov"} {
			want := strings.ReplaceAll(testdata(t, golden), "{{version}}", version)
			if got := must(t, document, Options{Format: format}); got != want {
				t.Errorf("%s with %s:\n%s\nwant:\n%s", format, name, got, want)
			}
		}
	}
	if got, want := must(t, withBuckets(t), Options{Format: HTML}), testdata(t, "report.html"); got != want {
		t.Errorf("html:\n%s\nwant:\n%s", got, want)
	}
}

func TestBranchesThatWereNotReached(t *testing.T) {
	got := must(t, swap(t, testdata(t, "report.json"), `"13":[1]`, `"13":[]`), Options{Format: Lcov})
	for _, want := range []string{"BRDA:13,4,6,-\n", "BRDA:13,4,5,1\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in %s", want, got)
		}
	}
}

func TestEvaluatedCodeIsLeftOut(t *testing.T) {
	document := testdata(t, "report.json")
	evaluated := swap(t, document, "}}}\n", `},"`+evalFile+`":{"sha256":"`+strings.Repeat("a", 64)+`","lines":{"1":[0]},"functions":{}}}}`+"\n")
	for format := range names {
		with := Options{Format: Format(format)}
		if got, want := must(t, evaluated, with), must(t, document, with); got != want {
			t.Errorf("%s:\n%s\nwant:\n%s", with.Format, got, want)
		}
	}
}

func TestIgnoredLinesAreLeftOut(t *testing.T) {
	with := Options{Annotations: ignoring{13, 14, 19, 20, 21}}
	for format, gone := range map[Format][]string{
		Lcov:      {"DA:13,", "DA:14,", "DA:21,", "BRDA:13,", `App\Foo::baz`},
		Clover:    {`<line num="13"`, `<line num="14"`, `<line num="21"`, `name="baz"`},
		Cobertura: {`<line number="13"`, `<line number="14"`, `<line number="21"`, `<method name="baz"`},
		HTML:      {`<td class="n">13</td><td class="t">1</td>`, `<td class="n">14</td><td class="t">1</td>`, `<td class="n">21</td><td class="t">0</td>`},
	} {
		all := must(t, testdata(t, "report.json"), Options{Format: format})
		with.Format = format
		left := must(t, testdata(t, "report.json"), with)
		for _, part := range gone {
			if !strings.Contains(all, part) || strings.Contains(left, part) {
				t.Errorf("%s: %q is there before %v, after %v", format, part, strings.Contains(all, part), strings.Contains(left, part))
			}
		}
	}
}

func TestOnlyWantedFiles(t *testing.T) {
	for format := range names {
		got := must(t, testdata(t, "report.json"), Options{Format: Format(format), Wanted: func(path string) bool { return path != foo }})
		if strings.Contains(got, "Foo.php") {
			t.Errorf("%s has the file:\n%s", Format(format), got)
		}
	}
}

func TestSourcesOfAnotherTime(t *testing.T) {
	stale := func(string) ([]byte, error) { return []byte("<?php\n"), nil }
	missing := func(path string) ([]byte, error) {
		return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
	}
	for _, with := range []Options{
		{Format: HTML, Read: stale},
		{Format: HTML, Read: missing},
		{Format: Lcov, Read: stale, Annotations: ignoring{}},
		{Format: Clover, Read: missing, Annotations: ignoring{}},
	} {
		if _, err := converted(testdata(t, "report.json"), with); err == nil || !strings.Contains(err.Error(), foo) {
			t.Errorf("%s: %v", with.Format, err)
		}
	}
}

func TestPathsWithSignsOfXML(t *testing.T) {
	document := strings.ReplaceAll(testdata(t, "report.json"), "app/Foo.php", "app/A&B<'>\\\"\\t.php")
	for format, want := range map[Format]string{
		Clover:    `<file name="/srv/app/app/A&amp;B&lt;&apos;&gt;&quot;&#9;.php"`,
		Cobertura: `filename="app/A&amp;B&lt;&apos;&gt;&quot;&#9;.php"`,
	} {
		if got := must(t, document, Options{Format: format}); !strings.Contains(got, want) {
			t.Errorf("no %s in %s", want, got)
		}
		if _, err := converted(strings.ReplaceAll(document, "A&B", "\\u0001"), Options{Format: format}); err == nil || !strings.Contains(err.Error(), "U+0001") {
			t.Errorf("%s: %v", format, err)
		}
	}
}

func TestBytesThatAreNotUTF8(t *testing.T) {
	for src, want := range map[string]string{
		"é": "é", "a\xe9b": "a\ufffdb", "\xe2\x82A": "\ufffdA", "\xe0\x80\x80": "\ufffd\ufffd\ufffd",
		"\xf0\x9f\x98": "\ufffd", "\xed\xa0\x80": "\ufffd\ufffd\ufffd", "\xff\xc3": "\ufffd\ufffd", "\ufffd\xc3\xa9": "\ufffdé",
	} {
		if got := utf8Text([]byte(src)); got != want {
			t.Errorf("%q is %q, want %q", src, got, want)
		}
	}
}

func TestFunctionsWithinOthers(t *testing.T) {
	functions := `"App\\Foo::bar":{"span":[1,1,20,2],"outcomes":[],"loops":[]},"App\\Foo::same":{"span":[5,1,9,2],"outcomes":[],"loops":[]},` +
		`"class@anonymous@app/Foo.php:12-18::run":{"span":[13,1,17,2],"outcomes":[],"loops":[]},` +
		`"{closure}@app/Foo.php:5-9":{"span":null,"outcomes":[],"loops":[]},"{closure}@app/Foo.php:14-15":{"span":null,"outcomes":[],"loops":[]},"{closure}@app/Foo.php:30-31":{"span":null,"outcomes":[],"loops":[]}`
	document, _, _ := strings.Cut(testdata(t, "report.json"), `"lines":`)
	document += `"lines":{"2":[0],"6":[1],"13":[0],"14":[0,1],"19":[1],"25":[0],"30":[]},"functions":{` + functions + "}}}}\n"
	from, err := report.Open(strings.NewReader(document))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	err = report.Each(from, func(f *report.File, v *view) error {
		v.of(f, from.Header().Tests)
		return nil
	}, func(v *view) error {
		for i := range v.functions {
			f := &v.functions[i]
			text := fmt.Appendf(nil, "%s of %q by %d:", f.key, f.unit, f.tests)
			for at := f.first; at != none; at = v.lines[at].next {
				text = fmt.Appendf(text, " %d", v.lines[at].number)
			}
			got = append(got, string(text))
		}
		return nil
	})
	want := []string{
		`App\Foo::bar of "App\\Foo" by 2: 2 19`,
		`App\Foo::same of "App\\Foo" by 1: 6`,
		`class@anonymous@app/Foo.php:12-18::run of "class@anonymous@app/Foo.php:12-18" by 1: 13`,
		`{closure}@app/Foo.php:5-9 of "App\\Foo" by 0:`,
		`{closure}@app/Foo.php:14-15 of "class@anonymous@app/Foo.php:12-18" by 2: 14`,
		`{closure}@app/Foo.php:30-31 of "" by 0: 30`,
	}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("%v\n%s\nwant:\n%s", err, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
