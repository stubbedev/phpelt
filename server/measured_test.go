package server_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	// extensionVariable names the extension opcov for the PHP on the PATH, without which nothing can be measured.
	extensionVariable = "PHPELT_TEST_OPCOV"
	scanVariable      = "PHP_INI_SCAN_DIR"
)

func TestRunningTestsUnderCoverage(t *testing.T) {
	extension := os.Getenv(extensionVariable)
	if extension == "" {
		t.Skip(extensionVariable + " is not set")
	}
	scanned := t.TempDir()
	if err := os.WriteFile(filepath.Join(scanned, "opcov.ini"), []byte("extension="+extension+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := exec.Command("php", "-r", "echo getenv('"+scanVariable+"');").Output()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(scanVariable, string(before)+string(filepath.ListSeparator)+scanned)
	e := edit(t, everything(), map[string]string{
		"composer.json": `{"require-dev": {"phpunit/phpunit": "12.5.*"}, "autoload": {"psr-4": {"App\\": "src/"}}, "autoload-dev": {"psr-4": {"T\\": "tests/"}}}`,
		"phpunit.xml":   `<phpunit bootstrap="vendor/autoload.php" cacheDirectory=".cache"><testsuites><testsuite name="all"><directory>tests</directory></testsuite></testsuites><source><include><directory>src</directory></include></source></phpunit>`,
		".gitignore":    "/vendor\n/.cache\n/" + reportFile + "\n",
		cartFile:        cart,
		pageFile:        page,
		cartTests:       "<?php\nnamespace T;\nfinal class CartTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testOne(): void { self::assertLessThan(9, (new \\App\\Cart())->total(1)); }\n}\n",
		pageTests:       "<?php\nnamespace T;\nfinal class PageTest extends \\PHPUnit\\Framework\\TestCase\n{\n    public function testShow(): void { self::assertSame(1, (new \\App\\Page())->show()); }\n}\n",
	})
	install := exec.Command("composer", "install", "--no-interaction", "--no-progress", "--quiet")
	install.Dir = e.dir
	if out, err := install.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	e.commit()
	e.touched("composer.json")
	e.open(cartFile, cart)
	run := func(want string) {
		t.Helper()
		out, err := execute(e, "phpelt.runImpacted", map[string]any{"uri": e.uri(cartFile)})
		if err != nil || out != want {
			t.Fatalf("%s, %v, want %s, after %s", out, err, want, e.heard[protocol.LogMessageNotification.Method()])
		}
	}
	run(`{"passed":true,"measured":true}`)
	if got := e.lensed(cartFile); !strings.Contains(got, "5 covered by 1 test\n") {
		t.Fatalf("after the first run: %s", got)
	}
	e.replace(cartFile, "return 1;", "return 5;")
	e.write(cartFile, e.texts[cartFile].Src)
	if got := e.lensed(cartFile); !strings.Contains(got, "5 changed since the report, when 1 test ran it\n") {
		t.Errorf("after a change: %s", got)
	}
	run(`{"passed":true,"measured":true}`)
	if got := e.lensed(cartFile); !strings.Contains(got, "5 covered by 1 test\n") {
		t.Errorf("after the tests of the change: %s", got)
	}
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return strings.Contains(p.Message, "OK (1 test") })
}
