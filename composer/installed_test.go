package composer_test

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	distVariable      = "PHPELT_TEST_DIST"
	distVersion       = "PHPELT_TEST_DIST_VERSION"
	extensionVariable = "PHPELT_TEST_OPCOV"

	wrong = "<?php\n\nnamespace App;\n\nfinal class Page\n{\n    public function show(): int\n    {\n        return $this->gone();\n    }\n}\n"
)

// TestInstalled runs phpelt itself from the package: that of this checkout, or of the release in a directory.
func TestInstalled(t *testing.T) {
	dist, released := os.Getenv(distVariable), os.Getenv(distVersion)
	if dist == "" {
		dist, released = build(t), version
	}
	project := installWith(t, released, "", map[string]string{"src/Page.php": wrong})
	cached(t)
	serveBy(t, released, http.FileServer(http.Dir(dist)).ServeHTTP)
	for _, run := range []struct {
		arg, want string
		exit      int
	}{
		{"--version", released, 0},
		{"analyze", "gone()", 1},
	} {
		if out, told, exit := finish(t, installed(project, run.arg)); exit != run.exit || !strings.Contains(out, run.want) {
			t.Errorf("%s: exit %d: %s%s", run.arg, exit, out, told)
		}
	}
}

func TestInstalledMeasuresPHPUnit(t *testing.T) {
	extension := os.Getenv(extensionVariable)
	if extension == "" {
		t.Skip(extensionVariable + " names no extension")
	}
	project := installWith(t, version, `"phpunit/phpunit": "13.*"`, map[string]string{
		"src/Cart.php":       "<?php\n\nnamespace App;\n\nfinal class Cart\n{\n    public function total(): int\n    {\n        return 1;\n    }\n}\n",
		"tests/CartTest.php": "<?php\n\nfinal class CartTest extends PHPUnit\\Framework\\TestCase\n{\n    public function testTotal(): void\n    {\n        self::assertSame(1, (new App\\Cart())->total());\n    }\n}\n",
		"phpunit.xml":        `<phpunit bootstrap="vendor/autoload.php"><testsuites><testsuite name="all"><directory>tests</directory></testsuite></testsuites><source><include><directory>src</directory></include></source></phpunit>`,
	})
	dist := build(t)
	cached(t)
	serve(t, dist)
	out, told, exit := finish(t, installed(project, "coverage", "run", "-d", "extension="+extension, "-o", "report.json", "--", "vendor/bin/phpunit"))
	if exit != 0 {
		t.Fatalf("exit %d: %s%s", exit, out, told)
	}
	report, err := os.ReadFile(filepath.Join(project, "report.json"))
	if err != nil || !strings.Contains(string(report), "CartTest::testTotal") {
		t.Errorf("%v: %s", err, report)
	}
}

// build gives a directory as the release of this checkout for this platform.
func build(tb testing.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", filepath.Join(dir, asset(version)), "..")
	if told, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("building phpelt: %v: %s", err, told)
	}
	list(tb, dir, version)
	return dir
}

// installed starts what Composer made as a shell does.
func installed(project string, args ...string) *exec.Cmd {
	script := filepath.Join(project, "vendor", "bin", "phpelt")
	if runtime.GOOS == windows {
		script += ".bat"
	}
	cmd := exec.Command(script, args...)
	cmd.Dir = project
	return cmd
}
