package cli_test

import (
	"flag"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "write the expected output again")

// edit is one change of a file: a text in it that becomes another, a new text for all of it, or none.
type edit struct {
	path     string
	from, to string
	gone     bool
}

// settled is how long after a change a project can be kept.
const settled = 60 * time.Millisecond

// repository copies a project of testdata into a repository of git with one commit.
func repository(t *testing.T, name string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "project")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "--quiet")
	commit(t, dir)
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func commit(t *testing.T, dir string) {
	t.Helper()
	git(t, dir, "add", "--all", "--force")
	git(t, dir, "commit", "--quiet", "--message", "one")
}

func apply(t *testing.T, dir string, edits ...edit) {
	t.Helper()
	for _, e := range edits {
		path := filepath.Join(dir, filepath.FromSlash(e.path))
		if e.gone {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		text := e.to
		if e.from != "" {
			text = changed(t, read(t, path), e.from, e.to)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// golden compares an output with testdata/golden.
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "golden", name)
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := read(t, path); got != want {
		t.Errorf("%s: got\n%s\nand not\n%s", name, got, want)
	}
}

func TestUses(t *testing.T) {
	vat := edit{path: "src/Vat.php", from: "self::PERCENT, 100", to: "self::PERCENT, 100) + (0"}
	report := edit{path: "app/Services/Report.php", from: "return '';\n    }\n}\n\nclass Inheriting", to: "return ' ';\n    }\n}\n\nclass Inheriting"}
	for _, c := range []struct {
		name, project string
		edits         []edit
		args          []string
	}{
		{"member", "plain", nil, []string{"Shop\\Cart::total()", "--depth", "0"}},
		{"line", "plain", nil, []string{"src/Cart.php:20"}},
		{"file", "plain", nil, []string{"src/Vat.php", "--format", "files"}},
		{"function", "plain", nil, []string{"Shop\\cents", "--format", "json"}},
		{"nothing", "plain", nil, nil},
		{"body", "plain", []edit{vat}, []string{"--depth", "2"}},
		{"body-below", "plain", []edit{vat}, []string{"--depth", "0", "--path", "tests"}},
		{"removed", "plain", []edit{{path: "src/Cart.php", from: "    public function isEmpty(): bool\n    {\n        return $this->items === [];\n    }\n"}}, []string{"--format", "markdown"}},
		{"unknown", "plain", []edit{{path: "README.md", to: "Two shops.\n"}, {path: "src/New.php", to: "<?php\n\nnamespace Shop;\n\nfinal class Fresh\n{\n}\n"}}, nil},
		{"laravel", "laravel", nil, []string{"App\\Services\\Report::render", "--depth", "2"}},
		{"laravel-job", "laravel", nil, []string{"App\\Jobs\\SendDigest::handle", "--depth", "0"}},
		{"laravel-change", "laravel", []edit{report}, []string{"--format", "markdown"}},
		{"symfony", "symfony", nil, []string{"App\\Controller\\Status::index", "--depth", "0"}},
		{"symfony-route", "symfony", []edit{{path: "src/Controller/PostController.php", from: "$this->bus->dispatch(new SendInvoice($id));", to: "$this->bus->dispatch(new SendInvoice(1));"}}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := repository(t, c.project)
			apply(t, dir, c.edits...)
			exit, out, told := run(dir, "", false, append([]string{"uses"}, c.args...)...)
			if exit != 0 || told != "" {
				t.Fatalf("exit %d: %s", exit, told)
			}
			golden(t, "uses-"+c.name, out)
		})
	}
}

// TestAnalyzeKeeps compares what is found again with what an analysis from nothing finds, before and after an edit.
func TestAnalyzeKeeps(t *testing.T) {
	dir, cache := repository(t, "plain"), t.TempDir()
	apply(t, dir, edit{path: "src/Wrong.php", to: wrong}, edit{path: "tests/Wrong.php", to: wrong})
	same := func(what string) {
		t.Helper()
		for _, args := range [][]string{{"analyze"}, {"analyze"}, {"analyze", "src"}, {"analyze", "--format", "json"}, {"analyze", "--level", "0"}, {"analyze", "--level", "0"}} {
			wantExit, want, wantTold := run(dir, "", false, args...)
			got, out, told := cached(cache, dir, "", false, args...)
			if got != wantExit || out != want || told != wantTold {
				t.Errorf("%s, %v: exit %d and\n%s%s\nand not %d and\n%s%s", what, args, got, out, told, wantExit, want, wantTold)
			}
		}
		kinds := map[string]int{}
		for path := range keptProjects(t, cache) {
			kinds[filepath.Ext(path)]++
		}
		if !maps.Equal(kinds, map[string]int{".state": 2, ".findings": 2}) {
			t.Errorf("%s: kept are %v, want a state and the findings for each level", what, kinds)
		}
	}
	time.Sleep(settled)
	same("two files more are wrong")
	apply(t, dir, edit{path: "src/Wrong.php", gone: true}, edit{path: "tests/Wrong.php", to: clean})
	time.Sleep(settled)
	same("they are right or gone")
}

// TestUsesOfAKeptProject asks a project that was kept, and again after it changed.
func TestUsesOfAKeptProject(t *testing.T) {
	for _, c := range []struct {
		name, project string
		args          []string
		edit          edit
	}{
		{"member", "plain", []string{"Shop\\Cart::total()", "--depth", "0"}, edit{path: "src/Late.php", to: "<?php\n\nnamespace Shop;\n\nfunction late(Cart $cart): int\n{\n    return $cart->total();\n}\n"}},
		{"line", "plain", []string{"src/Cart.php:20"}, edit{path: "src/Cart.php", from: "<?php\n", to: "<?php\n\n"}},
		{"file", "plain", []string{"src/Vat.php", "--format", "files"}, edit{path: "src/Cart.php", gone: true}},
		{"laravel", "laravel", []string{"App\\Services\\Report::render", "--depth", "2"}, edit{path: "app/Services/Report.php", from: "<?php\n", to: "<?php\n\n"}},
		{"symfony", "symfony", []string{"App\\Controller\\Status::index", "--depth", "0"}, edit{path: "src/Controller/Late.php", to: "<?php\n\nnamespace App\\Controller;\n\nfinal class Late\n{\n    public function index(Status $status): mixed\n    {\n        return $status->index();\n    }\n}\n"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir, cache := repository(t, c.project), t.TempDir()
			args := append([]string{"uses"}, c.args...)
			ask := func(stays bool) (out string) {
				t.Helper()
				time.Sleep(settled)
				before := keptProjects(t, cache)
				exit, out, told := cached(cache, dir, "", false, args...)
				if exit != 0 || told != "" {
					t.Fatalf("exit %d: %s", exit, told)
				}
				after := keptProjects(t, cache)
				if len(after) != 1 {
					t.Fatalf("%d projects are kept", len(after))
				}
				if same := maps.Equal(before, after); same != stays {
					t.Errorf("what is kept stays: %t, want %t", same, stays)
				}
				return out
			}
			golden(t, "uses-"+c.name, ask(false))
			golden(t, "uses-"+c.name, ask(true))
			apply(t, dir, c.edit)
			_, want, _ := run(dir, "", false, args...)
			// The second question about the same edit has it kept, and the third is answered from that.
			for _, stays := range []bool{true, false, true} {
				if got := ask(stays); got != want {
					t.Errorf("after an edit: got\n%s\nand not\n%s", got, want)
				}
			}
		})
	}
}

// TestAChangeOfAKeptProject compares what is told of a change by what is kept with what is told by reading both sides of it.
func TestAChangeOfAKeptProject(t *testing.T) {
	dir, cache := repository(t, "plain"), t.TempDir()
	base := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	compare := func(what string, commands ...[]string) {
		t.Helper()
		time.Sleep(settled)
		for _, args := range commands {
			for _, asked := range []string{"first", "second", "third"} {
				wantExit, want, wantTold := run(dir, "", false, args...)
				got, out, told := cached(cache, dir, "", false, args...)
				if got != wantExit || out != want || told != wantTold {
					t.Errorf("%s, %v for the %s time: exit %d and\n%s%s\nand not %d and\n%s%s", what, args, asked, got, out, told, wantExit, want, wantTold)
				}
			}
		}
	}
	uses, graph, impact := []string{"uses", "--depth", "0"}, []string{"graph", "--format", "json"}, []string{"coverage", "impact", "--format", "json"}
	compare("nothing changed", uses, graph, impact)
	apply(t, dir, edit{path: "src/Vat.php", from: "self::PERCENT, 100", to: "self::PERCENT, 100) + (0"})
	compare("a body", graph, uses, impact)
	apply(t, dir, edit{path: "src/Vat.php", gone: true}, edit{path: "src/deep/er/Late.php", to: "<?php\n\nnamespace Shop;\n\nfunction late(Cart $cart): int\n{\n    return $cart->total() + Vat::of(1);\n}\n"})
	compare("a file is gone and one is new", uses, graph, impact)
	commit(t, dir)
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	compare("it is committed", graph, append(graph, "--base", base), append(impact, "--base", base))
	git(t, dir, "checkout", "--quiet", base)
	compare("another version is on disk", graph, append(graph, "--base", base, "--head", head), append(uses, "--base", base, "--head", head))
	apply(t, dir, edit{path: "composer.json", from: "{", to: "{ "})
	compare("the manifest is another", graph, uses)
}

// keptProjects gives the files of projects below a cache with when each was written.
func keptProjects(t *testing.T, cache string) map[string]time.Time {
	t.Helper()
	found := map[string]time.Time{}
	err := filepath.WalkDir(cache, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) == ".asked" {
			return err
		}
		is, err := entry.Info()
		if err == nil {
			found[path] = is.ModTime()
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestUsesOfAChange(t *testing.T) {
	dir := repository(t, "plain")
	base := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	vat := edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 2 * self::PERCENT"}
	apply(t, dir, vat)
	_, want, _ := run(dir, "", false, "uses")
	if !strings.Contains(want, "method Shop\\Vat::of [body changed]") {
		t.Fatal(want)
	}
	diff := git(t, dir, "diff", "-U0")
	same := func(name string, stdin string, args ...string) {
		t.Helper()
		exit, out, told := run(dir, stdin, false, append([]string{"uses"}, args...)...)
		if exit != 0 || out != want {
			t.Errorf("%s: exit %d: %s%s", name, exit, told, out)
		}
	}
	same("a diff", diff, "--diff", "-")
	same("a diff without prefixes", strings.NewReplacer("a/src", "src", "b/src", "src").Replace(diff), "--diff", "-", "--strip", "0")
	commit(t, dir)
	same("a base", "", "--base", base)
	head := strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
	git(t, dir, "checkout", "--quiet", base)
	same("a base and a head", "", "--base", base, "--head", head)
	apply(t, dir, edit{path: "src/Cart.php", gone: true})
	same("a head beside other files", "", "--base", base, "--head", head)
	same("a base with no change of its own", "", "--head", head, "--base", base)
}

func TestUsesOfWhatIsNotThere(t *testing.T) {
	dir := repository(t, "plain")
	for _, c := range []struct {
		args []string
		told string
	}{
		{[]string{"Shop\\Cart::gone"}, "the project has no Shop\\Cart::gone"},
		{[]string{"src/Cart.php:900"}, "the file has no such line"},
		{[]string{"src"}, "is a directory"},
		{[]string{"README.md"}, "is no code of the project itself"},
		{[]string{"--base", "nowhere"}, "\"nowhere\" is no revision"},
		{[]string{"--base", "--output=x"}, "\"--output=x\" is no revision"},
		{[]string{"Shop\\Cart", "--base", "HEAD"}, "not looked for together"},
		{[]string{"Shop\\Cart", "--format", "xml"}, "no such format"},
	} {
		if exit, out, told := run(dir, "", false, append([]string{"uses"}, c.args...)...); exit != 2 || !strings.Contains(told, c.told) {
			t.Errorf("%v: exit %d: %s%s", c.args, exit, out, told)
		}
	}
}
