package run_test

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/run"
)

// extensionVariable names the opcov.so that the runners are tried with. Without it they are not, as they need
// the extension, PHP, Composer and the network.
const extensionVariable = "PHPELT_TEST_OPCOV"

var update = flag.Bool("update", false, "write the expected reports again")

func TestRunners(t *testing.T) {
	extension := os.Getenv(extensionVariable)
	if extension == "" {
		t.Skip(extensionVariable + " names no extension")
	}
	const (
		phpunit12 = `"phpunit/phpunit": "12.5.*", "brianium/paratest": "7.*"`
		phpunit13 = `"phpunit/phpunit": "13.*", "brianium/paratest": "7.*"`
		pest4     = `"pestphp/pest": "4.*"`
		pest5     = `"pestphp/pest": "5.*"`

		failures = 2
	)
	for _, project := range []struct {
		name, packages string
		runs           []expected
	}{
		{"PHPUnit 12", phpunit12, []expected{
			{"vendor/bin/phpunit --testsuite phpunit", "outcomes", failures},
			{"vendor/bin/phpunit --testsuite phpunit --process-isolation", "outcomes", failures},
			{"vendor/bin/phpunit -c reports.xml --testsuite phpunit --coverage-php build/c.cov", "outcomes", failures},
			{"vendor/bin/paratest -p3 -c reports.xml --testsuite phpunit --coverage-php=build/c.cov", "outcomes", failures},
			{"vendor/bin/paratest -p3 --testsuite phpunit", "outcomes", failures},
			{"vendor/bin/phpunit --testsuite alone", "alone", 0},
		}},
		{"PHPUnit 13", phpunit13, []expected{
			{"vendor/bin/phpunit --testsuite phpunit", "outcomes", failures},
			{"vendor/bin/phpunit --testsuite phpunit --process-isolation", "outcomes", failures},
			{"vendor/bin/phpunit -c reports.xml --testsuite phpunit --coverage-php build/c.cov", "outcomes", failures},
			{"vendor/bin/paratest -p3 -c reports.xml --testsuite phpunit --coverage-php=build/c.cov", "outcomes", failures},
			{"vendor/bin/paratest -p3 --testsuite phpunit", "outcomes", failures},
			{"vendor/bin/phpunit --testsuite alone", "alone", 0},
			{"vendor/bin/phpunit -c uncounted.xml --testsuite phpunit", "outcomes", failures},
			{"php src/child.php 1", "script", 0},
		}},
		{"Pest 4", pest4, []expected{
			{"vendor/bin/pest --testsuite pest", "outcomes", failures},
			{"vendor/bin/pest -c reports.xml --testsuite pest --parallel --coverage-php build/c.cov", "outcomes", failures},
			{"vendor/bin/pest --testsuite pest --parallel --processes=3", "outcomes", failures},
		}},
		{"Pest 5", pest5, []expected{
			{"vendor/bin/pest --testsuite pest", "outcomes", failures},
			{"vendor/bin/pest -c reports.xml --testsuite pest --parallel --coverage-php build/c.cov", "outcomes", failures},
			{"vendor/bin/pest --testsuite pest --parallel --processes=3", "outcomes", failures},
		}},
	} {
		t.Run(project.name, func(t *testing.T) {
			dir, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if err := os.CopyFS(dir, os.DirFS("testdata/project")); err != nil {
				t.Fatal(err)
			}
			manifest := `{"require-dev": {` + project.packages + `}, "autoload": {"psr-4": {"Fixture\\": "src/"}}, "config": {"allow-plugins": {"pestphp/pest-plugin": true}}}`
			if err := os.WriteFile(filepath.Join(dir, "composer.json"), []byte(manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			install := exec.Command("composer", "install", "--no-interaction", "--no-progress", "--quiet")
			install.Dir = dir
			if out, err := install.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			for _, want := range project.runs {
				t.Run(want.command, func(t *testing.T) { want.check(t, dir, extension) })
			}
		})
	}
}

// expected is what comes of a command: the exit code, and a file of testdata with what each test ran.
type expected struct {
	command, golden string
	exit            int
}

func (want expected) check(t *testing.T, dir, extension string) {
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	ready, err := run.Tests{
		Commands: [][]string{strings.Fields(want.command)}, Dir: dir, Root: dir,
		Settings: []string{"extension=" + extension}, Host: composer.OSHost(),
	}.Prepare(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if asks := strings.Contains(want.command, "reports.xml"); asks != ready.Withheld || asks != slices.Equal(ready.Registered, []string{`OpCov\PHPUnit\Extension`}) {
		t.Errorf("the reports are withheld: %v, and registered is %v", ready.Withheld, ready.Registered)
	} else if asks && (len(ready.Wanted.Reports) != 2 || ready.Wanted.Reports["clover"] != filepath.Join(dir, "build/clover.xml") || ready.Wanted.Reports["php"] != "build/c.cov") {
		t.Errorf("the reports to write are %v", ready.Wanted.Reports)
	}
	var out, written bytes.Buffer
	ending, err := ready.Start(t.Context(), run.Streams{In: strings.NewReader(""), Out: &out, Err: &out})
	if err != nil || ending != (run.Ending{Code: want.exit}) {
		t.Errorf("%+v, %v\n%s", ending, err, out.String())
	}
	left, err := ready.Report(t.Context(), &written)
	if err != nil || len(left.Failed) > 0 || left.Untold > 0 || len(left.Unmeasured) > 0 {
		t.Fatalf("%+v, %v\n%s", left, err, out.String())
	}
	if err := ready.Close(); err != nil {
		t.Error(err)
	}
	// PHPUnit 12 leaves a file of its own there, also without phpelt.
	if rest, err := filepath.Glob(filepath.Join(temporary, "phpelt-*")); err != nil || len(rest) > 0 {
		t.Errorf("left behind: %v, %v", rest, err)
	}
	got := told(t, &written)
	golden := filepath.Join("testdata", want.golden+".golden")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	expect, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(expect) {
		t.Errorf("got\n%s\nwant\n%s", got, expect)
	}
}

// told gives what ran each line and took each outcome.
func told(t *testing.T, written *bytes.Buffer) string {
	t.Helper()
	raw := struct {
		Tests []any `json:"tests"`
	}{}
	if err := json.Unmarshal(written.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(raw.Tests))
	for i, test := range raw.Tests {
		if name, is := test.(string); is {
			names[i] = canonical(name)
			continue
		}
		bucket := test.(map[string]any)
		names[i] = fmt.Sprintf("(%v %v)", bucket["bucket"], cmp.Or(bucket["class"], any("-")))
	}
	from, err := report.Open(written)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	line := func(into *string, what string, hits report.Hits) {
		var by []string
		for _, i := range hits {
			by = append(by, names[i])
		}
		if len(by) > 0 {
			slices.Sort(by)
			*into += "  " + what + ": " + strings.Join(by, ", ") + "\n"
		}
	}
	err = report.Each(from, func(f *report.File, into *string) error {
		*into = f.Path() + "\n"
		for _, l := range f.Lines() {
			line(into, strconv.FormatUint(uint64(l.Number), 10), l.Hits)
		}
		for _, function := range f.Functions() {
			for i := range function.Outcomes {
				o := &function.Outcomes[i]
				line(into, fmt.Sprintf("%s %s on %d", function.Key, o.Name(), o.Line), o.Hits)
			}
		}
		return nil
	}, func(of *string) error {
		out.WriteString(*of)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

var named = regexp.MustCompile(`^(?:Fixture|P)\\Tests\\(?:pest\\)?(\w+)::(?:test|__pest_evaluable_)([^#]*)(?:#(?:dataset "(.*)"|(.*)))?$`)

// canonical gives a test of PHPUnit and the same one of Pest one name.
func canonical(test string) string {
	parts := named.FindStringSubmatch(test)
	if parts == nil {
		return test
	}
	name := parts[1] + " " + strings.ToLower(strings.ReplaceAll(parts[2], "_", ""))
	if with := parts[3] + parts[4]; with != "" {
		name += " with " + with
	}
	return name
}
