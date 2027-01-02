package cli_test

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// ranLines are the lines of a file with the tests that ran them, as positions in the table of tests.
type ranLines map[string]map[int][]int

// reportFor writes a report of what is measured of a project.
func reportFor(t *testing.T, dir, collect, subjects string, ran ranLines) string {
	t.Helper()
	var files []string
	for _, path := range slices.Sorted(maps.Keys(ran)) {
		var lines []string
		for _, line := range slices.Sorted(maps.Keys(ran[path])) {
			lines = append(lines, fmt.Sprintf(`"%d":[%s]`, line, strings.Trim(strings.ReplaceAll(fmt.Sprint(ran[path][line]), " ", ","), "[]")))
		}
		files = append(files, fmt.Sprintf(`%q:{"sha256":"%x","lines":{%s},"functions":{}}`, path, sha256.Sum256([]byte(read(t, filepath.Join(dir, path)))), strings.Join(lines, ",")))
	}
	report := fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["%[2]s/%[1]s"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%[2]q},"tests":[%[3]s],"files":{%[4]s}}`, collect, filepath.ToSlash(dir), subjects, strings.Join(files, ","))
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte(report+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const plainTests = `"Shop\\Tests\\CartTest::testAddsVat#one","Shop\\Tests\\CartTest::testAddsVat#two","Shop\\Tests\\CartTest::testStartsEmpty","Shop\\Tests\\FreeTest::testIsNothing","Shop\\Tests\\PrinterTest::testReceipt"`

func plainRan() ranLines {
	return ranLines{
		"src/helpers.php": {7: {0, 1}},
		"src/Vat.php":     {11: {0, 1, 4}},
		"src/Free.php":    {9: {3}},
		"src/Rate.php":    {},
		"src/Cart.php":    {12: {0, 1, 2, 4}, 16: {0, 1}, 17: {0, 1}, 21: {0, 1, 4}, 23: {0, 1, 4}, 28: {2}},
		"src/Printer.php": {9: {4}, 14: nil, 19: nil},
	}
}

func TestCoverageImpact(t *testing.T) {
	const class = "<?php\n\nnamespace Shop;\n\nfinal class Fresh\n{\n    public function one(): int\n    {\n        return 1;\n    }\n}\n"
	const test = "<?php\n\nnamespace Shop\\Tests;\n\nuse PHPUnit\\Framework\\TestCase;\n\nfinal class FreshTest extends TestCase\n{\n    public function testOne(): void\n    {\n        self::assertSame(1, (new \\Shop\\Fresh())->one());\n    }\n}\n"
	helper := edit{path: "tests/Prices.php", to: "<?php\n\nnamespace Shop\\Tests;\n\nfinal class Prices\n{\n    public static function all(): array\n    {\n        return [[1.0, 125]];\n    }\n}\n"}
	provided := edit{path: "tests/CartTest.php", from: "#[DataProvider('prices')]", to: "#[\\PHPUnit\\Framework\\Attributes\\DataProviderExternal(Prices::class, 'all')]"}
	for _, c := range []struct {
		name          string
		before, edits []edit
		args          []string
		exit          int
	}{
		{"body", nil, []edit{{path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100) + (0"}}, nil, 0},
		{"body-nobody", nil, []edit{{path: "src/Free.php", from: "return 0;", to: "return 1 - 1;"}}, nil, 0},
		{"comment", nil, []edit{{path: "src/Vat.php", from: "    public const", to: "    // of the price\n    public const"}}, nil, 0},
		{"constant", nil, []edit{{path: "src/Vat.php", from: "= 25", to: "= 26"}}, nil, 1},
		{"signature", nil, []edit{{path: "src/Cart.php", from: "isEmpty(): bool", to: "isEmpty(bool $all = false): bool"}}, nil, 1},
		{"added", nil, []edit{{path: "src/Free.php", from: "final class Free implements Rate\n{\n", to: "final class Free implements Rate\n{\n    public function __get(string $name): int\n    {\n        return 1;\n    }\n\n"}}, nil, 1},
		{"strict", nil, []edit{{path: "src/Cart.php", from: "<?php\n", to: "<?php\n\ndeclare(strict_types=1);\n"}}, nil, 1},
		{"deleted", nil, []edit{{path: "src/Free.php", gone: true}}, nil, 0},
		{"renamed", nil, []edit{{path: "src/Printer.php", gone: true}, {path: "src/Prints.php", to: strings.ReplaceAll(strings.Replace(string(must(os.ReadFile("testdata/plain/src/Printer.php"))), "class Printer", "class Prints", 1), "Printer", "Prints")}}, nil, 1},
		{"moved", nil, []edit{{path: "src/Free.php", gone: true}, {path: "src/Rates.php", to: string(must(os.ReadFile("testdata/plain/src/Free.php")))}}, nil, 0},
		{"interface", nil, []edit{{path: "src/Rate.php", from: "of(int $cents)", to: "of(int $cents = 0)"}}, nil, 1},
		{"new", nil, []edit{{path: "src/Fresh.php", to: class}, {path: "tests/FreshTest.php", to: test}}, nil, 0},
		{"new-code", nil, []edit{{path: "src/run.php", to: "<?php\n\necho 1;\n"}}, nil, 1},
		{"test", nil, []edit{{path: "tests/FreeTest.php", from: "assertSame(0", to: "assertEquals(0"}}, nil, 0},
		{"test-gone", nil, []edit{{path: "tests/FreeTest.php", gone: true}}, nil, 0},
		{"provider", nil, []edit{{path: "tests/CartTest.php", from: "[2.0, 250]", to: "[4.0, 500]"}}, nil, 0},
		{"provider-elsewhere", []edit{helper, provided}, []edit{{path: "tests/Prices.php", from: "[1.0, 125]", to: "[3.0, 375]"}}, nil, 0},
		{"set-up", nil, []edit{{path: "tests/ShopTestCase.php", from: "new Vat()", to: "new \\Shop\\Free()"}}, nil, 0},
		{"readme", nil, []edit{{path: "README.md", to: "Two.\n"}}, nil, 1},
		{"ignored", nil, []edit{{path: "README.md", to: "Two.\n"}}, []string{"--ignore", "README.md"}, 0},
		{"composer", nil, []edit{{path: "composer.json", from: "^8.4", to: "^8.5"}}, nil, 1},
		{"env", nil, []edit{{path: ".env.testing", to: "A=1\n"}}, nil, 1},
		{"runner", nil, []edit{{path: "phpunit.xml", from: "name=\"all\"", to: "name=\"tests\""}}, nil, 1},
		{"unloaded", []edit{{path: "src/Fresh.php", to: class}}, []edit{{path: "src/Fresh.php", from: "return 1", to: "return 2"}}, nil, 0},
		{
			"unmeasured",
			[]edit{{path: "tests/Helper.php", to: strings.NewReplacer("Shop;", "Shop\\Tests;", "Fresh", "Helper").Replace(class)}},
			[]edit{{path: "tests/Helper.php", from: "return 1", to: "return 2"}},
			nil, 1,
		},
		{"whole-files", nil, []edit{{path: "src/Cart.php", from: "return $this->items === [];", to: "return !$this->items;"}}, []string{"--whole-files"}, 0},
		{"nothing", nil, nil, nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := repository(t, "plain")
			apply(t, dir, c.before...)
			if len(c.before) > 0 {
				commit(t, dir)
			}
			path := reportFor(t, dir, "src", plainTests, plainRan())
			apply(t, dir, c.edits...)
			args := append([]string{"coverage", "impact", "--report", path}, c.args...)
			exit, out, told := run(dir, "", false, args...)
			if exit != c.exit || told != "" {
				t.Errorf("exit %d: %s%s", exit, told, out)
			}
			golden(t, "impact-"+c.name, out)
		})
	}
}

// The extension never says where a function is, so what of it ran is told by the lines of its outcomes and loops.
func TestCoverageImpactCountsOutcomes(t *testing.T) {
	dir := repository(t, "plain")
	path := reportFor(t, dir, "src", plainTests, plainRan())
	const functions = `"functions":{"Shop\\Cart::isEmpty":{"span":null,"outcomes":[` +
		`{"id":"o0","site":0,"kind":"IfTrue","line":28,"span":null,"hits":[4]},{"id":"o1","site":0,"kind":"IfFalse","line":28,"span":null,"hits":[]}],"loops":[]},` +
		`"Shop\\Cart::total":{"span":null,"outcomes":[{"id":"o0","site":0,"kind":"IfTrue","line":21,"span":null,"hits":[0]}],"loops":[]}}`
	before, cart, _ := strings.Cut(read(t, path), `"src/Cart.php":`)
	if err := os.WriteFile(path, []byte(before+`"src/Cart.php":`+strings.Replace(cart, `"functions":{}`, functions, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	apply(t, dir, edit{path: "src/Cart.php", from: "return $this->items === [];", to: "return !$this->items;"})
	exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path)
	if exit != 0 || told != "" {
		t.Errorf("exit %d: %s%s", exit, told, out)
	}
	golden(t, "impact-outcomes", out)
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// The cases are those of opcov: what a bucket ran selects its class, or every test.
func TestCoverageImpactOfWhatRanOutsideOfTests(t *testing.T) {
	for _, c := range []struct {
		bucket, want string
		exit         int
	}{
		{`{"bucket":"class_setup","class":"T\\C"}`, "T\\C\n", 0},
		{`{"bucket":"providers","class":"T\\C"}`, "T\\C\n", 0},
		{`{"bucket":"bootstrap"}`, "ran before the first test", 1},
		{`{"bucket":"between_tests"}`, "ran between tests", 1},
	} {
		dir := repository(t, "plain")
		path := reportFor(t, dir, "src", plainTests+","+c.bucket, ranLines{"src/Free.php": {9: {5}}})
		apply(t, dir, edit{path: "src/Free.php", from: "return 0;", to: "return 1;"})
		if exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path); exit != c.exit || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d: %s%s", c.bucket, exit, told, out)
		}
	}
}

// matches has PHP itself, where there is one, match names by a filter.
func matches(t *testing.T, filter string, names map[string]string) {
	t.Helper()
	php, err := exec.LookPath("php")
	if err != nil {
		return
	}
	for name, want := range names {
		got, err := exec.Command(php, "-n", "-r", "echo preg_match($argv[1], $argv[2]);", "--", filter, name).CombinedOutput()
		if err != nil || string(got) != want {
			t.Errorf("%s: %s %v", name, got, err)
		}
	}
}

// Pest matches a filter by the description of a test, and names the test by its method in a report.
func TestCoverageImpactFilterForPest(t *testing.T) {
	dir := repository(t, "plain")
	apply(t, dir, edit{path: "tests/RateTest.php", to: `<?php
describe('a rate / tax', function () {
    it('is 25/100 of it (|$)', function () {
        expect((new Shop\Vat())->of(400))->toBe(100);
    });
});
`}, edit{path: "tests/NothingTest.php", to: `<?php
it('costs nothing', fn () => expect((new Shop\Free())->of(400))->toBe(0));
`})
	commit(t, dir)
	const rate, nothing = `P\Tests\RateTest::__pest_evaluable__a_rate___tax__→_it_is_25_100_of_it_____`, `P\Tests\NothingTest::__pest_evaluable_it_costs_nothing`
	path := reportFor(t, dir, "src", fmt.Sprintf("%q,%q,", nothing, rate)+plainTests, ranLines{
		"src/Cart.php": {23: {2, 3, 6}, 28: {4}}, "src/Free.php": {9: {0, 5}}, "src/Printer.php": {9: {6}}, "src/Vat.php": {11: {1, 2, 3, 6}}, "src/helpers.php": {7: {2, 3}},
	})
	apply(t, dir, edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 1 * self::PERCENT"})
	exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path, "--format", "filter")
	if exit != 1 || out != "" || !strings.Contains(told, "RateTest") && !strings.Contains(told, "NothingTest") {
		t.Errorf("without Pest: exit %d: %s%s", exit, told, out)
	}
	apply(t, dir, edit{path: "src/Vat.php", from: "* 1 * self::PERCENT", to: "* self::PERCENT"},
		edit{path: "vendor/composer/installed.json", from: `"packages": [`, to: `"packages": [{"name": "pestphp/pest", "version": "4.0.0", "install-path": "../pestphp/pest"},`})
	commit(t, dir)
	apply(t, dir, edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 1 * self::PERCENT"})
	if exit, out, told = run(dir, "", false, "coverage", "impact", "--report", path, "--format", "filter"); exit != 0 {
		t.Fatalf("exit %d: %s", exit, told)
	}
	matches(t, strings.TrimSuffix(out, "\n"), map[string]string{
		"Tests\\RateTest::`a rate / tax` → it is 25/100 of it (|$)": "1", `Tests\NothingTest::it costs nothing`: "0", rate: "0",
	})
	if want := "Tests\\\\RateTest::(?:`a rate \\/ tax` → it is 25\\/100 of it \\(\\|\\$\\))(?: |$)"; !strings.Contains(out, want) {
		t.Errorf("no %s in %s", want, out)
	}
}

func TestCoverageImpactFilter(t *testing.T) {
	dir := repository(t, "plain")
	path := reportFor(t, dir, "src", plainTests, plainRan())
	filter := func(want int) (string, string) {
		t.Helper()
		exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path, "--format", "filter")
		if exit != want {
			t.Fatalf("exit %d: %s%s", exit, told, out)
		}
		return strings.TrimSuffix(out, "\n"), told
	}
	if out, _ := filter(0); out != "" {
		t.Errorf("a filter for no change: %s", out)
	}
	apply(t, dir, edit{path: "src/Vat.php", from: "* self::PERCENT", to: "* 1 * self::PERCENT"}, edit{path: "tests/FreeTest.php", from: "of(100)", to: "of(200)"})
	out, _ := filter(0)
	if want := `/^(?:Shop\\Tests\\CartTest::(?:testAddsVat)(?: |$)|Shop\\Tests\\FreeTest::|Shop\\Tests\\PrinterTest::(?:testReceipt)(?: |$))/i`; out != want {
		t.Errorf("got %s and not %s", out, want)
	}
	matches(t, out, map[string]string{
		`Shop\Tests\CartTest::testAddsVat with data set "one"`: "1", `Shop\Tests\CartTest::testStartsEmpty`: "0",
		`Shop\Tests\CartTest::testAddsVatTwice`: "0", `Shop\Tests\FreeTest::testIsNothing`: "1", `Other\Shop\Tests\FreeTest::testIsNothing`: "0",
	})
	apply(t, dir, edit{path: "src/Vat.php", from: "= 25", to: "= 26"})
	if out, told := filter(1); out != "" || !strings.Contains(told, "run every test") || !strings.Contains(told, "src/Vat.php: ") {
		t.Errorf("%s%s", out, told)
	}
}

// The commands of other runners than PHPUnit are those of phpkit, so what matters here is that each test goes to the
// one that runs it.
func TestCoverageImpactCommands(t *testing.T) {
	const spec = "<?php\n\nnamespace spec\\Shop;\n\nclass %sSpec extends \\PhpSpec\\ObjectBehavior\n{\n%s    function it_is_empty(): void\n    {\n    }\n}\n"
	body := edit{path: "src/Vat.php", from: "PERCENT, 100", to: "PERCENT, 100) + (0"}
	for _, c := range []struct {
		name          string
		packages      string
		before, edits []edit
		exit          int
	}{
		{"none", "", nil, nil, 0},
		{"some", "", nil, []edit{body, {path: "tests/FreeTest.php", from: "assertSame(0", to: "assertEquals(0"}}, 0},
		{"every", "", nil, []edit{{path: "src/Vat.php", from: "= 25", to: "= 26"}}, 1},
		{"every-by-pest", "pestphp/pest 4.0.0", nil, []edit{{path: "src/Vat.php", from: "= 25", to: "= 26"}}, 1},
		{"runners", "phpspec/phpspec 8.0.0,behat/behat 3.23.0", []edit{
			{path: "tests/ObjectBehavior.php", to: "<?php\n\nnamespace PhpSpec;\n\nabstract class ObjectBehavior\n{\n}\n"},
			{path: "spec/CartSpec.php", to: fmt.Sprintf(spec, "Cart", "")},
			{path: "spec/VatSpec.php", to: fmt.Sprintf(spec, "Vat", "    use Given;\n\n")},
			{path: "composer.json", from: `"tests/"`, to: `"tests/", "spec\\Shop\\": "spec/"`},
			{path: "features/it's one.feature", to: "Feature: a\n  Scenario: b\n    Given c\n"},
		}, []edit{body}, 0},
		{"blind", "phpspec/phpspec 8.0.0", []edit{{path: "spec/CartSpec.php", to: fmt.Sprintf(spec, "Cart", "")}}, []edit{body}, 0},
		{"every-blind", "phpspec/phpspec 8.0.0", nil, []edit{{path: "src/Vat.php", from: "= 25", to: "= 26"}}, 1},
		{"no-suite", "", []edit{{path: "slow/SlowTest.php", to: strings.ReplaceAll(string(must(os.ReadFile("testdata/plain/tests/FreeTest.php"))), "FreeTest", "SlowTest")}, {path: "composer.json", from: `"tests/"`, to: `["tests/", "slow/"]`}}, []edit{body}, 0},
		{"cache", "", nil, []edit{{path: ".phpunit.result.cache", to: "{}"}}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := repository(t, "plain")
			apply(t, dir, c.before...)
			for more := range strings.SplitSeq(c.packages, ",") {
				if name, version, is := strings.Cut(more, " "); is {
					apply(t, dir, edit{path: "vendor/composer/installed.json", from: `"packages": [`, to: fmt.Sprintf(`"packages": [{"name": %q, "version": %q, "install-path": "../%s"}, `, name, version, name)})
				}
			}
			if c.before != nil || c.packages != "" {
				commit(t, dir)
			}
			path := reportFor(t, dir, "src", plainTests, plainRan())
			apply(t, dir, c.edits...)
			for _, format := range []string{"commands", "json"} {
				exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path, "--format", format)
				if exit != c.exit {
					t.Errorf("exit %d: %s%s", exit, told, out)
				}
				golden(t, "commands-"+c.name+"."+format, out+told)
			}
		})
	}
}

func TestCoverageImpactOfAnotherBaseline(t *testing.T) {
	dir := repository(t, "plain")
	path := reportFor(t, dir, "src", plainTests, plainRan())
	apply(t, dir, edit{path: "src/Vat.php", from: "= 25", to: "= 26"})
	commit(t, dir)
	exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path)
	if exit != 2 || out != "" || !strings.Contains(unplaced(told, dir, "DIR"), "DIR/src/Vat.php has another text") {
		t.Errorf("exit %d: %s%s", exit, told, out)
	}
	if exit, _, told := run(dir, "", false, "coverage", "impact", "--report", path, "--base", "HEAD~1"); exit != 1 || told != "" {
		t.Errorf("exit %d: %s", exit, told)
	}
}

func TestCoverageImpactSelectsWhatATestNeeds(t *testing.T) {
	dir := repository(t, "plain")
	const added = "\n    #[\\PHPUnit\\Framework\\Attributes\\Depends('testIsNothing')]\n    public function testLater(): void\n    {\n        self::assertTrue(true);\n    }\n}\n"
	apply(t, dir, edit{path: "tests/FreeTest.php", from: "\n    }\n}\n", to: "\n    }\n" + added})
	commit(t, dir)
	ran := plainRan()
	ran["src/helpers.php"] = map[int][]int{7: {4}}
	path := reportFor(t, dir, "src", strings.Replace(plainTests, `,"Shop\\Tests\\Printer`, `,"Shop\\Tests\\FreeTest::testLater","Shop\\Tests\\Printer`, 1), ran)
	apply(t, dir, edit{path: "src/helpers.php", from: "* 100", to: "* 10 * 10"})
	exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path)
	if exit != 0 || !strings.Contains(out, "FreeTest::testLater\n") || !strings.Contains(out, "FreeTest::testIsNothing\n") {
		t.Errorf("exit %d: %s%s", exit, told, out)
	}
}

func TestCoverageImpactOfAReportFromAnotherMachine(t *testing.T) {
	dir := repository(t, "plain")
	path := reportFor(t, dir, "src", plainTests, plainRan())
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(read(t, path), filepath.ToSlash(dir), "/builds/shop")), 0o600); err != nil {
		t.Fatal(err)
	}
	apply(t, dir, edit{path: "src/Fresh.php", to: "<?php\n\nnamespace Shop\\Tests;\n\nfinal class Fresh\n{\n    public function one(): int\n    {\n        return 1;\n    }\n}\n"})
	commit(t, dir)
	apply(t, dir, edit{path: "src/Fresh.php", from: "return 1;", to: "return 2;"}, edit{path: "src/Free.php", from: "return 0;", to: "return 1;"})
	if exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path); exit != 0 || !strings.Contains(out, "no test ran it") || !strings.Contains(out, "\n  Shop\\Tests\\FreeTest::testIsNothing\n") {
		t.Errorf("exit %d: %s%s", exit, told, out)
	}
}

func TestCoverageImpactWithoutAReport(t *testing.T) {
	dir := repository(t, "plain")
	apply(t, dir, edit{path: "src/Free.php", from: "return 0;", to: "return 1;"})
	for name, args := range map[string][]string{"impact-without-report": {"--depth", "0"}, "impact-without-report-nearby": nil} {
		exit, out, told := run(dir, "", false, append([]string{"coverage", "impact"}, args...)...)
		if exit != 1 || told != "" {
			t.Fatalf("exit code %d: %s", exit, told)
		}
		golden(t, name, out)
	}
	if exit, out, _ := run(dir, "", false, "coverage", "impact", "--ignore", "src"); exit != 0 || strings.Contains(out, "every") {
		t.Errorf("exit %d: %s", exit, out)
	}
}

// framed gives a project of a framework with PHPUnit, and a test for each class that is to be measured.
func framed(t *testing.T, name string) string {
	t.Helper()
	dir := repository(t, name)
	if err := os.CopyFS(filepath.Join(dir, "vendor/phpunit"), os.DirFS("testdata/plain/vendor/phpunit")); err != nil {
		t.Fatal(err)
	}
	const composer, begins = "vendor/composer/", "return array(\n"
	apply(t, dir, edit{path: composer + "installed.json", from: `"packages": [`, to: `"packages": [{"name": "phpunit/phpunit", "install-path": "../phpunit/phpunit"}, {"name": "twig/twig", "install-path": "../twig/twig"}, {"name": "symfony/twig-bundle", "install-path": "../symfony/twig-bundle"}, `})
	generated, err := filepath.Glob("testdata/plain/" + composer + "autoload_*.php")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range generated {
		name := composer + filepath.Base(path)
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			apply(t, dir, edit{path: name, to: read(t, path)})
		} else if filepath.Base(path) == "autoload_classmap.php" {
			_, classes, _ := strings.Cut(read(t, path), begins)
			apply(t, dir, edit{path: name, from: begins, to: begins + strings.TrimSuffix(classes, ");\n")})
		}
	}
	return dir
}

func TestCoverageImpactInFrameworks(t *testing.T) {
	const (
		tests = "<?php\n\nnamespace Tests;\n\nfinal class PageTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testShows(): void\n    {\n        (new \\App\\Page())->show();\n    }\n}\n"
		other = "<?php\n\nnamespace Tests;\n\nfinal class OtherTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testOther(): void\n    {\n        (new \\App\\Other())->works();\n    }\n}\n"
		alone = "<?php\n\nnamespace App;\n\nfinal class Other\n{\n    public function works(): int\n    {\n        return 1;\n    }\n}\n"
		names = `"Tests\\OtherTest::testOther","Tests\\PageTest::testShows"`
	)
	const laravelPage = "<?php\n\nnamespace App;\n\nfinal class Page\n{\n    public function show(): mixed\n    {\n        return view('post');\n    }\n}\n"
	const symfonyPage = "<?php\n\nnamespace App;\n\nfinal class Page extends \\Symfony\\Bundle\\FrameworkBundle\\Controller\\AbstractController\n{\n    public function show(): mixed\n    {\n        return $this->render('post.html.twig');\n    }\n}\n"
	const command = "<?php\n\nnamespace App\\Command;\n\nuse Symfony\\Component\\Console\\Attribute\\AsCommand;\n\n#[AsCommand(name: 'app:fresh')]\nfinal class Fresh\n{\n    public function __invoke(): int\n    {\n        return 0;\n    }\n}\n"
	for _, c := range []struct {
		project, app, page, view string
		name                     string
		edit                     edit
		every                    bool
	}{
		{"laravel", "app", laravelPage, "resources/views/post.blade.php", "body", edit{path: "app/Page.php", from: "view('post')", to: "view('post', [])"}, false},
		{"laravel", "app", laravelPage, "resources/views/post.blade.php", "view", edit{path: "resources/views/post.blade.php", to: "<p>two</p>\n"}, false},
		{"laravel", "app", laravelPage, "resources/views/post.blade.php", "configuration", edit{path: "config/app.php", from: "return [", to: "return ['two' => 2,"}, true},
		{"laravel", "app", laravelPage, "resources/views/post.blade.php", "migration", edit{path: "database/migrations/2026_01_01_000000_two.php", to: "<?php\n\nreturn new class extends \\Illuminate\\Database\\Migrations\\Migration {\n    public function up(): void\n    {\n    }\n};\n"}, true},
		{"laravel", "app", laravelPage, "resources/views/post.blade.php", "view that nothing shows", edit{path: "resources/views/errors/404.blade.php", to: "<p>gone</p>\n"}, true},
		{"symfony", "src", symfonyPage, "templates/post.html.twig", "body", edit{path: "src/Page.php", from: "'post.html.twig'", to: "'post.html.twig', []"}, false},
		{"symfony", "src", symfonyPage, "templates/post.html.twig", "template", edit{path: "templates/post.html.twig", to: "<p>two</p>\n"}, false},
		{"symfony", "src", symfonyPage, "templates/post.html.twig", "services", edit{path: "config/services.yaml", from: "services:", to: "# two\nservices:"}, true},
		{"symfony", "src", symfonyPage, "templates/post.html.twig", "command", edit{path: "src/Command/Fresh.php", to: command}, true},
	} {
		t.Run(c.project+" "+c.name, func(t *testing.T) {
			t.Parallel()
			dir := framed(t, c.project)
			apply(t, dir, edit{path: c.app + "/Page.php", to: c.page}, edit{path: c.app + "/Other.php", to: alone}, edit{path: c.view, to: "<p>one</p>\n"},
				edit{path: "tests/PageTest.php", to: tests}, edit{path: "tests/OtherTest.php", to: other})
			manifest := filepath.Join(dir, "composer.json")
			if err := os.WriteFile(manifest, fmt.Appendf(nil, `{"autoload": {"psr-4": {"App\\": "%s/"}}, "autoload-dev": {"psr-4": {"Tests\\": "tests/"}}}`, c.app), 0o600); err != nil {
				t.Fatal(err)
			}
			commit(t, dir)
			path := reportFor(t, dir, c.app, names, ranLines{c.app + "/Page.php": {9: {1}}, c.app + "/Other.php": {9: {0}}})
			apply(t, dir, c.edit)
			exit, out, told := run(dir, "", false, "coverage", "impact", "--report", path)
			if told != "" {
				t.Error(told)
			}
			if c.every {
				if exit != 1 {
					t.Errorf("exit %d: %s", exit, out)
				}
				return
			}
			if exit != 0 || !strings.Contains(out, "PageTest") || strings.Contains(out, "OtherTest") {
				t.Errorf("exit %d: %s", exit, out)
			}
		})
	}
}
