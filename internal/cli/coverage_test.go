package cli_test

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
func reportOf(dir string, sources map[string]string) string {
	var files []string
	for _, path := range slices.Sorted(maps.Keys(sources)) {
		files = append(files, fmt.Sprintf(`%q:{"sha256":"%x","lines":{"7":[0]},"functions":{"App\\Shop::open":{"span":[5,5,8,6],"outcomes":[],"loops":[]}}}`, path, sha256.Sum256([]byte(sources[path]))))
	}
	start, _, _ := strings.Cut(reportOfA, `"app/Foo.php"`)
	return strings.Replace(start, "/srv/app", dir, 1) + strings.Join(files, ",") + "}}\n"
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
			if exit != tc.exit || !strings.Contains(told, strings.ReplaceAll(tc.err, "DIR", dir)) {
				t.Errorf("exit %d: %s", exit, told)
			}
			_, to, given := strings.Cut(tc.args, " -o ")
			if _, err := os.Stat(filepath.Join(dir, to)); given && (err == nil) != (exit == 0) {
				t.Errorf("%s: %v", to, err)
			}
			if given && exit == 0 {
				out = read(t, filepath.Join(dir, to))
			}
			if want := strings.ReplaceAll(tc.out, "DIR", dir); out != want {
				t.Errorf("got\n%s\nwant\n%s", out, want)
			}
		})
	}
}

func TestCoverageConvertReadsAnyName(t *testing.T) {
	dir := project(t, map[string]string{"app/caf\xe9.php": shop})
	document := strings.Replace(reportOf(dir, map[string]string{"app/cafe.php": shop}), "cafe", "caf%E9", 1)
	if err := os.WriteFile(filepath.Join(dir, "report.json"), []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	exit, out, told := run(dir, "", false, "coverage", "convert", "report.json", "-f", "lcov")
	if want := "SF:" + dir + "/app/caf\xe9.php\n"; exit != 0 || !strings.Contains(out, want) {
		t.Errorf("exit %d: %s\nno %q in %s", exit, told, want, out)
	}
}
