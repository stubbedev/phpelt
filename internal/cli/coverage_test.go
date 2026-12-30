package cli_test

import (
	"os"
	"path/filepath"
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
