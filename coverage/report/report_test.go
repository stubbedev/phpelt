package report

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func input(name, document string) Input { return Input{name, strings.NewReader(document)} }

func inputs(documents ...string) (all []Input) {
	for i, document := range documents {
		all = append(all, input(string(rune('a'+i))+".json", document))
	}
	return all
}

func merged(tb testing.TB, documents ...string) string {
	tb.Helper()
	var out bytes.Buffer
	if err := Merge(&out, inputs(documents...)...); err != nil {
		tb.Fatal(err)
	}
	return out.String()
}

// again reads a report and writes it.
func again(document string) (string, error) {
	var out bytes.Buffer
	err := Merge(&out, input("a.json", document))
	return out.String(), err
}

func same(tb testing.TB, got, want string) {
	tb.Helper()
	if got != want {
		tb.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

func TestCanonicalReportsAreWrittenAsTheyWere(t *testing.T) {
	example := testdata(t, "example.json")
	documents := []string{example}
	for _, c := range cases(t, "schema_accepted.cases", 2) {
		documents = append(documents, swap(t, example, c[0], c[1]))
	}
	encoded := example
	for _, c := range cases(t, "schema_encoded.cases", 2) {
		encoded = swap(t, encoded, c[0], c[1])
	}
	for _, kind := range kindNames {
		if kind != MatchArm.String() && kind != SwitchCase.String() {
			documents = append(documents, swap(t, example, `"CoalesceFallback"`, `"`+kind+`"`))
		}
	}
	for _, document := range append(documents, encoded) {
		got, err := again(document)
		if err != nil {
			t.Fatalf("%v in %s", err, document)
		}
		same(t, got, document)
	}
}

func TestUnsoundReportsAreRefused(t *testing.T) {
	example := testdata(t, "example.json")
	all := append(cases(t, "schema_rejected.cases", 3), cases(t, "schema_parser_only.cases", 3)...)
	all = append(all, []string{"more after the end", "}}}}}\n", "}}}}}\n{}"}, []string{"a member after the files", "}}}}}\n", `}}}},"extra":1}`},
		[]string{"a function twice", `"App\\Foo::bar":{`, `"App\\Foo::bar":{"span":null,"outcomes":[],"loops":[]},"App\\Foo::bar":{`})
	for _, c := range all {
		if _, err := again(swap(t, example, c[1], c[2])); err == nil {
			t.Errorf("%s: read", c[0])
		}
	}
	withPaths := testdata(t, "paths.json")
	same(t, merged(t, withPaths), withPaths)
	for _, c := range cases(t, "paths_rejected.cases", 3) {
		if _, err := again(swap(t, withPaths, c[1], c[2])); err == nil {
			t.Errorf("%s: read", c[0])
		}
	}
}

func TestVersions(t *testing.T) {
	const bucket = `,{"bucket":"providers","class":"Tests\\Unit\\FooTest"}`
	second := swap(t, swap(t, testdata(t, "example.json"), bucket, ""), "[2]", "[1]")
	first := swap(t, second, V2.String(), V1.String())
	r, err := Open(strings.NewReader(first))
	if err != nil || r.Version() != V1 {
		t.Fatalf("%v, version %v", err, r.Version())
	}
	same(t, merged(t, first), second)
	same(t, merged(t, first, second), second)
	if _, err := again(swap(t, testdata(t, "paths.json"), V2.String(), V1.String())); err == nil {
		t.Error("version 1 has no paths")
	}
	_, err = Open(strings.NewReader(`{"schema":"opcov-report/3","entirely":"different"}`))
	if _, refused := errors.AsType[*Refusal](err); !refused || !strings.Contains(err.Error(), "opcov-report/3") || !strings.Contains(err.Error(), "opcov-report/2") {
		t.Errorf("a newer version: %v", err)
	}
	for _, schema := range []string{"coverage/1", "opcov-report/0", "opcov-report/02", "opcov-report/"} {
		_, err := Open(strings.NewReader(`{"schema":"` + schema + `"}`))
		if _, refused := errors.AsType[*Refusal](err); err == nil || refused {
			t.Errorf("%s: %v", schema, err)
		}
	}
}

func TestFunctionsInAnyOrder(t *testing.T) {
	example := testdata(t, "example.json")
	const key, other = `"functions":{`, `"App\\Foo::zed":{"span":null,"outcomes":[],"loops":[]}`
	want := swap(t, example, `"second":[]}]}}`, `"second":[]}]},`+other+`}`)
	same(t, merged(t, swap(t, example, key, key+other+",")), want)
}

func TestPathsWithSignsOfJSON(t *testing.T) {
	head, tail := testdata(t, "stream_head.json"), "}}\n"
	var files []string
	for _, c := range cases(t, "tricky_paths.cases", 1) {
		files = append(files, `"`+c[0]+`":{"sha256":"`+strings.Repeat("a", 64)+`","lines":{"3":[1]},"functions":{}}`)
	}
	slices.Sort(files)
	document := head + strings.Join(files, ",") + tail
	same(t, merged(t, document), document)
}

func TestRandomReportsAreReadBack(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		document := newWorld(t, r).run(everybody, 0)
		same(t, merged(t, document), document)
		same(t, merged(t, spaced(document)), document)
		if _, err := again(document[:r.IntN(len(document)-1)]); err == nil {
			t.Error("a part of a report was read")
		}
	})
}

// spaced puts white space wherever JSON takes it.
func spaced(document string) string {
	var out strings.Builder
	quoted := false
	for i := range len(document) {
		c := document[i]
		if !quoted && strings.IndexByte("{}[]:,", c) >= 0 {
			out.WriteString("\n\t " + string(c) + " \r")
			continue
		}
		slashes := 0
		for slashes < i && document[i-1-slashes] == '\\' {
			slashes++
		}
		if c == '"' && slashes%2 == 0 {
			quoted = !quoted
		}
		out.WriteByte(c)
	}
	return out.String()
}

func TestMergeIsTheRunOfAll(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		w := newWorld(t, r)
		whole := w.run(everybody, 0)
		a, b := r.Uint32(), r.Uint32()
		parts := []string{w.run(a, 0), w.run(b, 0), w.run(^(a | b), 0)}
		same(t, merged(t, parts...), whole)
		slices.Reverse(parts)
		same(t, merged(t, parts...), whole)
		same(t, merged(t, merged(t, parts[0], parts[1]), parts[2]), whole)
		same(t, merged(t, whole, whole), whole)
	})
}

func TestMergeOfFilesThatNotAllHave(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		w := newWorld(t, r)
		files := w.files
		var parts []string
		for i := range files {
			w.files = files[i : i+1]
			parts = append(parts, w.run(everybody, 0))
		}
		if len(parts) == 0 {
			return
		}
		all := merged(t, parts...)
		slices.Reverse(parts)
		same(t, merged(t, parts...), all)
	})
}

func refusal(tb testing.TB, err error, names ...string) {
	tb.Helper()
	if _, refused := errors.AsType[*Refusal](err); !refused {
		tb.Fatalf("no refusal: %v", err)
	}
	for _, name := range names {
		if !strings.Contains(err.Error(), name) {
			tb.Errorf("no %q in %q", name, err)
		}
	}
}

func TestMergeRefusesWhatDoesNotFit(t *testing.T) {
	base := testdata(t, "merge_base.json")
	merge := func(a, b string) error { return Merge(new(bytes.Buffer), inputs(a, b)...) }
	for _, c := range cases(t, "merge_header.cases", 3) {
		refusal(t, merge(base, swap(t, base, c[0], c[1])), c[2], "a.json", "b.json")
	}
	for _, c := range cases(t, "merge_conflict.cases", 3) {
		refusal(t, merge(base, swap(t, base, c[0], c[1])), c[2], "app/Foo.php", "a.json", "b.json")
	}
	loop := func(zero string) string {
		return swap(t, base, `"loops":[]`, `"loops":[{"id":"l0","site":3,"kind":"PreTest","line":12,"zero":`+zero+`,"second":[]}]`)
	}
	refusal(t, merge(loop("[]"), loop("null")), "zero of loop l0")
	refusal(t, merge(base, `{"schema":"opcov-report/3"}`), "b.json: ", "opcov-report/3")

	err := merge(base, swap(t, base, "[0]}", "[1]}"))
	if _, refused := errors.AsType[*Refusal](err); err == nil || refused || !strings.HasPrefix(err.Error(), "b.json: app/Foo.php: ") {
		t.Errorf("an unsound report: %v", err)
	}
	if err := Merge(new(bytes.Buffer)); err == nil {
		t.Error("nothing was merged")
	}
}

func TestMergeOfPathsThatNotAllRecorded(t *testing.T) {
	with := testdata(t, "paths.json")
	without, _, _ := strings.Cut(with, `,"paths":{"graph"`)
	without += "}}}}}\n"
	if !strings.Contains(with, NotRecorded.Names()[0]) {
		t.Fatal("the paths have no such gap")
	}
	same(t, merged(t, with, without), with)
	same(t, merged(t, without, with), with)
}

func TestNamesOfFiles(t *testing.T) {
	for _, c := range cases(t, "locate.cases", 3) {
		base := Base{c[0]}
		disk := filepath.FromSlash(c[1])
		name, found := base.Name(disk)
		if !found || name != c[2] || base.Disk(name) != disk {
			t.Errorf("%s below %q is %q, %v", c[1], c[0], name, found)
		}
	}
	for _, c := range cases(t, "outside_root.cases", 1) {
		if name, found := (Base{"/srv/app"}).Name(c[0]); found {
			t.Errorf("%s is %q", c[0], name)
		}
	}
	latin := Base{"/srv/app"}
	disk := filepath.FromSlash("/srv/app/caf\xe9 100%.php")
	if name, _ := latin.Name(disk); name != "caf%E9 100%25.php" || latin.Disk(name) != disk {
		t.Errorf("bytes are named %q", name)
	}
}

func TestEvalHost(t *testing.T) {
	for _, c := range cases(t, "eval_host.cases", 2) {
		if host, found := EvalHost(c[0]); !found || host != c[1] {
			t.Errorf("%s is of %q, %v", c[0], host, found)
		}
	}
	for _, c := range cases(t, "eval_host_none.cases", 1) {
		if host, found := EvalHost(c[0]); found {
			t.Errorf("%s is of %q", c[0], host)
		}
	}
}

func FuzzReport(f *testing.F) {
	f.Add(testdata(f, "example.json"))
	f.Add(testdata(f, "paths.json"))
	f.Fuzz(func(t *testing.T, document string) {
		once, err := again(document)
		if err != nil {
			return
		}
		same(t, merged(t, once), once)
	})
}

func TestListOfPaths(t *testing.T) {
	r, err := Open(strings.NewReader(testdata(t, "paths.json")))
	if err != nil {
		t.Fatal(err)
	}
	var e Entry
	var f File
	if more, err := r.Next(&e); !more || err != nil {
		t.Fatal(more, err)
	}
	if err := r.Decode(&e, &f); err != nil {
		t.Fatal(err)
	}
	paths := f.Functions()[0].Paths
	for _, tc := range []struct {
		without uint32
		want    string
	}{
		{0, "[{0 [7] [0]} {1 [7 8] [1]} {2 [8] []}]"},
		{7, "[{2 [8] []}]"},
		{8, "[{0 [7] [0]}]"},
	} {
		if got, err := paths.List(3, func(outcome uint32) bool { return outcome == tc.without }); err != nil || fmt.Sprint(got) != tc.want {
			t.Errorf("without %d: %v, %v, want %s", tc.without, got, err, tc.want)
		}
	}
	if got, err := paths.List(2, func(uint32) bool { return false }); !errors.Is(err, errTooManyPaths) {
		t.Errorf("%v, %v", got, err)
	}
}
