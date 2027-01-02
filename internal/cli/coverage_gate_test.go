package cli_test

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

var digestOf = regexp.MustCompile(`"([^"]+)":\{"sha256":""`)

const (
	gateRoot     = "testdata/gate"
	fresh        = "<?php\n\nfunction fresh(): int\n{\n    return 1;\n}\n"
	twigManifest = `{"require": {"php": "^8.5", "twig/twig": "^3.0"}, "autoload": {"psr-4": {"App\\": "app/", "Twig\\": "vendor/twig/"}}}`
	diffOfFoo    = "diff --git a/app/Foo.php b/app/Foo.php\n--- a/app/Foo.php\n+++ b/app/Foo.php\n"
)

// gated copies the project of the gate, changed by edits of its files, and writes the report of it.
// An edit is a file with a text of it and what stands there instead.
func gated(t *testing.T, edits [][3]string, added map[string]string) string {
	t.Helper()
	files := map[string]string{}
	source := filepath.Join(gateRoot, "project")
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(source, path)
		files[filepath.ToSlash(name)] = read(t, path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	files["report.json"] = read(t, filepath.Join(gateRoot, "report.json"))
	for _, edit := range edits {
		files[edit[0]] = changed(t, files[edit[0]], edit[1], edit[2])
	}
	files["report.json"] = digestOf.ReplaceAllStringFunc(files["report.json"], func(entry string) string {
		path := digestOf.FindStringSubmatch(entry)[1]
		src, there := files[path]
		if !there {
			src = added[path]
		}
		return fmt.Sprintf(`"%s":{"sha256":"%x"`, path, sha256.Sum256([]byte(src)))
	})
	maps.Copy(files, added)
	dir := project(t, files)
	if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(strings.Replace(files["report.json"], "@root@", filepath.ToSlash(dir), 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCoverageGate(t *testing.T) {
	report := func(from, to string) [3]string { return [3]string{"report.json", from, to} }
	for _, tc := range []struct {
		name, args, stdin string
		edits             [][3]string
		added             map[string]string
		exit              int
	}{
		{name: "uncovered line", args: "--files app/Foo.php:21", exit: 1},
		{name: "outcomes and loops", args: "--files app/Foo.php:14", exit: 1},
		{name: "outcomes and loops as json", args: "--files app/Foo.php:14 --format json", exit: 1},
		{name: "outcomes and loops as markdown", args: "--files app/Builder.php --files app/Foo.php:14 --files README.md --files app/New.php --format markdown", added: map[string]string{"app/New.php": fresh}, exit: 1},
		{name: "covered with its closure", args: "--files app/Foo.php:28"},
		{name: "a closure", args: "--files app/Foo.php:27"},
		{name: "a file", args: "--files app/Foo.php", exit: 1},
		{name: "a list", args: "--files @changed.txt --files @-", stdin: "app/Foo.php:9-10,28\n", added: map[string]string{"changed.txt": "app/Foo.php:21\n\nREADME.md\n"}, exit: 1},
		{name: "never loaded", args: "--files app/New.php:3-5,1 --files app/Whole.php", added: map[string]string{"app/New.php": fresh, "app/Whole.php": fresh}, exit: 1},
		{name: "cannot be measured", args: "--files README.md --files ../outside.php --files app/Gone.php --files tests/FooTest.php --files app/Generated/Proxy.php", added: map[string]string{"tests/FooTest.php": fresh, "app/Generated/Proxy.php": fresh}, edits: [][3]string{report(`"exclude_paths":[]`, `"exclude_paths":["app/Generated"]`)}},
		{name: "a pattern that may exclude", args: "--files app/New.php", added: map[string]string{"app/New.php": fresh}, edits: [][3]string{report(`"exclude_pattern":null`, `"exclude_pattern":"~/New~"`)}, exit: 3},
		{name: "a collected path is gone", args: "--files app/New.php", added: map[string]string{"app/New.php": fresh}, edits: [][3]string{report(`"collect_paths":["app"]`, `"collect_paths":["src"]`)}, exit: 2},
		{name: "changed since", args: "--files app/Foo.php:21", added: map[string]string{"app/Foo.php": fresh}, exit: 2},
		{name: "no line range", args: "--files app/Foo.php:5-3", exit: 2},
		{name: "two inputs", args: "--files a --diff x.diff", exit: 2},
		{name: "no input", exit: 2},
		{name: "loops by types and markers", args: "--files app/Builder.php:15 --depth 0", exit: 1},
		{name: "code that is not in the project", args: "--files vendor/a/a.php", added: map[string]string{"vendor/a/a.php": "<?php\nfunction a(int $a): int\n{\n    return $a ?? 1;\n}\n"}, edits: [][3]string{report("}}}}\n", `}},"vendor/a/a.php":{"sha256":"","lines":{"4":[0]},"functions":{"a":{"span":null,"outcomes":[{"id":"o1","site":1,"kind":"CoalesceValue","line":4,"span":null,"hits":[0]},{"id":"o2","site":1,"kind":"CoalesceFallback","line":4,"span":null,"hits":[]}],"loops":[]}}}}}`+"\n")}, exit: 1},
		{name: "a loop with bounds", args: "--files app/Sweeper.php:11", exit: 1},
		{name: "a slice", args: "--files app/Slicer.php:15", exit: 1},
		{name: "matches", args: "--files app/Suit.php --files app/Label.php --files app/UserQueries.php --files app/Offers.php --depth 0", exit: 1},
		{name: "markers", args: "--files app/Marked.php", exit: 1},
		{name: "markers in the spelling of phpelt", args: "--files app/Marked.php", edits: [][3]string{{"app/Marked.php", "opcov: impossible IfFalse", "phpelt: impossible IfFalse"}, {"app/Marked.php", "opcov: impossible CoalesceFallback the", "phpelt: impossible CoalesceFallback the"}}, exit: 1},
		{name: "stale markers", args: "--files app/Marked.php", edits: [][3]string{report(`{"id":"o2","site":2,"kind":"IfFalse","line":9,"span":null,"hits":[]},{"id":"o3","site":4`, `{"id":"o2","site":2,"kind":"IfFalse","line":9,"span":null,"hits":[1]},{"id":"o3","site":4`)}, exit: 1},
		{name: "lines that cannot run", args: "--files app/Ended.php:9 --files app/Ended.php:14 --files app/Tokens.php:13,18 --depth 0", exit: 1},
		{name: "an arrow function", args: "--files app/Doubled.php:9", exit: 1},
		{name: "conditions in parentheses", args: "--files app/Wrapped.php:7-15"},
		{name: "only an attribute", args: "--files app/Annotated.php:7"},
		{name: "an attribute taken out", args: "--diff -", stdin: "diff --git a/app/Annotated.php b/app/Annotated.php\n--- a/app/Annotated.php\n+++ b/app/Annotated.php\n@@ -8,2 +8 @@\n-    #[Taken]\n     #[Response]\n@@ -10 +8,0 @@\n-    #[Out]\n"},
		{name: "a line below an attribute taken out", args: "--diff -", stdin: "diff --git a/app/Annotated.php b/app/Annotated.php\n--- a/app/Annotated.php\n+++ b/app/Annotated.php\n@@ -10 +9,0 @@\n-    // gone\n", exit: 1},
		{name: "a line below an attribute", args: "--files app/Annotated.php:9", exit: 1},
		{name: "ways enough", args: "--files app/Guard.php:7-13 --paths 50", exit: 1},
		{name: "ways too few", args: "--files app/Guard.php:7-13 --paths 51", exit: 1},
		{name: "ways as json", args: "--files app/Guard.php:7-13 --paths 100 --path-limit 1 --format json", exit: 1},
		{name: "ways over the limit", args: "--files app/Guard.php:7-13 --paths 100 --path-limit 1", exit: 1},
		{name: "ways not followed", args: "--files app/Guard.php:7-13 --paths 1", edits: [][3]string{report(`"graph":{"nodes":[{"ends":false,"next":{"o0":1,"o1":1}},{"ends":false,"next":{"o2":2,"o3":2}},{"ends":true,"next":{}}],"entries":[0]},"taken":[{"entry":0,"outcomes":["o1","o2"],"hits":[0]}],"gaps":[]`, `"graph":null,"taken":[],"gaps":["irreducible_loop"]`)}, exit: 1},
		{name: "no ways in the report", args: "--files app/Foo.php:14 --paths 100", exit: 2},
		{name: "a percentage of 0", args: "--files app/Guard.php --paths 0", exit: 2},
		{name: "a limit of 0", args: "--files app/Guard.php --paths 100 --path-limit 0", exit: 2},
		{name: "a limit for nothing", args: "--files app/Guard.php --path-limit 5", exit: 2},
		{name: "a diff", args: "--diff - --depth 0", stdin: diffOfFoo + "@@ -14,10 +14,9 @@\n-            $label .= $item . ',';\n+            $label .= $item;\n         }\n         return $label;\n     }\n \n     public function baz(int $x): int\n     {\n-        $x++;\n         return $x * 2;\n     }\n", exit: 1},
		{name: "what uses a changed method", args: "--diff -", stdin: diffOfFoo + "@@ -21 +21 @@\n-        return $x * 3;\n+        return $x * 2;\n", added: map[string]string{"app/User.php": "<?php\n\nnamespace App;\n\nfunction user(Foo $foo): int\n{\n    return $foo->baz(1);\n}\n"}, exit: 1},
		{name: "a template", args: "--diff -", stdin: "diff --git a/templates/cart.html.twig b/templates/cart.html.twig\n--- a/templates/cart.html.twig\n+++ b/templates/cart.html.twig\n@@ -1 +1 @@\n-{{ carts }}\n+{{ cart }}\n", added: map[string]string{"templates/cart.html.twig": "{{ cart }}\n", "composer.json": twigManifest, "vendor/composer/installed.json": `{"packages": [{"name": "twig/twig"}, {"name": "symfony/twig-bundle", "require": {"twig/twig": "^3"}}]}`}, exit: 3},
		{name: "what renders a changed template", args: "--diff -", stdin: "diff --git a/templates/cart.html.twig b/templates/cart.html.twig\n--- a/templates/cart.html.twig\n+++ b/templates/cart.html.twig\n@@ -1 +1 @@\n-{{ carts }}\n+{{ cart }}\n", added: map[string]string{
			"templates/cart.html.twig": "{{ cart }}\n", "composer.json": twigManifest,
			"vendor/composer/installed.json": `{"packages": [{"name": "twig/twig", "install-path": "../twig"}, {"name": "symfony/twig-bundle", "install-path": "../symfony/twig-bundle", "require": {"twig/twig": "^3"}}]}`,
			"vendor/twig/Environment.php":    "<?php\nnamespace Twig;\nclass Environment { public function render(string $name, array $context = []): string { return ''; } }\n",
			"app/Page.php":                   "<?php\nnamespace App;\nfinal class Page\n{\n    public function show(\\Twig\\Environment $twig): string\n    {\n        return $twig->render('cart.html.twig', ['cart' => 1]);\n    }\n}\n",
		}, exit: 1},
		{name: "only outside tests", args: "--files app/Foo.php:14", edits: [][3]string{report(`"tests":["T\\A::one","T\\B::two"]`, `"tests":["T\\A::one",{"bucket":"providers","class":"T\\A"}]`), report(`"line":13,"span":null,"hits":[]`, `"line":13,"span":null,"hits":[1]`), report(`"line":13,"zero":[],"second":[]`, `"line":13,"zero":[1],"second":[1]`)}},
		{name: "a member without its body", args: "--diff -", stdin: "diff --git a/app/Sheets.php b/app/Sheets.php\n--- a/app/Sheets.php\n+++ b/app/Sheets.php\n@@ -7 +7 @@\n-    /** @return list<string> */\n+    /** @return non-empty-list<string> */\n", exit: 1},
		{name: "a broken diff", args: "--diff -", stdin: "@@ -1 +1 @@\n-a\n+b\n", exit: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir, cache := gated(t, tc.edits, tc.added), t.TempDir()
			args := append([]string{"coverage", "gate", "--report", "report.json"}, strings.Fields(tc.args)...)
			exit, out, told := run(dir, tc.stdin, false, args...)
			time.Sleep(settled)
			for _, asked := range []string{"first", "second"} {
				if again, kept, said := cached(cache, dir, tc.stdin, false, args...); again != exit || kept != out || said != told {
					t.Errorf("from what is kept for the %s time: exit %d and\n%s%s\nand not %d and\n%s%s", asked, again, kept, said, exit, out, told)
				}
			}
			if exit != tc.exit {
				t.Errorf("exit %d, want %d", exit, tc.exit)
			}
			got := unplaced(out+"--\n"+told, dir, "@root@")
			path := filepath.Join(gateRoot, "said", strings.ReplaceAll(tc.name, " ", "-")+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if want := read(t, path); got != want {
				t.Errorf("said:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestCoverageGateOfRevisions(t *testing.T) {
	dir := gated(t, nil, nil)
	foo := filepath.Join(dir, "app", "Foo.php")
	now := read(t, foo)
	write := func(path, src string) {
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(foo, strings.Replace(now, "$x * 2", "$x * 3", 1))
	git(t, dir, "init", "--quiet", "--initial-branch=main")
	commit(t, dir)
	write(foo, now)
	commit(t, dir)
	write(filepath.Join(dir, "app", "New.php"), fresh)
	for _, tc := range []struct {
		in, args string
		exit     int
		out, err string
	}{
		{args: "HEAD~1", exit: 1, out: "app/Foo.php\n  App\\Foo::baz (lines 19-22)\n    uncovered lines: 21\napp/New.php\n  never loaded by any test\n"},
		{args: "HEAD~1 HEAD", exit: 1, out: "app/Foo.php\n  App\\Foo::baz (lines 19-22)\n    uncovered lines: 21\n"},
		{in: "app", args: "HEAD~1 HEAD", exit: 1, out: "Foo.php\n  App\\Foo::baz (lines 19-22)\n    uncovered lines: 21\n"},
		{args: "HEAD HEAD", err: "nothing found, 0 functions checked\n"},
		{args: "nope", exit: 2, err: `error: "nope" is no revision of `},
		{args: "--report report.json -- --output=x", exit: 2, err: `error: "--output=x" is no revision of `},
	} {
		exit, out, told := run(filepath.Join(dir, tc.in), "", false, append([]string{"coverage", "gate", "--report", filepath.Join(dir, "report.json")}, strings.Fields(tc.args)...)...)
		if exit != tc.exit || out != tc.out || !strings.Contains(told, tc.err) {
			t.Errorf("%s: exit %d\n%s\n%s", tc.args, exit, out, told)
		}
	}
}
