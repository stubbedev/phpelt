package server_test

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/internal/fake"
	"github.com/stubbedev/phpelt/protocol"
)

const (
	cart = `<?php
namespace App;
final class Cart
{
    public function total(int $n): int
    {
        if ($n > 1) {
            return 2;
        }
        return 1;
    }

    public function none(): int
    {
        return 3;
    }
}
`
	page       = "<?php\nnamespace App;\nfinal class Page\n{\n    public function show(): int { return 1; }\n}\n"
	pageFile   = "src/Page.php"
	cartFile   = "src/Cart.php"
	cartTests  = "tests/CartTest.php"
	pageTests  = "tests/PageTest.php"
	reportFile = "coverage.json"
	// fakeRunner writes down what it is told to run, and fails when a file says so.
	fakeRunner = "printf \"%s\\n\" \"$*\" >> ran.txt\necho 'OK (1 test)'\n[ ! -e slow ] || { : > started; sleep 60; }\n[ ! -e broken ]\n"
)

// tested gives a project whose tests PHPUnit runs.
func tested(more map[string]string) map[string]string {
	files := map[string]string{
		pageFile:                         page,
		pageTests:                        "<?php\nnamespace T;\nfinal class PageTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testShow(): void { (new \\App\\Page())->show(); }\n}\n",
		"composer.json":                  `{"require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}}, "autoload-dev": {"psr-4": {"T\\": "tests/", "PHPUnit\\Framework\\": "stubs/"}}}`,
		"phpunit.xml":                    `<phpunit><testsuites><testsuite name="all"><directory>tests</directory></testsuite></testsuites><source><include><directory>src</directory></include></source></phpunit>`,
		"vendor/composer/installed.json": `{"packages": [{"name": "phpunit/phpunit", "version": "12.0.0", "install-path": "../phpunit/phpunit"}]}`,
		"stubs/TestCase.php":             "<?php\nnamespace PHPUnit\\Framework;\nabstract class TestCase {}\n",
		cartFile:                         cart,
		cartTests:                        "<?php\nnamespace T;\nfinal class CartTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testOne(): void { (new \\App\\Cart())->total(1); }\n    public function testTwo(): void { (new \\App\\Cart())->total(2); }\n    public function helper(): void {}\n}\n",
	}
	maps.Copy(files, more)
	return files
}

// report is of a cart: its first test ran what the second did not.
func (e *editor) report(src, lines string) string {
	return fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["src"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":["T\\CartTest::testOne","T\\CartTest::testTwo","T\\PageTest::testShow"],"files":{%q:{"sha256":"%x","lines":{%s},"functions":{"App\\Cart::total":{"span":null,"outcomes":[{"id":"o0","site":1,"kind":"IfTrue","line":7,"span":[7,13,7,19],"hits":[]},{"id":"o1","site":1,"kind":"IfFalse","line":7,"span":[7,13,7,19],"hits":[0,1]}],"loops":[]}}},%q:{"sha256":"%x","lines":{"5":[2]},"functions":{}}}}`,
		filepath.ToSlash(e.dir), cartFile, sha256.Sum256([]byte(src)), lines, pageFile, sha256.Sum256([]byte(page)))
}

const cartLines = `"7":[0,1],"8":[],"10":[0],"15":[]`

func (e *editor) install(program string) {
	e.t.Helper()
	fake.Program(e.t, filepath.Join(e.dir, "vendor/bin", program), fakeRunner)
}

// renew writes a report, of which the editor tells.
func (e *editor) renew(report string) {
	e.t.Helper()
	e.write(reportFile, report)
	e.touched(reportFile)
}

// hinted lists what is reported of the tests in a file, by the lines.
func (e *editor) hinted(name string) string {
	e.t.Helper()
	found := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id(name)}).(*protocol.RelatedFullDocumentDiagnosticReport)
	var out []string
	for _, d := range found.Items {
		if d.Severity == protocol.DiagnosticSeverityHint {
			out = append(out, fmt.Sprintf("%d:%d-%d %s", d.Range.Start.Line+1, d.Range.Start.Character+1, d.Range.End.Character+1, d.Message))
		}
	}
	return strings.Join(out, "\n") + "\n"
}

// lensed lists the lenses of a file but for those of references.
func (e *editor) lensed(name string) string {
	e.t.Helper()
	var out []string
	for _, l := range request(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: e.id(name)}) {
		if l.Command != nil {
			out = append(out, fmt.Sprintf("%d %s", l.Range.Start.Line+1, l.Command.Title))
		}
	}
	slices.Sort(out)
	return strings.Join(out, "\n") + "\n"
}

// push starts one that runs the first lens with a title.
func (e *editor) push(name, title string) (string, error) {
	e.t.Helper()
	for _, l := range request(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: e.id(name)}) {
		if l.Command != nil && l.Command.Title == title {
			found, err := try(e, protocol.ExecuteCommandRequest, protocol.ExecuteCommandParams{Command: l.Command.Command, Arguments: l.Command.Arguments})
			return string(found), err
		}
	}
	e.t.Fatalf("%s has no lens %q but %s", name, title, e.lensed(name))
	return "", nil
}

func (e *editor) awaits(what string, ask func() string, want string) {
	e.t.Helper()
	if got, ok := eventually(ask, want); !ok {
		e.t.Fatalf("%s: %s, want %s", what, got, want)
	}
}

const allOpen = "8:13-22 uncovered line\n7:13-19 unseen "

func TestCoverageOfAnOpenFile(t *testing.T) {
	e := edit(t, everything(), tested(nil))
	e.open(cartFile, cart)
	if got := e.hinted(cartFile); got != "\n" {
		t.Errorf("without a report: %s", got)
	}
	e.renew(e.report(cart, cartLines))
	hints := func() string { return e.hinted(cartFile) }
	e.awaits("a report that came while the file is open", hints, allOpen)
	whole := hints()
	if !strings.Contains(whole, "15:9-18 uncovered line\n") {
		t.Error(whole)
	}
	says := func(line uint32, want string) {
		t.Helper()
		h := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: e.id(cartFile), Position: protocol.Position{Line: line - 1}})
		got := ""
		if h != nil {
			got = h.Contents.(*protocol.MarkupContent).Value
		}
		if want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("hover on line %d: %q, want %q", line, got, want)
		}
	}
	says(7, "2 tests ran this line: `T\\CartTest::testOne`, `T\\CartTest::testTwo`.")
	says(8, "No test ran this line.")
	says(10, "1 test ran this line: `T\\CartTest::testOne`.")
	says(4, "")
	if got, want := e.lensed(cartFile), "13 no test runs it\n5 covered by 2 tests\n"; got != want {
		t.Errorf("lenses %s, want %s", got, want)
	}

	e.replace(cartFile, "namespace App;\n", "namespace App;\n\n// more\n")
	if got, want := hints(), strings.NewReplacer("7:13", "9:13", "8:13", "10:13", "15:9", "17:9").Replace(whole); got != want {
		t.Errorf("moved: %s, want %s", got, want)
	}
	says(12, "1 test ran this line")

	e.replace(cartFile, "$n > 1", "$n > 5")
	if got := hints(); strings.Contains(got, "unseen") || !strings.Contains(got, "10:13-22 uncovered line") {
		t.Errorf("a changed line: %s", got)
	}
	says(9, "")
	if got, want := e.lensed(cartFile), "15 no test runs it\n7 changed since the report, when 2 tests ran it\n"; got != want {
		t.Errorf("lenses %s, want %s", got, want)
	}

	e.replace(cartFile, "$n > 5", "$n > 1")
	e.replace(cartFile, "namespace App;\n\n// more\n", "namespace App;\n")
	if got := hints(); got != whole {
		t.Errorf("as it was: %s, want %s", got, whole)
	}

	e.configure(`{"coverage": {"diagnostics": false}}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	e.awaits("without diagnostics", hints, "\n")
	for until := 0; hints() != "\n" && until < 1000; until++ {
	}
	if got := hints(); got != "\n" {
		t.Errorf("turned off: %s", got)
	}
	says(8, "No test ran this line.")
}

func TestCoverageOfAnotherVersion(t *testing.T) {
	files := tested(nil)
	files[cartFile] = strings.Replace(cart, "return 3", "return 4", 1)
	e := edit(t, everything(), files)
	e.renew(e.report(cart, cartLines))
	e.open(cartFile, files[cartFile])
	e.awaits("a report of an older version", func() string { return e.lensed(cartFile) }, "1 the report of the tests is of another version of this file\n")
	if got := e.hinted(cartFile); got != "\n" {
		t.Error(got)
	}
}

func TestCoverageOfUnsavedChanges(t *testing.T) {
	e := edit(t, everything(), tested(nil))
	e.renew(e.report(cart, cartLines))
	e.open(cartFile, strings.Replace(cart, "return 3", "return 4", 1))
	e.awaits("the version on disk", func() string { return e.hinted(cartFile) }, "8:13-22 uncovered line")
	if got := e.lensed(cartFile); !strings.Contains(got, "13 changed since the report\n") {
		t.Error(got)
	}
}

func TestReportsThatChange(t *testing.T) {
	e := edit(t, everything(), tested(nil))
	e.renew(e.report(cart, cartLines))
	e.open(cartFile, cart)
	hints := func() string { return e.hinted(cartFile) }
	e.awaits("the first report", hints, "15:9-18 uncovered line")
	whole := hints()

	whole2 := e.report(cart, cartLines)
	e.write(reportFile, whole2[:len(whole2)/2])
	e.touched(reportFile)
	warned := func(p protocol.ShowMessageParams) bool {
		return strings.Contains(p.Message, "the report of the coverage cannot be read")
	}
	if p := until(e, protocol.ShowMessageNotification, warned); !strings.Contains(p.Message, "The one before it is still shown.") {
		t.Error(p.Message)
	}
	if got := hints(); got != whole {
		t.Errorf("a broken report: %s, want %s", got, whole)
	}
	e.touched(reportFile)

	e.replace(cartFile, "return 3;", "return 33;")
	e.write(cartFile, e.texts[cartFile].Src)
	say(e, protocol.DidSaveTextDocumentNotification, protocol.DidSaveTextDocumentParams{TextDocument: e.id(cartFile)})
	of := e.texts[cartFile].Src
	e.replace(cartFile, "return 33;", "return 34;")
	e.write(cartFile, e.texts[cartFile].Src)
	// An answer tells that the server has heard of the text, which a run of the tests takes longer than.
	hints()
	e.renew(e.report(of, `"7":[0,1],"8":[1],"10":[0],"15":[]`))
	e.awaits("a report of a text that was saved", func() string {
		return strconv.FormatBool(strings.Contains(e.lensed(cartFile), "13 changed since the report\n") && !strings.Contains(hints(), "uncovered"))
	}, "true")
	e.lock.Lock()
	said := 0
	for _, raw := range e.heard[protocol.ShowMessageNotification.Method()] {
		if strings.Contains(string(raw), "cannot be read") {
			said++
		}
	}
	reading := len(e.heard[protocol.WorkDoneProgressCreateRequest.Method()])
	e.lock.Unlock()
	if said != 1 || reading != 1 {
		t.Errorf("a broken report was told %d times, and the project read %d times", said, reading)
	}

	if err := os.Remove(filepath.Join(e.dir, reportFile)); err != nil {
		t.Fatal(err)
	}
	e.touched(reportFile)
	e.awaits("no report", func() string { return "=" + e.lensed(cartFile) }, "=\n")
}

// marked is a client that shows the coverage in the margin, and asks for no reports.
func marked() protocol.ClientCapabilities {
	can := everything()
	can.TextDocument.Diagnostic = nil
	can.Experimental = protocol.LSPAny(`{"phpeltCoverage": true}`)
	return can
}

func TestMarksOfTheCoverage(t *testing.T) {
	e := edit(t, marked(), tested(nil))
	e.renew(e.report(cart, cartLines))
	e.open(cartFile, cart)
	marks := func(version int32, want string) {
		t.Helper()
		until(e, protocol.CoverageNotification, func(p protocol.CoverageParams) bool {
			raw, err := json.Marshal(p.Lines)
			return err == nil && p.URI == e.uri(cartFile) && p.Version == version && string(raw) == want
		})
	}
	marks(1, `[{"first":6,"last":6,"state":"partly"},{"first":7,"last":7,"state":"unrun"},{"first":9,"last":9,"state":"ran"},{"first":14,"last":14,"state":"unrun"}]`)
	until(e, protocol.PublishDiagnosticsNotification, func(p protocol.PublishDiagnosticsParams) bool {
		return strings.Contains(codes(p.Diagnostics), "uncovered line")
	})
	e.replace(cartFile, "        return 1;", "        $a = 1;\n        return 1;")
	marks(2, `[{"first":6,"last":6,"state":"partly"},{"first":7,"last":7,"state":"unrun"},{"first":10,"last":10,"state":"ran"},{"first":15,"last":15,"state":"unrun"}]`)
	e.configure(`{"coverage": {"report": ""}}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	marks(2, `[]`)
}

func TestRunningTestsFromLenses(t *testing.T) {
	e := edit(t, everything(), tested(nil))
	e.renew(e.report(cart, cartLines))
	e.open(cartFile, cart)
	e.open(cartTests, e.read(cartTests))
	if got, want := e.lensed(cartTests), "3 Run the tests\n5 Run the test\n6 Run the test\n"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if _, err := e.push(cartTests, "Run the test"); err == nil || !strings.Contains(err.Error(), "phpunit is not installed") {
		t.Error(err)
	}
	e.install("phpunit")
	ran := func(title, file, want string) {
		t.Helper()
		_ = os.Remove(filepath.Join(e.dir, "ran.txt"))
		if _, err := e.push(file, title); err != nil {
			t.Fatalf("%s: %v", title, err)
		}
		if got := e.read("ran.txt"); !strings.Contains(got, want) {
			t.Errorf("%s ran %s, want %s", title, got, want)
		}
	}
	ran("Run the test", cartTests, "testOne")
	ran("Run the tests", cartTests, "CartTest")
	e.awaits("the lens of a function", func() string { return e.lensed(cartFile) }, "covered by 2 tests")
	ran("covered by 2 tests", cartFile, "testOne")
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Message == "The tests passed: OK (1 test)" })
	e.write("broken", "")
	ran("Run the test", cartTests, "testOne")
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Message == "The tests failed: OK (1 test)" })
}

func TestCancellingARunOfTests(t *testing.T) {
	e := edit(t, everything(), tested(map[string]string{"slow": ""}))
	e.install("phpunit")
	e.open(cartTests, e.read(cartTests))
	ended := make(chan error, 1)
	go func() {
		_, err := e.push(cartTests, "Run the test")
		ended <- err
	}()
	e.awaits("the run", func() string {
		_, err := os.Stat(filepath.Join(e.dir, "started"))
		return fmt.Sprint(err)
	}, "<nil>")
	begun := until(e, protocol.ProgressNotification, func(p protocol.ProgressParams) bool { return strings.Contains(string(p.Value), "Running the test") })
	say(e, protocol.WorkDoneProgressCancelNotification, protocol.WorkDoneProgressCancelParams{Token: begun.Token})
	if err := <-ended; err == nil || !strings.Contains(err.Error(), "cancel") {
		t.Error(err)
	}
}

func (e *editor) commit() {
	e.t.Helper()
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "--all"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "--quiet", "--message", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", e.dir}, args...)...).CombinedOutput(); err != nil {
			e.t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
}

func TestRunningWhatAChangeReaches(t *testing.T) {
	const late = "late/LateTest.php"
	e := edit(t, everything(), tested(map[string]string{
		"composer.json": `{"require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}}, "autoload-dev": {"psr-4": {"T\\": ["tests/", "late/"], "PHPUnit\\Framework\\": "stubs/"}}}`,
		late:            "<?php\nnamespace T;\nfinal class LateTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testLong(): void {}\n}\n",
	}))
	e.install("phpunit")
	e.write(".gitignore", reportFile+"\nran.txt\n")
	e.commit()
	run := func(want string, without ...string) {
		t.Helper()
		_ = os.Remove(filepath.Join(e.dir, "ran.txt"))
		out, err := execute(e, "phpelt.runImpacted", map[string]any{"uri": e.uri(cartFile)})
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if raw, err := os.ReadFile(filepath.Join(e.dir, "ran.txt")); err == nil {
			got = string(raw)
		}
		if !strings.Contains(got, want) || !strings.Contains(out, `"passed":true`) {
			t.Errorf("ran %q, want %q: %s", got, want, out)
		}
		for _, text := range without {
			if strings.Contains(got, text) {
				t.Errorf("ran %q with %s", got, text)
			}
		}
	}
	e.open(cartFile, cart)
	run("\n", "Test")
	e.renew(e.report(cart, cartLines))
	e.awaits("the report", func() string { return e.lensed(cartFile) }, "covered by 2 tests")
	run("")
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Message == "Nothing that changed reaches a test." })
	e.write(late, strings.Replace(e.read(late), "{}", "{ $this->fail(); }", 1))
	run("")
	const outside = "\nNote: the tests of " + late + " do not run, as no suite has them"
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool {
		return p.Message == "No test runs for what changed."+outside
	})
	e.write(cartFile, strings.Replace(cart, "return 1", "return 5", 1))
	run("CartTest", "PageTest")
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return strings.Contains(p.Message, "OK (1 test)"+outside) })
}
