package impact_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/workspace"
)

// member is a method of a made up project. It runs others that come after it, so the project has no
// recursion and what each test runs is known without running it.
type member struct {
	class string
	name  string
	calls []call
}

// call is how a member runs another: way tells how it is written.
type call struct{ to, way int }

const (
	callStatic = iota
	callObject
	callByName
	callUntyped
	callClassText
	callInherited
	callCallable
	callConstant
	callWays
)

// world is a project: classes that are measured, helpers of the tests that are not, and tests.
type world struct {
	members []member
	tests   []member
	setUp   []call
}

const (
	measured = "App\\C%d"
	helping  = "Tests\\H%d"
)

func invent(r *rand.Rand) world {
	var w world
	const classes, each, helpers = 5, 2, 2
	for i := range classes + helpers {
		class := fmt.Sprintf(helping, i)
		if i%3 != 0 {
			class = fmt.Sprintf(measured, i)
		}
		for m := range each {
			w.members = append(w.members, member{class: class, name: fmt.Sprintf("m%d", m)})
		}
	}
	some := func(from, n int) (calls []call) {
		for range n {
			if from < len(w.members) {
				calls = append(calls, call{from + r.IntN(len(w.members)-from), r.IntN(callWays)})
			}
		}
		return calls
	}
	for i := range w.members {
		w.members[i].calls = some(i+1, r.IntN(3))
	}
	for i := range 6 {
		w.tests = append(w.tests, member{class: fmt.Sprintf("Tests\\T%dTest", i/2), name: fmt.Sprintf("test%d", i), calls: some(r.IntN(len(w.members)), 1)})
	}
	w.setUp = some(len(w.members)/2, 1)
	return w
}

// reached gives the members that run for calls. A constant is read, which runs nothing.
func (w world) reached(calls []call, into map[int]struct{}) {
	for _, c := range calls {
		if c.way == callConstant {
			continue
		}
		if _, twice := into[c.to]; !twice {
			into[c.to] = struct{}{}
			w.reached(w.members[c.to].calls, into)
		}
	}
}

// truth gives the tests that run each member, by position. The first test class has the set up.
func (w world) truth() [][]int {
	by := make([][]int, len(w.members))
	for t, test := range w.tests {
		into := map[int]struct{}{}
		w.reached(test.calls, into)
		if test.class == w.tests[0].class {
			w.reached(w.setUp, into)
		}
		for m := range into {
			by[m] = append(by[m], t)
		}
	}
	return by
}

func (w world) written(calls []call) string {
	var out strings.Builder
	for _, c := range calls {
		to := w.members[c.to]
		class, text := `\`+to.class, strings.ReplaceAll(to.class, `\`, `\\`)
		switch c.way {
		case callStatic:
			fmt.Fprintf(&out, " %s::%s();", class, to.name)
		case callObject:
			fmt.Fprintf(&out, " (new %s())->%s();", class, to.name)
		case callByName:
			fmt.Fprintf(&out, " $n = strrev('%s'); (new %s())->$n();", string([]byte{to.name[1], to.name[0]}), class)
		case callUntyped:
			fmt.Fprintf(&out, " foreach (\\array_reverse([new %s()]) as $o) { $o->%s(); }", class, to.name)
		case callClassText:
			fmt.Fprintf(&out, " $c = '%s'; $c::%s();", text, to.name)
		case callInherited:
			fmt.Fprintf(&out, " %sChild::%s();", class, to.name)
		case callCallable:
			fmt.Fprintf(&out, " \\array_map(['%s', '%s'], [1]);", text, to.name)
		case callConstant:
			fmt.Fprintf(&out, " echo %s::X;", class)
		}
	}
	return out.String()
}

// files writes the project. The member that is mutated does one thing more.
func (w world) files(mutated int) map[string]string {
	classes := map[string]*strings.Builder{}
	add := func(class, head, text string) {
		if classes[class] == nil {
			classes[class] = &strings.Builder{}
			space, name, _ := strings.CutLast(class, `\`)
			fmt.Fprintf(classes[class], "<?php\nnamespace %s;\n%s\n{\n", space, fmt.Sprintf(head, name))
		}
		classes[class].WriteString(text)
	}
	for i, m := range w.members {
		more := ""
		if i == mutated {
			more = " echo 'more';"
		}
		add(m.class, "class %s", fmt.Sprintf("public static function %s() {%s%s return 1; }\n", m.name, w.written(m.calls), more))
	}
	for _, m := range w.members {
		add(m.class+"Child", "class %s extends "+strings.TrimPrefix(m.class, m.class[:strings.LastIndex(m.class, `\`)+1]), "")
	}
	for i, test := range w.tests {
		setUp := ""
		if i == 0 {
			setUp = fmt.Sprintf("protected function setUp(): void {%s }\n", w.written(w.setUp))
		}
		add(test.class, "final class %s extends \\PHPUnit\\Framework\\TestCase", setUp+fmt.Sprintf("public function %s(): void {%s }\n", test.name, w.written(test.calls)))
	}
	files := map[string]string{}
	for class, text := range classes {
		space, name, _ := strings.Cut(class, `\`)
		files[map[string]string{"App": "src/", "Tests": "tests/"}[space]+name+".php"] = text.String() + "}\n"
	}
	return files
}

// report has the lines of the measured members, each of which is on one line.
func (w world) report(dir string, files map[string]string) string {
	names := make([]string, len(w.tests))
	for i, test := range w.tests {
		names[i] = fmt.Sprintf("%q", test.class+"::"+test.name)
	}
	lines := map[string][]string{}
	for m, by := range w.truth() {
		space, name, _ := strings.Cut(w.members[m].class, `\`)
		if space != "App" || len(by) == 0 {
			continue
		}
		path := "src/" + name + ".php"
		at := 1 + strings.Count(files[path][:strings.Index(files[path], "function "+w.members[m].name)], "\n")
		lines[path] = append(lines[path], fmt.Sprintf(`"%d":%s`, at, strings.ReplaceAll(fmt.Sprint(by), " ", ",")))
	}
	var all []string
	for _, path := range slices.Sorted(maps.Keys(lines)) {
		for m, by := range w.truth() {
			space, name, _ := strings.Cut(w.members[m].class, `\`)
			if len(by) == 0 && space == "App" && path == "src/"+name+".php" {
				at := 1 + strings.Count(files[path][:strings.Index(files[path], "function "+w.members[m].name)], "\n")
				lines[path] = append(lines[path], fmt.Sprintf(`"%d":[]`, at))
			}
		}
		slices.Sort(lines[path])
		all = append(all, fmt.Sprintf(`%q:{"sha256":"%x","lines":{%s},"functions":{}}`, path, sha256.Sum256([]byte(files[path])), strings.Join(lines[path], ",")))
	}
	return fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["src"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":[%s],"files":{%s}}`,
		filepath.ToSlash(dir), strings.Join(names, ","), strings.Join(all, ","))
}

func put(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// diff replaces the whole text of a file.
func diff(path, before, after string) string {
	side := func(sign, text string) string {
		return sign + strings.ReplaceAll(strings.TrimSuffix(text, "\n"), "\n", "\n"+sign) + "\n"
	}
	return fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n%s%s", path, path, strings.Count(before, "\n"), strings.Count(after, "\n"), side("-", before), side("+", after))
}

func selected(t *testing.T, dir, text, ran string) *impact.Selection {
	t.Helper()
	host := composer.OSHost()
	of, err := change.FromDiff(host.FS, text, 1, dir)
	if err != nil {
		t.Fatal(err)
	}
	open := func(before bool) func() (*workspace.Opened, error) {
		return func() (*workspace.Opened, error) {
			on := host
			if on.FS = of.After(); before {
				on.FS = of.Before()
			}
			l, err := workspace.Read(on, dir, workspace.Options{})
			if err != nil {
				return nil, err
			}
			return l.Open()
		}
	}
	index, err := report.IndexOfRun(strings.NewReader(ran), int64(len(ran)))
	if err != nil {
		t.Fatal(err)
	}
	baseline, err := impact.Read(t.Context(), index, dir, of, impact.Anew(of))
	if err != nil {
		t.Fatal(err)
	}
	s, err := impact.Select(context.Background(), impact.Question{Change: of, Before: open(true), After: open(false), Project: dir, Ignored: func(string) bool { return false }}, func() (*impact.Baseline, error) { return baseline, nil })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestNoTestThatRunsAChangeIsLeftOut changes each member of made up projects in turn. What each test
// runs is known, so every one that runs the member has to be selected.
func TestNoTestThatRunsAChangeIsLeftOut(t *testing.T) {
	narrowed := 0
	for seed := range uint64(6) {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(dir, os.DirFS("../../internal/cli/testdata/plain/vendor/..")); err != nil {
			t.Fatal(err)
		}
		for _, old := range []string{"src", "tests"} {
			if err := os.RemoveAll(filepath.Join(dir, old)); err != nil {
				t.Fatal(err)
			}
		}
		w := invent(rand.New(rand.NewPCG(seed, 1)))
		before := w.files(-1)
		put(t, dir, map[string]string{"composer.json": `{"autoload": {"psr-4": {"App\\": "src/"}}, "autoload-dev": {"psr-4": {"Tests\\": "tests/"}}}`})
		put(t, dir, before)
		report := w.report(dir, before)
		for m, by := range w.truth() {
			after := w.files(m)
			var path string
			for name := range after {
				if after[name] != before[name] {
					path = name
				}
			}
			put(t, dir, map[string]string{path: after[path]})
			s := selected(t, dir, diff(path, before[path], after[path]), report)
			put(t, dir, map[string]string{path: before[path]})
			if s.Every {
				continue
			}
			if len(s.Tests) < len(w.tests) {
				narrowed++
			}
			for _, i := range by {
				test := w.tests[i]
				if !slices.Contains(s.Tests, test.class+"::"+test.name) && !slices.Contains(s.Classes, test.class) {
					t.Errorf("seed %d: %s::%s runs %s::%s, and is not selected: %+v\n%s", seed, test.class, test.name, w.members[m].class, w.members[m].name, s, w.written(test.calls))
				}
			}
		}
	}
	if narrowed == 0 {
		t.Error("no change selected less than every test")
	}
	t.Log(narrowed)
}
