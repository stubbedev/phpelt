package cli_test

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/internal/fake"
)

const (
	// fakePHP answers as PHP does that is looked at, and else runs what is in the variable FAKE with the
	// directory for the parts of the report in $parts.
	fakePHP = `slashed() { printf %s "$1" | tr '\\' /; }
for last; do :; done
last="$(slashed "$last")"
case "$*" in
*doctor.php*)
	[ -z "$FAKE_LOADED" ] && { echo '{"loaded":false,"php":"8.5.12","zts":false,"sapi":"cli"}' > "$last"; exit; }
	dir="${last%/*}"
	echo '{"loaded":true,"php":"8.5.12","zts":false,"sapi":"cli","version":"1.0.0","reported":true,"status":{"vm_kind":"HYBRID","conflicts":[]}}' > "$last"
	echo '{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":[],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"absolute"},"tests":["probe"],"files":{"'$dir'/probe.php":{"sha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","lines":{"4":[0],"5":[0],"7":[]},"functions":{"phpelt_doctor_probe":{"span":null,"outcomes":[{"id":"o0","site":1,"kind":"IfTrue","line":4,"span":null,"hits":[0]},{"id":"o1","site":1,"kind":"IfFalse","line":4,"span":null,"hits":[]}],"loops":[]}}}}}' > "$dir/report.json"
	exit ;;
*project.php*)
	for argument; do case "$(slashed "$argument")" in */result.json) { printf %s '{"scanned":"/etc/php","prepended":""'; cat ${FAKE_TOLD:+"$FAKE_TOLD"} < /dev/null; echo '}'; } > "$argument" ;; esac; done
	exit ;;
esac
echo "${0##*/}" > ran
ini="$(slashed "${PHP_INI_SCAN_DIR#/etc/php?}")"
parts="${ini%/ini}/parts"
eval "$FAKE"
`
	twoParts = `echo "$REPORT_A" > "$parts/a.json"; echo "$REPORT_B" > "$parts/b.json"; echo "$REPORT_B" > "$parts/a.1-c.json"; echo '{"dropped":["a.1"]}' > "$parts/a.note"; `
)

func TestCoverageRun(t *testing.T) {
	reportOfB := changed(t, reportOfA, testOfA, `"BTest::test_b"`)
	both := changed(t, reportOfA, testOfA, testOfA+`,"BTest::test_b"`, "[0]", "[0,1]")
	for _, tc := range []struct {
		name, does, args string
		unloaded, signal bool
		exit             int
		err              []string
		out              string
	}{
		{name: "the tests pass", does: twoParts, out: both, err: []string{"what composer.json loads", ": src\n"}},
		{name: "the tests fail", does: twoParts + "exit 5", exit: 5, out: both},
		{name: "a signal ends the tests", does: twoParts + "kill -9 $$", signal: true, exit: 137, out: both},
		{name: "a directory that is new", does: twoParts, args: "-o build/new/out.json", out: both},
		{name: "a setting reaches PHP", does: `grep -qx "memory_limit='1G'" "$ini/phpelt.ini" && ` + twoParts, args: "-d memory_limit=1G", out: both},
		{name: "another PHP than the command names", does: twoParts, args: "--php ./other", out: both},
		{name: "a PHP without the extension", does: twoParts + `echo '{"unmeasured":"/opt/php (PHP 7.4.1)"}' > "$parts/d.note"`, out: both, err: []string{"warning: /opt/php (PHP 7.4.1) does not load"}},
		{name: "only a test that does not count", does: `echo "$REPORT_A" > "$parts/a.1-b.json"; echo '{"dropped":["a.1"]}' > "$parts/a.note"`, exit: 2, err: []string{"only tests that do not count"}},
		{name: "nothing is measured", does: "exit 0", exit: 2, err: []string{"no PHP was measured"}},
		{name: "nothing is measured of tests that fail", does: "exit 5", exit: 5, err: []string{"no PHP was measured"}},
		{name: "no file is loaded", does: `echo '{}' > "$parts/a.note"`, exit: 2, err: []string{"loaded none of the files"}},
		{name: "a process fails to measure", does: twoParts + `echo '{"problem":"no memory"}' > "$parts/d.note"`, exit: 2, err: []string{"no whole report", "no memory"}},
		{name: "no extension", unloaded: true, exit: 3, err: []string{"extension-not-loaded", "add extension=opcov", "nothing was run"}},
		{name: "a setting that is made here", args: "-d opcov.enabled=0", exit: 2, err: []string{"opcov.enabled"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.signal && runtime.GOOS == "windows" {
				t.Skip("no signal ends a process of Windows")
			}
			dir := project(t, map[string]string{"src/A.php": "<?php\n"})
			for _, name := range []string{"php", "other"} {
				fake.Program(t, filepath.Join(dir, name), fakePHP)
			}
			temporary := t.TempDir()
			for _, variable := range []string{"TMPDIR", "TMP"} {
				t.Setenv(variable, temporary)
			}
			t.Setenv("FAKE", tc.does)
			t.Setenv("REPORT_A", reportOfA)
			t.Setenv("REPORT_B", reportOfB)
			if !tc.unloaded {
				t.Setenv("FAKE_LOADED", "yes")
			}
			args := append([]string{"coverage", "run"}, strings.Fields(tc.args)...)
			exit, _, told := run(dir, "", false, append(args, "--", "./php", "tests.php")...)
			if exit != tc.exit {
				t.Errorf("exit %d: %s", exit, told)
			}
			for _, part := range tc.err {
				if !strings.Contains(told, part) {
					t.Errorf("no %q in %q", part, told)
				}
			}
			to := "coverage.json"
			if _, given, is := strings.Cut(tc.args, "-o "); is {
				to = given
			}
			written, err := os.ReadFile(filepath.Join(dir, to))
			if string(written) != tc.out || (err == nil) != (tc.out != "") {
				t.Errorf("%v, got\n%s\nwant\n%s", err, written, tc.out)
			}
			ran, err := os.ReadFile(filepath.Join(dir, "ran"))
			if (err == nil) != (tc.exit != 3 && !strings.Contains(tc.args, "opcov.")) {
				t.Errorf("whether the tests ran: %v", err)
			}
			if other := strings.Contains(tc.args, "--php"); len(ran) > 0 && other != (string(ran) == "other\n") {
				t.Errorf("run by %s", ran)
			}
			if rest, err := os.ReadDir(temporary); err != nil || len(rest) > 0 {
				t.Errorf("left behind: %v, %v", rest, err)
			}
		})
	}
}

func TestCoverageRunWritesTheReportsOfPHPUnit(t *testing.T) {
	const asks = `,"file":"DIR/phpunit.xml","missing":["DIR/gone"],"registered":["OpCov\\PHPUnit\\Extension"],"wanted":{"reports":{"text":"php://stdout","clover":"build/clover.xml","html":"build/html","php":"build/c.cov"},"release":"RELEASE","threshold":30,"summary":true}`
	for name, tc := range map[string]struct {
		command, release string
		exit, tests      int
		written          []string
		err              []string
	}{
		"all":              {command: "vendor/bin/phpunit", release: "14.7.3", written: []string{"clover.xml", "html/index.html", "c.cov"}},
		"the tests fail":   {command: "vendor/bin/phpunit", release: "12.5.1", tests: 2, exit: 2, written: []string{"clover.xml", "html/index.html", "c.cov"}},
		"an unknown .cov":  {command: "vendor/bin/phpunit", release: "14.0.0", exit: 2, written: []string{"clover.xml", "html/index.html"}, err: []string{"writing the php that PHPUnit was told to: no format is the .cov of php-code-coverage 14.0.0"}},
		"no runner is run": {command: "tests.php", release: "14.7.3", err: []string{"phpunit.xml asks for reports of the coverage"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := project(t, map[string]string{"src/Shop.php": shop})
			temporary := t.TempDir()
			told, report := filepath.Join(temporary, "told"), filepath.Join(temporary, "report.json")
			for path, content := range map[string]string{
				told:   strings.NewReplacer("DIR", filepath.ToSlash(dir), "RELEASE", tc.release).Replace(asks),
				report: reportOf(dir, map[string]string{"src/Shop.php": shop}),
			} {
				if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			fake.Program(t, filepath.Join(dir, "php"), fakePHP)
			t.Setenv("FAKE_LOADED", "yes")
			t.Setenv("FAKE_TOLD", told)
			t.Setenv("FAKE", `echo "$*" > args; cat "$REPORT" > "$parts/a.json"; exit `+strconv.Itoa(tc.tests))
			t.Setenv("REPORT", report)
			exit, out, said := run(dir, "", false, "coverage", "run", "--", "./php", tc.command, "--coverage-html", "build/html", "-v")
			if exit != tc.exit {
				t.Errorf("exit %d: %s", exit, said)
			}
			for _, part := range append(tc.err, "phpunit.xml names gone, which is not there", `phpunit.xml names OpCov\PHPUnit\Extension, of which nothing is used`, "counts for all that it ran: coverage.json: the project has no test ATest::test_a") {
				if len(tc.written) == 0 && strings.Contains(part, "counts for all") {
					continue
				}
				if strings.Count(said, part) != 1 {
					t.Errorf("no single %q in %q", part, said)
				}
			}
			args, want := read(t, filepath.Join(dir, "args")), tc.command+" --no-coverage -v\n"
			if len(tc.written) == 0 {
				want = tc.command + " --coverage-html build/html -v\n"
			}
			if args != want {
				t.Errorf("run with %q, not %q", args, want)
			}
			if summary := strings.Contains(out, "Code Coverage Report Summary:"); summary != (len(tc.written) > 0) {
				t.Errorf("printed %q", out)
			}
			for _, name := range []string{"clover.xml", "html/index.html", "c.cov"} {
				if _, err := os.Stat(filepath.Join(dir, "build", name)); (err == nil) != slices.Contains(tc.written, name) {
					t.Errorf("%s: %v", name, err)
				}
			}
		})
	}
}

func TestCoverageRunMergesInRounds(t *testing.T) {
	const parts = 300
	dir := project(t, map[string]string{"src/A.php": "<?php\n"})
	fake.Program(t, filepath.Join(dir, "php"), fakePHP)
	t.Setenv("FAKE_LOADED", "yes")
	t.Setenv("FAKE", `i=0; while [ $i -lt `+strconv.Itoa(parts)+` ]; do echo "${REPORT_A%%ATest*}T$i${REPORT_A#*ATest}" > "$parts/$i.json"; i=$((i+1)); done`)
	t.Setenv("REPORT_A", reportOfA)
	if exit, _, told := run(dir, "", false, "coverage", "run", "--", "./php", "tests.php"); exit != 0 {
		t.Fatalf("exit %d: %s", exit, told)
	}
	if got := strings.Count(read(t, filepath.Join(dir, "coverage.json")), "::test_a"); got != parts {
		t.Errorf("%d tests, not %d", got, parts)
	}
}
