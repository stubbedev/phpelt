package cli_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/internal/cli"
	"github.com/stubbedev/phpelt/internal/ui"
)

const (
	manifest = `{"require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}}}`
	cart     = "<?php\nnamespace App;\nfinal class Cart {\n    public function total(string $a): string\n    {\n        return (string) $a;\n    }\n}\n"
	fixed    = "<?php\nnamespace App;\nfinal class Cart {\n    public function total(string $a): string\n    {\n        return $a;\n    }\n}\n"
	pretty   = "<?php\n\nnamespace App;\n\nfinal class Cart\n{\n    public function total(string $a): string\n    {\n        return (string) $a;\n    }\n}\n"
	clean    = "<?php\n\nnamespace App;\n\nfinal class Shop\n{\n}\n"
	wrong    = "<?php\n(new DateTime())->nope();\n"
	ownRules = "parameters:\n\tcustomRulesetUsed: true\n"
	broken   = "<?php\nfunction (\n"
	doubler  = "<?php\nnamespace App;\nfunction doubler(): \\Closure\n{\n    return function (int $n): int {\n        return $n * 2;\n    };\n}\n"
	doubles  = "<?php\nnamespace App;\nfunction doubler(): \\Closure\n{\n    return fn(int $n): int => $n * 2;\n}\n"
	// nested has a cast to leave out within a closure to write shorter, one after the other.
	nested  = "<?php\nnamespace App;\nfunction texts(): \\Closure\n{\n    return function (string $a): string {\n        return (string) $a;\n    };\n}\n"
	shorter = "<?php\nnamespace App;\nfunction texts(): \\Closure\n{\n    return fn(string $a): string => $a;\n}\n"
)

type sink struct{ *bytes.Buffer }

func (sink) Close() error { return nil }

// project writes files into a directory of their own, with a composer.json unless they have one.
func project(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, given := files["composer.json"]; !given {
		files["composer.json"] = manifest
	}
	for name, src := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// unplaced has a mark for a directory in what was said, and below that the names as on other systems.
func unplaced(said, dir, mark string) string {
	const separator = string(filepath.Separator)
	quoted := strings.ReplaceAll(dir, separator, separator+separator)
	for _, name := range []string{quoted, dir, filepath.ToSlash(dir)} {
		said = regexp.MustCompile(regexp.QuoteMeta(name)+`[-.\pL\d_/\\]*`).ReplaceAllStringFunc(said, func(path string) string {
			return mark + filepath.ToSlash(strings.ReplaceAll(path[len(name):], separator+separator, separator))
		})
	}
	_, err := os.Lstat(filepath.Join(dir, "no such name"))
	if missing, is := errors.AsType[*fs.PathError](err); is {
		said = strings.NewReplacer(missing.Op+" ", "lstat ", missing.Err.Error(), "no such file or directory").Replace(said)
	}
	return said
}

func run(dir, stdin string, color bool, args ...string) (exit int, out, err string) {
	return cached("", dir, stdin, color, args...)
}

// cached is run with a directory for what can be made again.
func cached(cache, dir, stdin string, color bool, args ...string) (exit int, out, err string) {
	var to, told bytes.Buffer
	exit = cli.New(cli.Machine{
		Stdin: io.NopCloser(strings.NewReader(stdin)), Stdout: sink{&to}, Stderr: &told,
		Out: ui.NewStyle(color), Err: ui.NewStyle(color),
		Host: composer.OSHost(), Dir: dir, Cache: cache, Version: "test",
	}).Run(context.Background(), args)
	return exit, to.String(), told.String()
}

func TestCommands(t *testing.T) {
	for _, tc := range []struct {
		name, in, args, stdin string
		files                 map[string]string
		color                 bool
		exit                  int
		// out and err are parts of what is written, and is what a file has then.
		out, err string
		is       map[string]string
	}{
		{name: "nothing wrong", args: "analyze", files: map[string]string{"src/Shop.php": clean}, err: "nothing found in 1 file\n"},
		{name: "a method that is not there", args: "analyze", files: map[string]string{"src/Shop.php": wrong}, exit: 1, out: "src/Shop.php:2:1: error: method DateTime::nope() does not exist [non-existent-method]\n", err: "1 error in 1 file\n"},
		{name: "in colour", args: "analyze", color: true, files: map[string]string{"src/Shop.php": wrong}, exit: 1, out: "\x1b[1msrc/Shop.php\x1b[0m:2:1: \x1b[1;31merror:\x1b[0m "},
		{name: "from below", in: "src", args: "analyze .", files: map[string]string{"src/Shop.php": broken, "app.php": broken}, exit: 1, out: "Shop.php:3:1: error: "},
		{name: "code that does not parse", args: "analyze", files: map[string]string{"src/Shop.php": broken}, exit: 1, out: "[syntax]\n"},
		{name: "json", args: "analyze --format json", files: map[string]string{"src/Shop.php": clean}, out: "[]\n"},
		{name: "annotations", args: "analyze --format github", files: map[string]string{"src/Shop.php": wrong}, exit: 1, out: "::error file=src/Shop.php,line=2,endLine=2,col=1,title=non-existent-method::method DateTime::nope() does not exist\n"},
		{name: "a level", args: "analyze --level 0", files: map[string]string{"src/Shop.php": "<?php\nfunction f(int $a): string { return $a; }\n"}, err: "nothing found"},
		{name: "rules of the project only", args: "analyze", files: map[string]string{"phpstan.neon": ownRules, "src/Shop.php": wrong}, out: "", err: "choose a level"},
		{name: "a level over rules of the project only", args: "analyze --level 5", files: map[string]string{"phpstan.neon": ownRules, "src/Shop.php": wrong}, exit: 1, err: "1 error in 1 file\n"},
		{name: "the highest level", args: "analyze --level max", files: map[string]string{"src/Shop.php": "<?php\nfunction f(mixed $a): string { return $a; }\n"}, exit: 1, err: "1 error in 1 file\n"},
		{name: "type aliases of the project", args: "analyze", files: map[string]string{"phpstan.neon": "parameters:\n    level: 5\n    typeAliases:\n        Name: string\n", "src/Shop.php": "<?php\n/** @param Name $a */\nfunction f(string $a): string { return $a; }\n"}, err: "nothing found"},
		{name: "no such level", args: "analyze --level 11", exit: 2, err: "error: no such level: 11 is above 10\n"},
		{name: "no such format", args: "analyze --format xml", exit: 2, err: "no such format"},
		{name: "no such command", args: "nope", exit: 2, err: `error: no such command: "nope"` + "\n"},
		{name: "no such file", args: "analyze nope.php", exit: 2, err: "nope.php"},
		{name: "no files", args: "analyze", exit: 2, err: "no PHP files"},
		{name: "fix", args: "fix --strict", files: map[string]string{"src/Cart.php": cart}, out: "src/Cart.php\n", err: "1 of 1 file fixed\n", is: map[string]string{"src/Cart.php": fixed}},
		{name: "fixes to make", args: "fix --strict --check", files: map[string]string{"src/Cart.php": cart}, exit: 1, out: "src/Cart.php\n", is: map[string]string{"src/Cart.php": cart}},
		{name: "fix another rule", args: "fix --strict --rule unused-label", files: map[string]string{"src/Cart.php": cart}, err: "0 of 1 file fixed\n", is: map[string]string{"src/Cart.php": cart}},
		{name: "fix leaves what could be simpler", args: "fix", files: map[string]string{"src/a.php": doubler}, err: "0 of 1 file fixed\n", is: map[string]string{"src/a.php": doubler}},
		{name: "analyze does not tell what could be simpler", args: "analyze --strict", files: map[string]string{"src/a.php": doubler}},
		{name: "simplify", args: "fix --simplify", files: map[string]string{"src/a.php": doubler}, out: "src/a.php\n", err: "1 of 1 file fixed\n", is: map[string]string{"src/a.php": doubles}},
		{name: "what could be simpler", args: "fix --simplify --check", files: map[string]string{"src/a.php": doubler}, exit: 1, out: "src/a.php\n", is: map[string]string{"src/a.php": doubler}},
		{name: "simplify by one rule", args: "fix --rule arrow-function --strict", files: map[string]string{"src/a.php": nested}, out: "src/a.php\n", is: map[string]string{"src/a.php": strings.ReplaceAll(shorter, "=> $a", "=> (string) $a")}},
		{name: "simplify by another rule", args: "fix --rule switch-to-match", files: map[string]string{"src/a.php": doubler}, err: "0 of 1 file fixed\n"},
		{name: "fix and simplify the same code", args: "fix --simplify --strict", files: map[string]string{"src/a.php": nested}, err: "1 of 1 file fixed\n", is: map[string]string{"src/a.php": shorter}},
		{name: "simplify what does not parse", args: "fix --simplify", files: map[string]string{"src/a.php": broken}, err: "0 of 1 file fixed\n", is: map[string]string{"src/a.php": broken}},
		{
			name: "show what fix would do", args: "fix --simplify --strict --check --format text", files: map[string]string{"src/a.php": nested}, exit: 1, err: "2 suggestions in 1 file\n", is: map[string]string{"src/a.php": nested},
			out: "src/a.php:5:12: Write an arrow function [arrow-function]\n  -    return function (string $a): string {\n  -        return (string) $a;\n  -    };\n  +    return fn(string $a): string => (string) $a;\nsrc/a.php:6:16: ",
		},
		{
			name: "show it as JSON", args: "fix --simplify --check -f json", files: map[string]string{"src/a.php": doubler}, exit: 1,
			out: `[{"path":"src/a.php","line":5,"column":12,"endLine":7,"endColumn":6,"rule":"arrow-function","message":"Write an arrow function","edits":[{"line":5,"endLine":7,"before":"    return function (int $n): int {\n        return $n * 2;\n    };\n","after":"    return fn(int $n): int => $n * 2;\n"}]}]` + "\n",
		},
		{name: "nothing to show", args: "fix --check -f json", files: map[string]string{"src/a.php": doubler}, out: "[]\n", err: "0 suggestions in 1 file\n"},
		{name: "show what is fixed", args: "fix -f text", exit: 2, err: "--format is for --check"},
		{name: "complete the rules of fix", args: "__complete fix --rule arrow", files: map[string]string{"src/a.php": clean}, out: "arrow-function\n"},
		{name: "a rule that is a matter of choice", args: "fix --rule extract-method", exit: 2, err: `no rule "extract-method" has fixes`},
		{name: "a rule without fixes", args: "fix --rule nope", exit: 2, err: `no rule "nope" has fixes`},
		{name: "format", args: "format", files: map[string]string{"src/Cart.php": cart, "vendor/a/a.php": cart, "node_modules/a/a.php": cart}, out: "src/Cart.php\n", err: "1 of 1 file formatted\n", is: map[string]string{"src/Cart.php": pretty, "vendor/a/a.php": cart, "node_modules/a/a.php": cart}},
		{name: "files to format", args: "format --check", files: map[string]string{"src/Cart.php": cart}, exit: 1, out: "src/Cart.php\n", err: "1 of 1 file not formatted\n", is: map[string]string{"src/Cart.php": cart}},
		{name: "format around broken code", args: "format", files: map[string]string{"src/Cart.php": cart, "src/Shop.php": broken}, exit: 2, err: "Shop.php:3:1: ", is: map[string]string{"src/Cart.php": pretty, "src/Shop.php": broken}},
		{name: "format standard input", args: "format - --as src/Cart.php", stdin: cart, out: pretty},
		{name: "a path for nothing", args: "format --as src/Cart.php", exit: 2, err: "--as is for code from standard input"},
		{name: "no such command below another", args: "coverage nope", exit: 2, err: `error: no such command: "coverage nope"` + "\n"},
		{name: "two connections", args: "lsp --socket 1 --pipe a", exit: 2, err: "socket"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.files == nil {
				tc.files = map[string]string{}
			}
			dir := project(t, tc.files)
			untouched, err := os.Stat(filepath.Join(dir, "composer.json"))
			if err != nil {
				t.Fatal(err)
			}
			got, out, told := run(filepath.Join(dir, tc.in), tc.stdin, tc.color, strings.Fields(tc.args)...)
			if got != tc.exit || !strings.Contains(out, tc.out) || !strings.Contains(told, tc.err) {
				t.Errorf("exit %d, want %d\nout:\n%s\nwant:\n%s\nerr:\n%s\nwant:\n%s", got, tc.exit, out, tc.out, told, tc.err)
			}
			for name, want := range tc.is {
				path := filepath.Join(dir, filepath.FromSlash(name))
				src, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(src) != want {
					t.Errorf("%s is\n%s\nwant:\n%s", name, src, want)
				}
				if at, err := os.Stat(path); err != nil || at.Mode() != untouched.Mode() {
					t.Errorf("%s has mode %v, %v", name, at.Mode(), err)
				}
			}
		})
	}
}

// TestAnswersAreKept asks for the fixes of a project, and for what is not formatted in it, again and again while it changes.
// Each answer is that of who keeps none.
func TestAnswersAreKept(t *testing.T) {
	shop := func(src string) string { return strings.Replace(src, "Cart", "Shop", 1) }
	for _, tc := range []struct {
		name, args string
		// before has something to do, and after has not.
		before, after string
	}{
		{"fix", "fix --strict", cart, fixed},
		{"fix of a rule", "fix --strict --rule useless-cast", cart, fixed},
		{"fix in a directory", "fix --strict src", cart, fixed},
		{"simplify", "fix --simplify", doubler, doubles},
		{"simplify by a rule", "fix --rule arrow-function", doubler, doubles},
		{"format", "format", cart, pretty},
		{"format in a directory", "format src", cart, pretty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, cache := project(t, map[string]string{"src/Cart.php": tc.before, "src/Shop.php": clean, "other/Other.php": tc.before}), t.TempDir()
			args := strings.Fields(tc.args)
			check := append(slices.Clone(args), "--check")
			ask := func(what string) {
				t.Helper()
				time.Sleep(settled)
				wantExit, wantOut, wantErr := run(dir, "", false, check...)
				for range 3 {
					if exit, out, err := cached(cache, dir, "", false, check...); exit != wantExit || out != wantOut || err != wantErr {
						t.Errorf("%s: %d\n%s%s\nwant %d\n%s%s", what, exit, out, err, wantExit, wantOut, wantErr)
					}
				}
			}
			set := func(name, src string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o640); err != nil {
					t.Fatal(err)
				}
			}
			ask("at first")
			set("src/Shop.php", shop(tc.before))
			ask("one more")
			set("src/Cart.php", tc.after)
			ask("one done by hand")
			set("src/New.php", strings.Replace(tc.before, "Cart", "New", 1))
			ask("a new file")
			if err := os.Remove(filepath.Join(dir, "src/New.php")); err != nil {
				t.Fatal(err)
			}
			ask("a file less")
			set("src/Cart.php", broken)
			ask("one that does not parse")
			set("src/Cart.php", tc.after)
			ask("and does again")
			if exit, out, err := cached(cache, dir, "", false, args...); exit != 0 || !strings.Contains(out, "src/Shop.php\n") || strings.Contains(out, "Cart.php") {
				t.Errorf("doing it gives %d\n%s%s", exit, out, err)
			}
			if src, err := os.ReadFile(filepath.Join(dir, "src/Shop.php")); err != nil || string(src) != shop(tc.after) {
				t.Errorf("the file is %v\n%s", err, src)
			}
			ask("all done")
		})
	}
}

// TestFixesRestOnOtherFiles has a class to import, then two of its name, and then one again, and changes code that the fix
// does not rest on in between.
func TestFixesRestOnOtherFiles(t *testing.T) {
	const (
		money    = "<?php\n\nnamespace Shop\\%s;\n\nfinal class Money\n{\n    public function cents(): int\n    {\n        return %d;\n    }\n}\n"
		uses     = "<?php\n\nnamespace Shop;\n\nfunction pays(Money $money): int\n{\n    return $money->cents();\n}\n"
		imported = "<?php\n\nnamespace Shop;\n\nuse Shop\\Base\\Money;\n\nfunction pays(Money $money): int\n{\n    return $money->cents();\n}\n"
	)
	dir, cache := project(t, map[string]string{"src/Base/Money.php": fmt.Sprintf(money, "Base", 1), "src/pays.php": uses}), t.TempDir()
	second := edit{path: "src/Other/Money.php", to: fmt.Sprintf(money, "Other", 1)}
	for _, step := range []struct {
		name  string
		edit  edit
		fixes int
	}{
		{"one class", edit{path: "README.md", to: "a shop\n"}, 1},
		{"another body", edit{path: "src/Base/Money.php", to: fmt.Sprintf(money, "Base", 2)}, 1},
		{"two classes", second, 0},
		{"another body of two", edit{path: "src/Base/Money.php", to: fmt.Sprintf(money, "Base", 3)}, 0},
		{"one again", edit{path: second.path, gone: true}, 1},
	} {
		apply(t, dir, step.edit)
		time.Sleep(settled)
		for range 3 {
			exit, out, told := cached(cache, dir, "", false, "fix", "--check")
			if got := strings.Count(out, "src/pays.php\n"); got != step.fixes || exit > 1 {
				t.Errorf("%s: exit %d, %d fixes, want %d: %s", step.name, exit, got, step.fixes, told)
			}
		}
	}
	if exit, _, told := cached(cache, dir, "", false, "fix"); exit != 0 {
		t.Errorf("exit %d: %s", exit, told)
	}
	if got := read(t, filepath.Join(dir, "src/pays.php")); got != imported {
		t.Errorf("fixed it is\n%s", got)
	}
}
