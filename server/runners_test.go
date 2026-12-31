package server_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

// TestLensesOfEveryRunner has a test of each library run by a lens, with what the library is told.
func TestLensesOfEveryRunner(t *testing.T) {
	for _, tc := range []struct {
		library, program, file, src string
		more                        map[string]string
		lenses                      string
		title, ran, note            string
	}{
		{
			library: "pestphp/pest", program: "pest", file: "tests/CartTest.php",
			src:    "<?php\nit('adds', function () {});\ntest('removes', function () {});\n",
			lenses: "1 Run the tests\n2 Run the test\n3 Run the test\n", title: "Run the test", ran: "adds",
		},
		{
			library: "behat/behat", program: "behat", file: "features/cart.feature",
			src:    "Feature: Cart\n\n  Scenario: Add\n    Given a cart\n\n  Scenario: Remove\n    Given a cart\n",
			lenses: "1 Run the tests\n3 Run the test\n6 Run the test\n", title: "Run the test", ran: "features/cart.feature:3",
		},
		{
			library: "codeception/codeception", program: "codecept", file: "tests/unit/CartCest.php",
			src:    "<?php\nclass CartCest\n{\n    public function adds(): void {}\n}\n",
			more:   map[string]string{"codeception.yml": "paths:\n    tests: tests\n", "tests/unit.suite.yml": "actor: UnitTester\n"},
			lenses: "2 Run the tests\n4 Run the test\n", title: "Run the test", ran: "adds",
		},
		{
			library: "phpspec/phpspec", program: "phpspec", file: "spec/App/CartSpec.php",
			src:    "<?php\nnamespace spec\\App;\nclass CartSpec extends \\PhpSpec\\ObjectBehavior\n{\n    function it_adds() {}\n}\n",
			more:   map[string]string{"stubs/ObjectBehavior.php": "<?php\nnamespace PhpSpec;\nabstract class ObjectBehavior {}\n"},
			lenses: "3 Run the tests\n5 Run the test\n", title: "Run the test", ran: "spec/App/CartSpec.php:5",
		},
		{
			library: "phpspec/phpspec", program: "phpspec", file: "spec/App/CartSpec.php",
			src:    "<?php\nnamespace spec\\App;\nclass CartSpec extends \\PhpSpec\\ObjectBehavior\n{\n    use Given;\n    function it_adds() {}\n}\n",
			more:   map[string]string{"stubs/ObjectBehavior.php": "<?php\nnamespace PhpSpec;\nabstract class ObjectBehavior {}\n"},
			lenses: "3 Run the tests\n6 Run the test\n", title: "Run the test", ran: "spec/App/CartSpec.php\n",
			note: "\nNote: every test of spec/App/CartSpec.php runs, as its runner cannot be told to run only some",
		},
	} {
		t.Run(tc.program, func(t *testing.T) {
			files := map[string]string{
				"composer.json":                  fmt.Sprintf(`{"require": {"php": "^8.4", %q: "*"}, "autoload": {"psr-4": {"App\\": "src/", "spec\\App\\": "spec/App/", "PhpSpec\\": "stubs/"}, "classmap": ["tests"]}}`, tc.library),
				"vendor/composer/installed.json": fmt.Sprintf(`{"packages": [{"name": %q, "version": "8.0.0", "install-path": "../%[1]s"}]}`, tc.library),
				"src/Cart.php":                   cart,
				"tests/none.php":                 "<?php\n",
				tc.file:                          tc.src,
			}
			maps.Copy(files, tc.more)
			e := edit(t, everything(), files)
			e.install(tc.program)
			if got := e.lensed(tc.file); got != tc.lenses {
				t.Errorf("lenses %s, want %s", got, tc.lenses)
			}
			if _, err := e.push(tc.file, tc.title); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(e.dir, "ran.txt"))
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s", raw)
			until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Message == "The tests passed: OK (1 test)"+tc.note })
			if got := string(raw); !strings.Contains(got, tc.ran) {
				t.Errorf("ran %s, want %s", got, tc.ran)
			}
		})
	}
}
