package cli_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/internal/fake"
)

// callsVariable names the file that has the command line of each PHP that was started.
const callsVariable = "CALLS"

// checkable gives a project whose PHP is a fake one, that answers with the report $PART where some tests are chosen.
func checkable(t *testing.T) (dir string) {
	t.Helper()
	dir = repository(t, "plain")
	apply(t, dir,
		edit{path: "vendor/bin/phpunit", to: "#!/usr/bin/env php\n<?php\n"},
		edit{path: ".gitignore", to: "/ran\n"})
	fake.Program(t, filepath.Join(dir, "php"), "printf \"%s\\n\" \"$*\" >> \"$"+callsVariable+"\"\neval \"$BEFORE\"\n"+fakePHP)
	commit(t, dir)
	t.Setenv("FAKE_LOADED", "yes")
	t.Setenv("FAKE", passes)
	t.Setenv(callsVariable, filepath.Join(t.TempDir(), "calls"))
	return dir
}

const passes = `case "$*" in *--filter*) cat "$PART" ;; *) cat "$WHOLE" ;; esac > "$parts/a.json"; `

func TestCoverageCheck(t *testing.T) {
	const vatTests = `"Shop\\Tests\\CartTest::testAddsVat#one","Shop\\Tests\\CartTest::testAddsVat#two","Shop\\Tests\\PrinterTest::testReceipt"`
	vatRan := ranLines{
		"src/helpers.php": {7: {0, 1}}, "src/Vat.php": {11: {0, 1, 2}}, "src/Free.php": {9: {}}, "src/Rate.php": {},
		"src/Cart.php": {12: {0, 1, 2}, 16: {0, 1}, 17: {0, 1}, 21: {0, 1, 2}, 23: {0, 1, 2}, 28: {}}, "src/Printer.php": {9: {2}, 14: {}, 19: {}},
	}
	shifted := ranLines{"src/Vat.php": {12: {0, 1, 2}}}
	for path, lines := range vatRan {
		if shifted[path] == nil {
			shifted[path] = lines
		}
	}
	freeRan := ranLines{"src/Free.php": {9: {0}}, "src/Rate.php": {}}
	const freeTests = `"Shop\\Tests\\FreeTest::testIsNothing"`
	dir := checkable(t)
	state := filepath.Join(t.TempDir(), "state")
	var told strings.Builder
	for _, step := range []struct {
		name    string
		edits   []edit
		partly  string
		ran     ranLines
		does    string
		without bool
		commits bool
		args    string
	}{
		{name: "the first check"},
		{name: "nothing changed"},
		{name: "a file that the runner writes", edits: []edit{{path: ".phpunit.result.cache", to: "{}"}}},
		{name: "a body", edits: []edit{{path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100) + (0"}}, partly: vatTests, ran: vatRan},
		{name: "nothing changed since, in another format", args: "--format json"},
		{name: "a comment", edits: []edit{{path: "src/Vat.php", from: "    public const", to: "    // of the price\n    public const"}}, partly: vatTests, ran: shifted},
		{name: "a test that fails", edits: []edit{{path: "src/Free.php", from: "return 0;", to: "return 1;"}}, partly: freeTests, ran: freeRan, does: "echo 'one failed'; exit 1"},
		{name: "that again", partly: freeTests, ran: freeRan, does: "echo 'one failed'; exit 1"},
		{name: "that mended", edits: []edit{{path: "src/Free.php", from: "return 1;", to: "return 0 + 0;"}}, partly: freeTests, ran: freeRan},
		{name: "a part that does not fit", edits: []edit{{path: "src/Free.php", from: "return 0 + 0;", to: "return 0 + 0 + 0;"}}, partly: freeTests, ran: freeRan, does: `case "$*" in *--filter*) echo '{}' > "$parts/a.note" ;; *) cat "$WHOLE" > "$parts/a.json" ;; esac`},
		{name: "a signature", edits: []edit{{path: "src/Cart.php", from: "isEmpty(): bool", to: "isEmpty(bool $all = false): bool"}}},
		{name: "the same code in a commit", commits: true},
		{name: "a body without the extension", edits: []edit{{path: "src/Free.php", from: "return 0 + 0 + 0;", to: "return 0 * 1;"}}, does: "exit 0", without: true},
		{name: "nothing changed, still without it", without: true},
		{name: "a comment, with it again", edits: []edit{{path: "src/Free.php", from: "    public", to: "    // nothing\n    public"}}, partly: freeTests, ran: ranLines{"src/Free.php": {10: {0}}, "src/Rate.php": {}}},
		{name: "other packages", edits: []edit{{path: "vendor/composer/installed.json", from: `"packages": [`, to: `"packages": [{"name": "a/b", "version": "1.0.0", "install-path": "../a/b"},`}}},
		{name: "every test is asked for", args: "--all"},
		{name: "a file that is ignored", edits: []edit{{path: "README.md", to: "Two.\n"}}, args: "--ignore README.md"},
		{name: "that not ignored any more"},
	} {
		apply(t, dir, step.edits...)
		if step.commits {
			git(t, dir, "commit", "--quiet", "--all", "--message", "two")
		}
		whole := plainRan()
		if strings.Contains(read(t, filepath.Join(dir, "src/Free.php")), "//") {
			whole["src/Free.php"] = map[int][]int{10: {3}}
		}
		if strings.Contains(read(t, filepath.Join(dir, "src/Vat.php")), "//") {
			whole["src/Vat.php"] = map[int][]int{12: {0, 1, 4}}
		}
		t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, whole))
		if step.partly != "" {
			t.Setenv("PART", reportFor(t, dir, "src", step.partly, step.ran))
		}
		t.Setenv("FAKE", passes)
		if step.does != "" {
			t.Setenv("FAKE", step.does)
		}
		t.Setenv("FAKE_LOADED", map[bool]string{false: "yes"}[step.without])
		args := append([]string{"coverage", "check", "--state", state}, strings.Fields(step.args)...)
		exit, out, err := run(dir, "", false, append(args, "--", "./php", "vendor/bin/phpunit", "--testdox")...)
		fmt.Fprintf(&told, "=== %s: exit %d\n%s%s%s--- answer\n%s", step.name, exit, calls(t), "--- told\n", err, out)
	}
	golden(t, "check-flow", regexp.MustCompile(`\w+ \([0-9a-f]{12}\)`).ReplaceAllString(unplaced(told.String(), dir, "<project>"), "<branch> (<commit>)"))
	left, err := os.ReadDir(state)
	if err != nil || len(left) != 5 {
		t.Errorf("left are %v, %v", left, err)
	}
}

// calls gives the runs of tests since it was last asked, and whether any other PHP was started.
func calls(t *testing.T) string {
	t.Helper()
	path := os.Getenv(callsVariable)
	src, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "no PHP was started\n"
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	var ran strings.Builder
	for line := range strings.Lines(string(src)) {
		if _, tests, is := strings.Cut(line, "vendor/bin/phpunit"); is {
			ran.WriteString("phpunit" + tests)
		}
	}
	if ran.Len() == 0 {
		return "no test was run\n"
	}
	return ran.String()
}

func TestCoverageCheckWithoutAStateToTrust(t *testing.T) {
	dir := checkable(t)
	state := t.TempDir()
	t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, plainRan()))
	check := func() (int, string) {
		exit, _, told := run(dir, "", false, "coverage", "check", "--state", state, "--", "./php", "vendor/bin/phpunit")
		return exit, told
	}
	if exit, told := check(); exit != 0 {
		t.Fatalf("exit %d: %s", exit, told)
	}
	report := func() string {
		found, err := filepath.Glob(filepath.Join(state, "report-*"))
		if err != nil || len(found) != 1 {
			t.Fatalf("%v, %v", found, err)
		}
		return found[0]
	}
	for _, c := range []struct {
		name, why string
		spoil     func() error
	}{
		{"a state that is cut", "reading what the last check left", func() error { return os.Truncate(filepath.Join(state, "state.json"), 40) }},
		{"a report that is cut", "the last report cannot be read", func() error { return os.Truncate(report(), 40) }},
		{"no report", "the last report cannot be read", func() error { return os.Remove(report()) }},
		{"a report of a check that was killed", "", func() error { return os.WriteFile(filepath.Join(state, "report-1.json"), []byte("{"), 0o600) }},
	} {
		apply(t, dir, edit{path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100 + 0"})
		if err := c.spoil(); err != nil {
			t.Fatal(err)
		}
		t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, plainRan()))
		t.Setenv("PART", os.Getenv("WHOLE"))
		exit, told := check()
		if exit != 0 && exit != 1 || !strings.Contains(told, c.why) || strings.Contains(told, "running every test") != (c.why != "") {
			t.Errorf("%s: exit %d: %s", c.name, exit, told)
		}
		report()
	}
}

func TestCoverageCheckRefuses(t *testing.T) {
	dir := checkable(t)
	plain := project(t, map[string]string{"src/A.php": "<?php\n"})
	for _, c := range []struct{ dir, args, why string }{
		{dir, "--depth=-1", "--depth takes a number from 0"},
		{dir, "--format xml", `no such format: "xml", only text, json, markdown`},
		{dir, "vendor/bin/phpunit", "is not after --"},
		{dir, "--base nowhere", "nowhere"},
		{plain, "", "git"},
	} {
		args := append([]string{"coverage", "check", "--state", t.TempDir()}, strings.Fields(c.args)...)
		if exit, out, told := run(c.dir, "", false, args...); exit != 2 || out != "" || !strings.Contains(told, c.why) {
			t.Errorf("%s: exit %d: %s%s", c.args, exit, told, out)
		}
	}
	if exit, _, told := run(dir, "", false, "coverage", "check"); exit != 2 || !strings.Contains(told, "--state") {
		t.Errorf("without a cache directory: exit %d: %s", exit, told)
	}
}

// A runner of which no test is found runs all of its own, unless there is a command that does not name it.
func TestCoverageCheckOfWhatIsNotFound(t *testing.T) {
	dir := checkable(t)
	apply(t, dir,
		edit{path: "vendor/bin/phpspec", to: "#!/usr/bin/env php\n<?php\n"},
		edit{path: "vendor/composer/installed.json", from: `"packages": [`, to: `"packages": [{"name": "phpspec/phpspec", "version": "8.0.0", "install-path": "../phpspec/phpspec"},`})
	commit(t, dir)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct {
		command string
		ran     []string
	}{
		{"", []string{"phpunit --filter", "phpspec run"}},
		{"-- ./php vendor/bin/phpunit", []string{"phpunit --filter"}},
		{"-- ./php vendor/bin/phpspec run", []string{"phpspec run"}},
		{"-- ./php tests.php", []string{"tests.php"}},
	} {
		state := t.TempDir()
		for i, code := range []edit{{}, {path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100 + 0"}} {
			if i > 0 {
				apply(t, dir, code)
			}
			t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, plainRan()))
			t.Setenv("PART", os.Getenv("WHOLE"))
			if err := os.RemoveAll(os.Getenv(callsVariable)); err != nil {
				t.Fatal(err)
			}
			args := append([]string{"coverage", "check", "--state", state}, strings.Fields(c.command)...)
			if exit, _, told := run(dir, "", false, args...); exit > 1 {
				t.Fatalf("%s: exit %d: %s", c.command, exit, told)
			}
		}
		ran := regexp.MustCompile(`(?m)^(?:\S*[/\\])?((?:phpunit|phpspec|tests\.php).*)$`).FindAllStringSubmatch(read(t, os.Getenv(callsVariable)), -1)
		if len(ran) != len(c.ran) {
			t.Errorf("%s: ran %q", c.command, ran)
			continue
		}
		for i, line := range ran {
			if !strings.HasPrefix(line[1], c.ran[i]) {
				t.Errorf("%s: ran %q", c.command, line[1])
			}
		}
	}
}

// What the tests depend on besides the code that git has runs every one of them, and only once.
func TestCoverageCheckOfWhatGitDoesNotTell(t *testing.T) {
	dir := checkable(t)
	settings := filepath.Join(t.TempDir(), "php.ini")
	apply(t, dir,
		edit{path: "php", from: `"prepended":""`, to: `"prepended":"","settings":["` + filepath.ToSlash(settings) + `"]`},
		edit{path: ".gitignore", to: "/ran\n.env.*\n/phpunit.xml\n"},
		edit{path: "phpunit.xml.dist", to: read(t, filepath.Join(dir, "phpunit.xml"))},
		edit{path: "phpunit.xml", gone: true},
		edit{path: "vendor/composer/installed.json", from: `"packages": [`, to: `"packages": [{"name": "symfony/framework-bundle", "version": "7.4.0", "install-path": "../symfony/framework-bundle"},`})
	if err := os.WriteFile(settings, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	commit(t, dir)
	state := t.TempDir()
	left := filepath.Join(state, "work", "phpelt-coverage-1")
	t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, plainRan()))
	var args []string
	php := []string{"./php"}
	check := func() string {
		exit, _, told := run(dir, "", false, slices.Concat([]string{"coverage", "check", "--state", state}, args, []string{"--"}, php, []string{"vendor/bin/phpunit"})...)
		if exit != 0 {
			t.Fatalf("exit %d: %s", exit, told)
		}
		return told
	}
	for _, c := range []struct {
		name, why string
		change    func() error
	}{
		{"the first check", "no check", func() error { return nil }},
		{"a setting of PHP", "another way than at the last check: settings of PHP\n", func() error { args = []string{"--define", "memory_limit=1G"}; return nil }},
		{"another PHP of that name", "another way than at the last check: PHP, program\n", func() error {
			program, err := exec.LookPath(filepath.Join(dir, "php"))
			if err != nil {
				return err
			}
			return os.WriteFile(program, []byte(read(t, program)+"\n"), 0o700)
		}},
		{"other options of PHP", "another way than at the last check: command\n", func() error { php = append(php, "-d", "precision=9"); return nil }},
		{"an environment that turns up", ".env.testing changed", func() error { return os.WriteFile(filepath.Join(dir, ".env.testing"), []byte("A=1"), 0o600) }},
		{"an environment that changes", ".env.testing changed", func() error { return os.WriteFile(filepath.Join(dir, ".env.testing"), []byte("A=2"), 0o600) }},
		{"an environment that is gone", ".env.testing changed", func() error { return os.Remove(filepath.Join(dir, ".env.testing")) }},
		{"a phpunit.xml before the one of git", "phpunit.xml changed", func() error {
			return os.WriteFile(filepath.Join(dir, "phpunit.xml"), []byte(read(t, filepath.Join(dir, "phpunit.xml.dist"))), 0o600)
		}},
		{"an INI file", "php.ini changed", func() error { return os.WriteFile(settings, []byte("precision=3"), 0o600) }},
		{"the leftovers of a check that was killed", "", func() error { return os.MkdirAll(filepath.Join(left, "parts"), 0o700) }},
	} {
		if err := c.change(); err != nil {
			t.Fatal(err)
		}
		if told := check(); strings.Contains(told, "running every test") != (c.why != "") || !strings.Contains(told, c.why) {
			t.Errorf("%s: %s", c.name, told)
		}
		if ran := calls(t); (ran == "no PHP was started\n") != (c.why == "") {
			t.Errorf("%s: %s", c.name, ran)
		}
		if told := check(); !strings.Contains(told, "nothing changed") || calls(t) != "no PHP was started\n" {
			t.Errorf("%s, once more: %s", c.name, told)
		}
		if rest, err := os.ReadDir(filepath.Dir(left)); err != nil || len(rest) > 0 {
			t.Errorf("%s: left are %v, %v", c.name, rest, err)
		}
	}
	// It changes while the check gets ready to run some of the tests.
	apply(t, dir, edit{path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100 + 0"})
	t.Setenv("WHOLE", reportFor(t, dir, "src", plainTests, plainRan()))
	t.Setenv("BEFORE", "echo A=3 > '"+filepath.Join(dir, ".env.testing")+"'")
	if told := check(); !strings.Contains(told, "running 2 tests") || !strings.Contains(told, "running every test: .env.testing changed") {
		t.Error(told)
	}
	if ran := calls(t); strings.Contains(ran, "--filter") {
		t.Errorf("ran %s", ran)
	}
}
