package cli_test

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/internal/fake"
)

const (
	reportOfA = `{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":true,"vm":"HYBRID"},"settings":{"collect_paths":["app"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":"/srv/app"},"tests":["ATest::test_a"],"files":{"app/Foo.php":{"sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","lines":{"12":[0],"13":[]},"functions":{}}}}` + "\n"
	testOfA   = `"ATest::test_a"`
)

// changed replaces parts of a text, each of which is in it.
func changed(t *testing.T, text string, pairs ...string) string {
	t.Helper()
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(text, pairs[i]) {
			t.Fatalf("no %q in %s", pairs[i], text)
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

func read(t *testing.T, path string) string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

func TestCoverageMerge(t *testing.T) {
	reportOfB := changed(t, reportOfA, testOfA, `"BTest::test_b"`)
	both := changed(t, reportOfA, testOfA, testOfA+`,"BTest::test_b"`, "[0]", "[0,1]")
	for _, tc := range []struct {
		name, second, args string
		exit               int
		// err are parts of what is told, and out is what there is then in the file or on standard output.
		err []string
		out string
	}{
		{name: "into a file", second: reportOfB, args: "b.json a.json -o out.json", out: both},
		{name: "to standard output", second: reportOfB, args: "a.json b.json", out: both},
		{name: "over one of the parts", second: reportOfB, args: "a.json b.json -o ./a.json", out: both},
		{name: "another version", second: changed(t, reportOfB, "1.0.0", "1.1.0"), args: "a.json b.json -o out.json", exit: 1, err: []string{"error: ", "generator.opcov", `"1.0.0" in a.json`, `"1.1.0" in b.json`}},
		{name: "a newer report", second: changed(t, reportOfB, "report/2", "report/3"), args: "a.json b.json -o out.json", exit: 1, err: []string{"b.json", "opcov-report/3", "opcov-report/2"}},
		{name: "a broken report", second: reportOfB[:300], args: "a.json b.json -o out.json", exit: 2, err: []string{"b.json: "}},
		{name: "no such report", args: "a.json missing.json -o out.json", exit: 2, err: []string{"missing.json: "}},
		{name: "no reports", exit: 2, err: []string{"requires at least 1 arg"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := project(t, map[string]string{"a.json": reportOfA, "b.json": tc.second})
			before, _ := os.ReadDir(dir)
			exit, out, told := run(dir, "", false, append([]string{"coverage", "merge"}, strings.Fields(tc.args)...)...)
			if exit != tc.exit {
				t.Errorf("exit %d: %s", exit, told)
			}
			for _, part := range tc.err {
				if !strings.Contains(told, part) {
					t.Errorf("no %q in %q", part, told)
				}
			}
			after, _ := os.ReadDir(dir)
			if _, to, given := strings.Cut(tc.args, " -o "); given {
				if exit == 0 {
					out = read(t, filepath.Join(dir, to))
				}
				if exit != 0 && len(after) != len(before) {
					t.Errorf("files are left: %v", after)
				}
			}
			if exit == 0 && out != tc.out {
				t.Errorf("got\n%s\nwant\n%s", out, tc.out)
			}
		})
	}
}

const shop = "<?php\nnamespace App;\nclass Shop\n{\n    public function open(): int\n    {\n        return 1;\n    }\n}\n"

// reportOf gives a report of the sources of a project, of each of which a test ran the seventh line.
// ordered sorts the lines in each list: a path of a drive comes after the names of classes, and one from the root before.
func ordered(said string) string {
	lines := strings.Split(said, "\n")
	isItem := func(line string) bool { return strings.HasPrefix(line, "- ") }
	for start := 0; start < len(lines); start++ {
		end := start
		for end < len(lines) && isItem(lines[end]) {
			end++
		}
		slices.Sort(lines[start:end])
		start = max(start, end-1)
	}
	return strings.Join(lines, "\n")
}

func reportOf(dir string, sources map[string]string) string {
	var files []string
	for _, path := range slices.Sorted(maps.Keys(sources)) {
		files = append(files, fmt.Sprintf(`%q:{"sha256":"%x","lines":{"7":[0]},"functions":{"App\\Shop::open":{"span":[5,5,8,6],"outcomes":[],"loops":[]}}}`, path, sha256.Sum256([]byte(sources[path]))))
	}
	start, _, _ := strings.Cut(reportOfA, `"app/Foo.php"`)
	return strings.Replace(start, "/srv/app", filepath.ToSlash(dir), 1) + strings.Join(files, ",") + "}}\n"
}

func TestCoverageConvert(t *testing.T) {
	sources := map[string]string{"app/Shop.php": shop, "lib/Shop.php": shop}
	const record = "FN:7,App\\Shop::open\nFNDA:1,App\\Shop::open\nFNF:1\nFNH:1\nBRF:0\nBRH:0\nDA:7,1\nLF:1\nLH:1\nend_of_record\n"
	for _, tc := range []struct {
		name, args, shop string
		exit             int
		err, out         string
	}{
		{name: "lcov", args: "--format lcov", out: "TN:\nSF:DIR/app/Shop.php\n" + record + "TN:\nSF:DIR/lib/Shop.php\n" + record},
		{name: "one directory", args: "-f lcov --coverage-filter lib", out: "TN:\nSF:DIR/lib/Shop.php\n" + record},
		{name: "a file", args: "-f lcov --coverage-filter lib -o out.info", out: "TN:\nSF:DIR/lib/Shop.php\n" + record},
		{name: "a changed source", args: "-f lcov -o out.info", shop: shop + "\n", exit: 2, err: "report.json: DIR/app/Shop.php changed since the report was written"},
		{name: "a changed source that is not read", args: "-f lcov --disable-coverage-ignore --coverage-filter lib", shop: shop + "\n", out: "TN:\nSF:DIR/lib/Shop.php\n" + record},
		{name: "no format", exit: 2, err: `"format" not set`},
		{name: "no such format", args: "-f cov", exit: 2, err: `no such format: "cov", only clover, `},
		{name: "no such directory", args: "-f lcov --coverage-filter nope", exit: 2, err: "nope"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := project(t, maps.Clone(sources))
			put := func(name, src string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			put("report.json", reportOf(dir, sources))
			if tc.shop != "" {
				put("app/Shop.php", tc.shop)
			}
			exit, out, told := run(dir, "", false, append([]string{"coverage", "convert", "report.json"}, strings.Fields(tc.args)...)...)
			if exit != tc.exit || !strings.Contains(unplaced(told, dir, "DIR"), tc.err) {
				t.Errorf("exit %d: %s", exit, told)
			}
			_, to, given := strings.Cut(tc.args, " -o ")
			if _, err := os.Stat(filepath.Join(dir, to)); given && (err == nil) != (exit == 0) {
				t.Errorf("%s: %v", to, err)
			}
			if given && exit == 0 {
				out = read(t, filepath.Join(dir, to))
			}
			if out = unplaced(out, dir, "DIR"); out != tc.out {
				t.Errorf("got\n%s\nwant\n%s", out, tc.out)
			}
		})
	}
}

func TestCoverageConvertOfIgnoredLines(t *testing.T) {
	ignored := strings.Replace(shop, "return 1;", "return 1; // @codeCoverageIgnore", 1)
	for _, tc := range []struct {
		shop, args string
		exit       int
		out, err   string
	}{
		{shop: ignored, out: "LF:0\n"},
		{shop: ignored, args: "--disable-coverage-ignore", out: "DA:7,1\n"},
		{shop: ignored + "}", exit: 2, err: "app/Shop.php as PHP 8.5: line 10: "},
		{shop: ignored + "}", args: "--disable-coverage-ignore", out: "DA:7,1\n"},
	} {
		sources := map[string]string{"app/Shop.php": tc.shop}
		dir := project(t, maps.Clone(sources))
		if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(reportOf(dir, sources)), 0o600); err != nil {
			t.Fatal(err)
		}
		exit, out, told := run(dir, "", false, append([]string{"coverage", "convert", "report.json", "-f", "lcov"}, strings.Fields(tc.args)...)...)
		if exit != tc.exit || !strings.Contains(out, tc.out) || !strings.Contains(unplaced(told, dir, "DIR"), tc.err) {
			t.Errorf("%s: exit %d: %s\n%s", tc.args, exit, told, out)
		}
	}
}

func TestCoverageConvertReadsAnyName(t *testing.T) {
	dir := project(t, map[string]string{"app/caf\xe9.php": shop})
	document := strings.Replace(reportOf(dir, map[string]string{"app/cafe.php": shop}), "cafe", "caf%E9", 1)
	if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, out, told := run(dir, "", false, "coverage", "convert", "report.json", "-f", "lcov")
	if want := "SF:" + filepath.Join(dir, "app/caf\xe9.php") + "\n"; exit != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d: %s\nno %q in %s", exit, told, want, out)
	}
}

func TestCoverageDoctor(t *testing.T) {
	sources := map[string]string{"app/A.php": shop, "app/B.php": shop, "app/C.php": shop}
	dir := project(t, maps.Clone(sources))
	document := reportOf(dir, sources)
	broken := changed(t, document, `"7":[0]`, `"7":[1]`)
	evaluated := changed(t, document, `"app/B.php":`, `"app/A.php(3) : eval()'d code":{"sha256":"`+strings.Repeat("a", 64)+`","lines":{},"functions":{}},"app/B.php":`)
	for name, src := range map[string]string{
		"sound.json": document, "broken.json": broken, "newer.json": changed(t, document, "report/2", "report/3"), "eval.json": evaluated,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	fake.Program(t, filepath.Join(dir, "php"), "echo '{\"loaded\":false,\"php\":\"8.5.1\"}' > \"$6\"\necho printed\n")
	check := func(args string, exit int, out, err string) {
		t.Helper()
		got, to, told := run(dir, "", false, append([]string{"coverage", "doctor"}, strings.Fields(args)...)...)
		if got != exit || to != out || !strings.Contains(told, err) {
			t.Errorf("%s: exit %d\n%s\nwant\n%s\n%s", args, got, to, out, told)
		}
	}
	check("--report sound.json", 0, "1 test, 3 files\n", "no problems\n")
	check("--report sound.json -f json", 0, `{"files":3,"tests":1,"evaluated":0,"findings":[]}`+"\n", "")
	check("--report eval.json", 0, "1 test, 4 files, of which 1 from eval and not looked at\n", "no problems\n")
	check("--report broken.json", 1, "1 test, 0 files\nerror: broken.json: app/A.php: lines: line 7: a hit of test 1 in a table of 1 [unsound-report]\n", "1 problem\n")
	check("--report newer.json", 1, "0 tests, 0 files\nerror: newer.json: the report is opcov-report/3, and the newest version that is known here is opcov-report/2 [newer-report]\n", "1 problem\n")
	check("--report nope.json", 2, "", "nope.json")
	check("--report sound.json --php php", 2, "", "none of the others can be")
	check("--format github", 2, "", "no such format")
	check("--php nope-php", 2, "", "nope-php")
	check("--php "+filepath.Join(dir, "php"), 1, "error: "+filepath.Join(dir, "php")+" does not load the extension opcov [extension-not-loaded]\n  add extension=opcov, or the full path of opcov.so, to an INI file that this PHP reads: php --ini lists them\n"+
		"  https://github.com/stubbedev/opcov/blob/main/docs/troubleshooting.md#extension-not-loaded\nPHP printed:\n  printed\n", "1 problem\n")

	const (
		ofA    = `"app/A.php":{`
		opened = `"outcomes":[],"loops":[]}`
	)
	inA := func(old, now string) string {
		before, after, _ := strings.Cut(document, ofA)
		return before + ofA + changed(t, after, old, now)
	}
	for name, tc := range map[string]struct{ report, problem string }{
		"function": {inA(opened, opened+`,"App\\Shop::shut":{"span":[7,9,8,6],"outcomes":[],"loops":[]}`), `App\Shop::shut`},
		"outcome":  {inA(opened, `"outcomes":[{"id":"o0","site":4,"kind":"IfTrue","line":7,"span":null,"hits":[0]}],"loops":[]}`), `outcome o0 IfTrue at line 7 of App\Shop::open`},
		"loop":     {inA(opened, `"outcomes":[],"loops":[{"id":"l0","site":4,"kind":"Foreach","line":7,"zero":[],"second":[0]}]}`), `loop l0 (Foreach) at line 7 of App\Shop::open`},
	} {
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(tc.report), 0o600); err != nil {
			t.Fatal(err)
		}
		check("--report "+name+".json", 1, "1 test, 3 files\napp/A.php: error: the source has no "+tc.problem+" [not-in-source]\n", "1 problem\n")
	}
	bodiless := map[string]string{"app/Rate.php": "<?php\nabstract class Rate\n{\n    abstract public int $base { get; }\n    abstract public function of(int $sum): int;\n}\n"}
	for path, src := range bodiless {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const without = `:{"span":null,"outcomes":[],"loops":[]}`
	abstract := changed(t, reportOf(dir, bodiless), `"App\\Shop::open":{"span":[5,5,8,6],"outcomes":[],"loops":[]}`, `"Rate::$base::get"`+without+`,"Rate::gone"`+without+`,"Rate::of"`+without)
	if err := os.WriteFile(filepath.Join(dir, "abstract.json"), []byte(abstract), 0o600); err != nil {
		t.Fatal(err)
	}
	check("--report abstract.json", 1, "1 test, 1 file\napp/Rate.php: error: the source has no Rate::gone [not-in-source]\n", "1 problem\n")
	unparsed := map[string]string{"app/A.php": "<?php class {\n"}
	if err := os.WriteFile(filepath.Join(dir, "unparsed.json"), []byte(reportOf(dir, unparsed)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app/A.php"), []byte(unparsed["app/A.php"]), 0o600); err != nil {
		t.Fatal(err)
	}
	check("--report unparsed.json", 1, "1 test, 1 file\napp/A.php: error: reading app/A.php as PHP 8.5: line 1: syntax error, unexpected '{', expected an identifier [source-unread]\n", "1 problem\n")

	if err := os.WriteFile(filepath.Join(dir, "app/A.php"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "app/C.php")); err != nil {
		t.Fatal(err)
	}
	check("--report sound.json", 1, "1 test, 3 files\napp/A.php: error: the source changed since the report was written [source-changed]\napp/C.php: error: the source is gone [source-missing]\n", "2 problems\n")
}

const testUno = "<?php\nnamespace T;\nclass A extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testUno(): void {}\n}\n"

// withTests gives a test class, and PHPUnit to find it by.
func withTests(class string) map[string]string {
	return map[string]string{
		"tests/A.php":                             class,
		"phpunit.xml":                             `<phpunit><testsuites><testsuite name="all"><directory suffix=".php">tests</directory></testsuite></testsuites></phpunit>`,
		"vendor/composer/installed.json":          `{"packages": [{"name": "phpunit/phpunit", "version": "12.0.0", "install-path": "../phpunit/phpunit"}]}`,
		"composer.json":                           `{"require": {"php": "^8.5"}, "autoload": {"psr-4": {"App\\": "app/"}}, "autoload-dev": {"psr-4": {"T\\": "tests/", "PHPUnit\\Framework\\": "vendor/phpunit/phpunit/src/"}}}`,
		"vendor/phpunit/phpunit/src/TestCase.php": "<?php\nnamespace PHPUnit\\Framework;\nabstract class TestCase {}\n",
	}
}

func TestCoverageTargetsThatAreNotKnown(t *testing.T) {
	for _, tc := range []struct{ name, class, args, err string }{
		{"a test that is gone", strings.ReplaceAll(testUno, "testUno", "testDos"), "--coverage-targeting", `the project has no test T\A::testUno, so what it covers is not known`},
		{"a target that only a run tells", strings.Replace(testUno, "class A", `#[\PHPUnit\Framework\Attributes\CoversFile(X)] class A`, 1), "--coverage-targeting", `A.php tells what T\A::testUno covers`},
		{"strict without targets", testUno, "--strict-coverage", "--strict-coverage is for --coverage-targeting"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := withTests(tc.class)
			sources["app/Foo.php"] = shop
			dir := project(t, sources)
			start, _, _ := strings.Cut(reportOfA, `"app/Foo.php"`)
			if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(changed(t, start, "/srv/app", filepath.ToSlash(dir), testOfA, `"T\\A::testUno"`)+"}}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if exit, _, told := run(dir, "", false, "coverage", "convert", "report.json", "--format", "lcov", tc.args); exit != 2 || !strings.Contains(told, tc.err) {
				t.Errorf("exit %d: %s, want %s", exit, told, tc.err)
			}
		})
	}
}

func TestCoverageStitch(t *testing.T) {
	const (
		edited = "<?php\nnamespace App;\nclass Shop\n{\n    public function open(): int\n    {\n        return 2;\n    }\n}\n"
		suite  = `"T\\A::one","T\\B::two","T\\C::three"`
		setups = `{"bucket":"bootstrap"},{"bucket":"class_setup","class":"T\\B"},{"bucket":"class_setup","class":"T\\C"}`
	)
	const (
		diffOfShop = "diff --git a/app/Foo.php b/app/Foo.php\n--- a/app/Foo.php\n+++ b/app/Foo.php\n@@ -7 +7 @@\n-        return 1;\n+        return 2;\n"
		diffOfTest = "--- a/tests/A.php\n+++ b/tests/A.php\n@@ -5 +5 @@\n-    public function testOne(): void {}\n+    public function testUno(): void {}\n"
		diffOfDocs = "--- a/README.md\n+++ b/README.md\n@@ -1 +1 @@\n-old\n+new\n"
	)
	type files map[string][2]string
	measured := files{"app/Bar.php": {shop, "[1,2]"}, "app/Foo.php": {shop, "[0]"}}
	again := files{"app/Foo.php": {edited, "[0]"}}
	for _, tc := range []struct {
		name string
		// diff is given on standard input, and added are more files of the project.
		diff  string
		added map[string]string
		// each report has its tests, and of each file the source and the hits of a line.
		tests, partial string
		was, is        files
		args           string
		exit           int
		err            []string
		want           string
		wanted         files
	}{
		{
			name: "a changed file", tests: suite, partial: `"T\\A::one","T\\B::two"`,
			was:  files{"app/Bar.php": {shop, "[1,2]"}, "app/Foo.php": {shop, "[0,1]"}},
			is:   files{"app/Bar.php": {shop, "[0]"}, "app/Foo.php": {edited, "[1]"}},
			err:  []string{"warning: 1 file changed: if a constant"},
			want: suite, wanted: files{"app/Bar.php": {shop, "[0,2]"}, "app/Foo.php": {edited, "[1]"}},
		},
		{
			name: "a test that did not run again", tests: suite, partial: `"T\\A::one"`, exit: 1,
			was: files{"app/Foo.php": {shop, "[0,1]"}}, is: files{"app/Foo.php": {edited, "[0]"}},
			err: []string{"app/Foo.php changed", `T\B::two ran it in baseline.json`, "partial.json"},
		},
		{
			name: "a partial run of older code", tests: suite, partial: `"T\\A::one","T\\B::two"`, exit: 2,
			was: files{"app/Foo.php": {shop, "[0,1]"}}, is: files{"app/Foo.php": {shop, "[0,1]"}},
			err: []string{"partial.json: app/Foo.php changed since the report was written"},
		},
		{
			name: "a test class with other tests", tests: suite, partial: `"T\\A::uno"`, args: `--gone T\A`,
			was:  files{"app/Bar.php": {shop, "[1,2]"}, "lib/Foo.php": {shop, "[0,1]"}},
			is:   files{"lib/Foo.php": {shop, "[0]"}},
			want: `"T\\A::uno","T\\B::two","T\\C::three"`, wanted: files{"app/Bar.php": {shop, "[1,2]"}, "lib/Foo.php": {shop, "[0,1]"}},
		},
		{
			name: "buckets of classes that did not run again", tests: suite + "," + setups, partial: `"T\\A::one","T\\B::two",{"bucket":"bootstrap"}`,
			was:  files{"app/Bar.php": {shop, "[0,3,4,5]"}, "app/Foo.php": {shop, "[0,1]"}},
			is:   files{"app/Bar.php": {shop, "[0,2]"}, "app/Foo.php": {edited, "[0,1]"}},
			want: suite + `,{"bucket":"bootstrap"},{"bucket":"class_setup","class":"T\\C"}`, wanted: files{"app/Bar.php": {shop, "[0,3,4]"}, "app/Foo.php": {edited, "[0,1]"}},
		},
		{
			name: "a class that ran again as it was", tests: suite, partial: `"T\\A::one"`, args: `--gone T\A`,
			was: files{"app/Bar.php": {shop, "[0]"}}, is: files{"app/Bar.php": {shop, "[]"}},
			want: suite, wanted: files{"app/Bar.php": {shop, "[]"}},
		},
		{
			name: "a class that has no tests", tests: suite, partial: `"T\\A::one"`, args: `--gone T\a`, exit: 2,
			err: []string{`the baseline has no tests of the class T\a`},
		},
		{
			name: "a diff", diff: diffOfShop, tests: suite, partial: `"T\\A::one"`, was: measured, is: again,
			want: suite, wanted: files{"app/Bar.php": {shop, "[1,2]"}, "app/Foo.php": {edited, "[0]"}},
		},
		{
			name: "a diff from other code", diff: diffOfShop, tests: suite, partial: `"T\\A::one"`, exit: 2, is: again,
			was: files{"app/Foo.php": {fixed, "[0]"}}, err: []string{"the baseline is not of what the diff begins from", "app/Foo.php"},
		},
		{
			name: "a diff without all that changed", diff: diffOfShop, tests: suite, partial: `"T\\A::one"`, exit: 2, is: again,
			was: files{"app/Bar.php": {fixed, "[1]"}, "app/Foo.php": {shop, "[0]"}}, err: []string{"the baseline is not of what the diff begins from", "app/Bar.php"},
		},
		{
			name: "a diff of another signature", diff: strings.NewReplacer("@@ -7 +7 @@", "@@ -5 +5 @@", "-        return 1;", "-    public function open()", "+        return 2;", "+    public function open(): int").Replace(diffOfShop),
			tests: suite, partial: `"T\\A::one"`, was: files{"app/Foo.php": {strings.Replace(edited, "(): int", "()", 1), "[0]"}}, is: again, exit: 1, err: []string{`app/Foo.php: the signature of App\Shop::open changed, so nothing but a run of every test`},
		},
		{
			name: "a diff of what no test loaded", diff: "--- a/app/Bar.php\n+++ b/app/Bar.php\n@@ -5 +5 @@\n-    public function open()\n+    public function open(): int\n", tests: suite, partial: `"T\\A::one"`, was: files{}, is: files{},
			want: suite, wanted: files{},
		},
		{
			name: "a diff of no PHP", diff: diffOfShop + diffOfDocs, added: map[string]string{"README.md": "new\n"}, tests: suite, partial: `"T\\A::one"`, was: measured, is: again,
			exit: 1, err: []string{"README.md: it changed and is not measured"},
		},
		{
			name: "a diff of no PHP that is ignored", args: "--ignore README.md", diff: diffOfShop + diffOfDocs, added: map[string]string{"README.md": "new\n"}, tests: suite, partial: `"T\\A::one"`, was: measured, is: again,
			want: suite, wanted: files{"app/Bar.php": {shop, "[1,2]"}, "app/Foo.php": {edited, "[0]"}},
		},
		{
			name: "a diff of tests", diff: diffOfShop + diffOfTest, added: withTests(testUno), tests: suite, partial: `"T\\A::testUno"`, was: measured, is: again,
			want: `"T\\A::testUno","T\\B::two","T\\C::three"`, wanted: files{"app/Bar.php": {shop, "[1,2]"}, "app/Foo.php": {edited, "[0]"}},
		},
		{
			name: "a diff of tests that did not run again", diff: diffOfTest, added: withTests(testUno), tests: suite, partial: `"T\\B::two"`, was: files{}, is: files{},
			exit: 1, err: []string{`T\A has tests that changed and did not run again in partial.json`},
		},
		{
			name: "a diff of a helper of the tests", diff: strings.ReplaceAll(diffOfTest, "A.php", "Helper.php"), added: map[string]string{"tests/Helper.php": strings.Replace(testUno, "class A", "class Helper", 1)}, tests: suite, partial: `"T\\A::one"`, was: files{}, is: files{},
			exit: 1, err: []string{`tests/Helper.php: it changed and has T\Helper, of which the baseline has no test`},
		},
		{
			name: "a diff of functions for the tests", diff: "--- a/tests/f.php\n+++ b/tests/f.php\n@@ -2 +2 @@\n-function f() { return 1; }\n+function f() { return 2; }\n", added: map[string]string{"tests/f.php": "<?php\nfunction f() { return 2; }\n"}, tests: suite, partial: `"T\\A::one"`, was: files{}, is: files{},
			exit: 1, err: []string{"tests/f.php: it changed and has functions besides its tests"},
		},
		{name: "a path for nothing", args: "--ignore docs", exit: 2, err: []string{"--ignore is for a --diff"}},
		{name: "a class and a diff", args: `--gone T\A`, diff: diffOfShop, exit: 2, err: []string{"[diff gone]"}},
		{name: "no partial run", args: "--partial=nope.json", exit: 2, err: []string{"nope.json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sources := map[string]string{"app/Foo.php": edited, "app/Bar.php": shop, "lib/Foo.php": shop}
			maps.Copy(sources, tc.added)
			if tc.diff != "" {
				tc.args += " --diff -"
			}
			dir := project(t, sources)
			document := func(tests string, of files) string {
				var entries []string
				for _, path := range slices.Sorted(maps.Keys(of)) {
					entries = append(entries, fmt.Sprintf(`%q:{"sha256":"%x","lines":{"7":%s},"functions":{}}`, path, sha256.Sum256([]byte(of[path][0])), of[path][1]))
				}
				start, _, _ := strings.Cut(reportOfA, `"app/Foo.php"`)
				return changed(t, start, "/srv/app", filepath.ToSlash(dir), testOfA, tests) + strings.Join(entries, ",") + "}}\n"
			}
			for name, src := range map[string]string{"baseline.json": document(tc.tests, tc.was), "partial.json": document(tc.partial, tc.is)} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			args := append([]string{"coverage", "stitch", "--baseline", "baseline.json", "--partial", "partial.json", "-o", "out.json"}, strings.Fields(tc.args)...)
			exit, _, told := run(dir, tc.diff, false, args...)
			told = unplaced(told, dir, "DIR")
			if exit != tc.exit {
				t.Errorf("exit %d: %s", exit, told)
			}
			for _, part := range tc.err {
				if !strings.Contains(told, part) {
					t.Errorf("no %q in %q", part, told)
				}
			}
			if _, err := os.Stat(filepath.Join(dir, "out.json")); (err == nil) != (exit == 0) {
				t.Errorf("exit %d and %v", exit, err)
			}
			if exit == 0 {
				if got, want := read(t, filepath.Join(dir, "out.json")), document(tc.want, tc.wanted); got != want {
					t.Errorf("got\n%s\nwant\n%s", got, want)
				}
			}
		})
	}
}

// TestCoverageConvertAsPHPCodeCoverage goes by what php-code-coverage itself wrote of the same runs.
func TestCoverageConvertAsPHPCodeCoverage(t *testing.T) {
	const cases, rootMark = "testdata/codecoverage", "@ROOT@"
	digest, text := regexp.MustCompile(`@SHA:([^@]+)@`), regexp.MustCompile(`s:\d+:"([^"]*)"`)
	bounds := " --low-upper-bound 40 --high-lower-bound 80"
	usual := map[string]string{
		"coverage.cov": "php-14.5", "coverage-12.cov": "php-12", "disregard/coverage-12.cov": "php-12 --disable-coverage-ignore --ignore-deprecated-code",
		"text.txt": "text", "text-colors.txt": "text" + bounds, "text-uncovered.txt": "text --show-uncovered-for-coverage-text", "text-summary.txt": "text --only-summary-for-coverage-text",
		"crap4j.xml": "crap4j", "crap4j-threshold.xml": "crap4j --crap4j-threshold 5",
		"openclover.xml": "openclover", "disable-ignore/openclover.xml": "openclover --disable-coverage-ignore", "ignore-deprecated/openclover.xml": "openclover --ignore-deprecated-code",
		"xml": "phpunit-xml", "xml-nosource": "phpunit-xml --exclude-source-from-xml-coverage", "jsonl": "jsonl",
	}
	for name, goldens := range map[string]map[string]string{
		"edge": usual, "foo": usual, "tree": usual,
		"paths": {
			"path-coverage/coverage.cov": "php-14.5 --path-coverage", "path-coverage/coverage-12.cov": "php-12 --path-coverage", "path-coverage/coverage-14.7.cov": "php --path-coverage", "path-coverage/coverage-14.6.cov": "php-14.6 --path-coverage", "path-coverage/disable-ignore.cov": "php-14.5 --path-coverage --disable-coverage-ignore",
			"path-coverage-targeting/coverage.cov": "php-14.5 --path-coverage --coverage-targeting", "path-coverage-targeting/coverage-12.cov": "php-12 --path-coverage --coverage-targeting",
			"path-coverage/text.txt": "text --path-coverage", "path-coverage/text-colors.txt": "text --path-coverage" + bounds,
			"path-coverage/crap4j.xml": "crap4j --path-coverage", "path-coverage/xml": "phpunit-xml --path-coverage",
		},
		"targets": {
			"targeting/coverage.cov": "php-14.5 --coverage-targeting", "targeting/coverage-12.cov": "php-12 --coverage-targeting",
			"targeting/openclover.xml": "openclover --coverage-targeting", "targeting/xml": "phpunit-xml --coverage-targeting",
			"strict/coverage.cov": "php-14.5 --coverage-targeting --strict-coverage", "strict/coverage-12.cov": "php-12 --coverage-targeting --strict-coverage",
			"strict/openclover.xml": "openclover --coverage-targeting --strict-coverage",
		},
	} {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(cases, "phpunit"))); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(dir, os.DirFS(filepath.Join(cases, name, "project"))); err != nil {
			t.Fatal(err)
		}
		document := digest.ReplaceAllStringFunc(read(t, filepath.Join(cases, name, "report.json")), func(mark string) string {
			return fmt.Sprintf("%x", sha256.Sum256([]byte(read(t, filepath.Join(dir, digest.FindStringSubmatch(mark)[1])))))
		})
		if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(strings.ReplaceAll(document, rootMark, filepath.ToSlash(dir))), 0o600); err != nil {
			t.Fatal(err)
		}
		general := func(out string) string {
			out = text.ReplaceAllStringFunc(out, func(value string) string {
				inner := text.FindStringSubmatch(value)[1]
				if strings.HasSuffix(inner, ".php") {
					value = filepath.ToSlash(value)
				}
				if strings.Contains(inner, dir) {
					return `s:@LEN@:"` + unplaced(inner, dir, rootMark) + `"`
				}
				return value
			})
			return unplaced(out, dir, rootMark)
		}
		for golden, args := range goldens {
			wanted := filepath.Join(cases, name, "golden", golden)
			several := filepath.Ext(golden) == ""
			command := append([]string{"coverage", "convert", "report.json", "--format"}, strings.Fields(args)...)
			if several {
				command = append(command, "-o", args)
			}
			exit, out, told := run(dir, "", strings.Contains(golden, "colors"), command...)
			if exit != 0 {
				t.Errorf("%s, %s: exit %d: %s", name, golden, exit, told)
				continue
			}
			if notices := strings.NewReplacer("coverage", "warnings", ".cov", ".txt").Replace(golden); name == "targets" && notices != golden {
				if got, want := unplaced(told, dir, rootMark), read(t, filepath.Join(cases, name, "golden", notices)); ordered(got) != ordered(want) {
					t.Errorf("%s: got\n%s\nwant\n%s", notices, got, want)
				}
			}
			got, want := map[string]string{golden: out}, map[string]string{}
			if several {
				got = tree(t, filepath.Join(dir, args))
				want = tree(t, wanted)
			} else {
				want[golden] = read(t, wanted)
			}
			for file := range got {
				if _, is := want[file]; !is {
					t.Errorf("%s, %s: %s is too much", name, golden, file)
				}
			}
			for file, want := range want {
				got := general(got[file])
				if got == want {
					continue
				}
				at := 0
				for at < min(len(got), len(want)) && got[at] == want[at] {
					at++
				}
				from := max(0, at-200)
				t.Errorf("%s, %s, %s from byte %d:\n%q\nwant:\n%q", name, golden, file, at, got[from:min(len(got), at+200)], want[from:min(len(want), at+200)])
			}
		}
	}
}

// tree gives the files in a directory by their paths in it.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(dir, path)
		files[filepath.ToSlash(name)] = read(t, path)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCoverageConvertRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		args, want string
	}{
		"flag of another format":      {"lcov --only-summary-for-coverage-text", "--only-summary-for-coverage-text is for text\n"},
		"default of another format":   {"text --crap4j-threshold 30", "--crap4j-threshold is for crap4j\n"},
		"paths that are not in it":    {"jsonl --path-coverage -o out", "--path-coverage is for text, crap4j, phpunit-xml, php, php-14.6, php-14.5, php-12\n"},
		"deprecated in no such":       {"clover --ignore-deprecated-code", "--ignore-deprecated-code is for text, crap4j, openclover, phpunit-xml, jsonl, php, php-14.6, php-14.5, php-12\n"},
		"bounds in no order":          {"text --low-upper-bound 95", "--low-upper-bound and --high-lower-bound: the bounds 95 and 90 are not in order from 0 to 100\n"},
		"no threshold":                {"crap4j --crap4j-threshold 0", "--crap4j-threshold has to be 1 or more\n"},
		"directory without a name":    {"jsonl", "jsonl is a directory: name it with --output\n"},
		"directory of something else": {"jsonl -o src", "src has Cart.php, which would be lost: name a directory of its own\n"},
		"strict without targeting":    {"php --strict-coverage", "--strict-coverage is for --coverage-targeting\n"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := project(t, map[string]string{"src/Cart.php": cart, "report.json": reportOf("/srv/app", nil)})
			exit, out, told := run(dir, "", false, append([]string{"coverage", "convert", "report.json", "--format"}, strings.Fields(tc.args)...)...)
			if exit != 2 || out != "" || !strings.HasSuffix(told, tc.want) {
				t.Errorf("exit %d, %q, %q, want %q", exit, out, told, tc.want)
			}
			if got := read(t, filepath.Join(dir, "src/Cart.php")); got != cart {
				t.Errorf("the directory has %q", got)
			}
		})
	}
}

// decisions gives the branches and the paths of a function that decides so many times, one after another.
func decisions(count int, gaps string) string {
	var outcomes, nodes []string
	for i := range count {
		outcomes = append(outcomes, fmt.Sprintf(`{"id":"o%[1]d","site":%[3]d,"kind":"IfTrue","line":7,"span":null,"hits":[0]},{"id":"o%[2]d","site":%[3]d,"kind":"IfFalse","line":7,"span":null,"hits":[]}`, 2*i, 2*i+1, i))
		nodes = append(nodes, fmt.Sprintf(`{"ends":false,"next":{"o%[1]d":%[3]d,"o%[2]d":%[3]d}}`, 2*i, 2*i+1, i+1))
	}
	nodes = append(nodes, `{"ends":true,"next":{}}`)
	return `"outcomes":[` + strings.Join(outcomes, ",") + `],"loops":[],"paths":{"graph":{"nodes":[` + strings.Join(nodes, ",") + `],"entries":[0]},"taken":[],"gaps":[` + gaps + `]}`
}

func TestCoverageConvertPathsNotKnownInFull(t *testing.T) {
	const none = `"outcomes":[],"loops":[]`
	bare, _, _ := strings.Cut(decisions(1, ""), `,"paths"`)
	sources := map[string]string{"app/Shop.php": shop}
	for name, tc := range map[string]struct {
		function, told string
		exit           int
	}{
		"not recorded": {bare, "the report has no paths: run the tests with opcov.path_coverage=1\n", 2},
		"no graph":     {bare + `,"paths":{"graph":null,"taken":[],"gaps":["irreducible_loop"]}`, "its paths are not known (irreducible_loop)\n", 2},
		"too many":     {decisions(17, ""), "it has more paths than can be listed: at most 65536 are\n", 2},
		"some missing": {decisions(1, `"too_many_activations"`), "app/Shop.php: some paths of App\\Shop::open may be missing as taken: too_many_activations\n", 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir := project(t, maps.Clone(sources))
			if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(changed(t, reportOf(dir, sources), none, tc.function)), 0o600); err != nil {
				t.Fatal(err)
			}
			exit, out, told := run(dir, "", false, "coverage", "convert", "report.json", "--format", "text", "--path-coverage")
			if exit != tc.exit || !strings.HasSuffix(unplaced(told, dir, "DIR"), tc.told) || (out == "") != (tc.exit != 0) {
				t.Errorf("exit %d, %q, %q, want %q", exit, out, told, tc.told)
			}
		})
	}
}
