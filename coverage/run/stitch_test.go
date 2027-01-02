package run

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/latest"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	was    = "<?php\nnamespace App;\nfinal class Cart\n{\n    public function total(): int\n    {\n        return 1;\n    }\n}\n"
	suite  = "<?php\nnamespace T;\nfinal class CartTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testOne(): void {}\n    public function testTwo(): void {}\n}\n"
	source = "src/Cart.php"
)

func reportOf(dir, src, tests, hits string) string {
	return fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["src"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":[%s],"files":{%q:{"sha256":"%x","lines":{"7":%s},"functions":{}}}}`,
		filepath.ToSlash(dir), tests, source, sha256.Sum256([]byte(src)), hits)
}

func TestReportsAreBroughtUpToDate(t *testing.T) {
	const one, two = `"T\\CartTest::testOne"`, `"T\\CartTest::testTwo"`
	for _, tc := range []struct{ name, now, partial, hits, refused string }{
		{name: "a changed body", now: strings.Replace(was, "return 1", "return 2", 1), partial: one, hits: "[0]"},
		{name: "a new constant", now: strings.Replace(was, "{\n    public", "{\n    const A = 1;\n    public", 1), partial: one, hits: "[0]", refused: "nothing but a run of every test tells"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			write := func(name, src string) string {
				t.Helper()
				path := filepath.Join(dir, name)
				if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(src), 0o644)); err != nil {
					t.Fatal(err)
				}
				return path
			}
			write("composer.json", `{"autoload": {"psr-4": {"App\\": "src/", "T\\": "tests/", "PHPUnit\\Framework\\": "stubs/"}}}`)
			write("vendor/composer/installed.json", `{"packages": [{"name": "phpunit/phpunit", "version": "12.0.0", "install-path": "../phpunit/phpunit"}]}`)
			write("stubs/TestCase.php", "<?php\nnamespace PHPUnit\\Framework;\nabstract class TestCase {}\n")
			write("tests/CartTest.php", suite)
			write(source, was)
			for _, args := range [][]string{{"init", "--quiet"}, {"add", "--all"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "--quiet", "--message", "one"}} {
				if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v: %s", args, err, out)
				}
			}
			to := write("coverage.json", reportOf(dir, was, one+","+two, "[0]"))
			before := reportOf(dir, was, one+","+two, "[0]")
			write(source, tc.now)
			host := composer.OSHost()
			layout, err := workspace.Read(host, dir, workspace.Options{})
			if err != nil {
				t.Fatal(err)
			}
			project, err := layout.Open()
			if err != nil {
				t.Fatal(err)
			}
			last, err := latest.Open(to, dir, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = last.Close() }()
			differs, err := change.FromGit(t.Context(), host.FS, dir, change.Revisions{}, nil)
			if err != nil {
				t.Fatal(err)
			}
			write("run/"+parts+"/1"+partSuffix, reportOf(dir, tc.now, tc.partial, tc.hits))
			ready := &Run{dir: filepath.Join(dir, "run")}
			set := touched.Of(differs)
			bounds, err := set.Within(touched.Opened(project), touched.Run{Header: last.Header(), Selection: report.FormerSelectionBelow(dir)}, change.Below(dir, []string{"run"}))
			if err == nil {
				err = last.Read(func(from *io.SectionReader) error {
					return files.Write(to, func(out io.Writer) error {
						_, err := ready.Stitch(t.Context(), out, report.Input{Name: to, From: from}, bounds)
						return err
					})
				})
			}
			raw, failed := os.ReadFile(to)
			if failed != nil {
				t.Fatal(failed)
			}
			if tc.refused != "" {
				if _, is := errors.AsType[*report.Refusal](err); !is || !strings.Contains(err.Error(), tc.refused) || string(raw) != before {
					t.Errorf("%v, with the report %s", err, raw)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := last.Read(func(*io.SectionReader) error { return nil }); err != nil {
				t.Errorf("who reads the report before it goes on: %v", err)
			}
			if got := string(raw); !strings.Contains(got, fmt.Sprintf("%x", sha256.Sum256([]byte(tc.now)))) || !strings.Contains(got, "testTwo") {
				t.Errorf("the report is %s", got)
			}
		})
	}
}
