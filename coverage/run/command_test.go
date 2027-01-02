package run

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	dir := t.TempDir()
	for name, src := range map[string]string{
		"vendor/bin/phpunit": "#!/usr/bin/env php\n<?php\n", "run.php": "<?php\n", "test.sh": "#!/bin/sh\necho php\n", "phpunit-12.5.phar": "<?php\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(src), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ command, php, script, configuration string }{
		{command: "vendor/bin/phpunit --filter x", script: "DIR/vendor/bin/phpunit"},
		{command: "vendor/bin/phpunit -c a.xml", script: "DIR/vendor/bin/phpunit", configuration: "-c a.xml"},
		{command: "vendor/bin/phpunit --configuration=a.xml", script: "DIR/vendor/bin/phpunit", configuration: "--configuration=a.xml"},
		{command: "vendor/bin/phpunit -ca.xml", script: "DIR/vendor/bin/phpunit", configuration: "-ca.xml"},
		{command: "vendor/bin/phpunit --no-configuration tests", script: "DIR/vendor/bin/phpunit", configuration: "--no-configuration"},
		{command: "vendor/bin/phpunit -- -c a.xml", script: "DIR/vendor/bin/phpunit"},
		{command: "vendor/bin/phpunit -c", script: "DIR/vendor/bin/phpunit"},
		{command: "php -d a=1 -n vendor/bin/pest --configuration a.xml", php: "php", script: "vendor/bin/pest", configuration: "--configuration a.xml"},
		{command: "/opt/php8.5 -f phpunit-12.5.phar -c a.xml", php: "/opt/php8.5", script: "phpunit-12.5.phar", configuration: "-c a.xml"},
		{command: "php -r 1;", php: "php"},
		{command: "php", php: "php"},
		{command: "run.php -c a.xml", script: "DIR/run.php"},
		{command: "./test.sh -c a.xml"},
		{command: "sh -c true"},
	} {
		c, err := (&Tests{Dir: dir}).parse(strings.Fields(tc.command))
		if err != nil {
			t.Errorf("%s: %v", tc.command, err)
			continue
		}
		script := tc.script
		if below, is := strings.CutPrefix(script, "DIR"); is {
			script = filepath.Join(dir, below)
		}
		if c.php != tc.php || c.script != script || strings.Join(c.configuration(), " ") != tc.configuration || c.byName != strings.HasPrefix(tc.script, "DIR") {
			t.Errorf("%s: %+v, configuration %v", tc.command, c, c.configuration())
		}
	}
	if _, err := (&Tests{Dir: dir}).parse([]string{"no-such-command"}); err == nil {
		t.Error("a command that is not there")
	}
}

func TestUnreported(t *testing.T) {
	for command, want := range map[string]struct{ line, coverage string }{
		"vendor/bin/phpunit --filter x": {"vendor/bin/phpunit --no-coverage --filter x", ""},
		"php -d a=1 vendor/bin/pest --coverage-html a --parallel --coverage-php=b --coverage-text": {
			"php -d a=1 vendor/bin/pest --no-coverage --parallel", "--coverage-html a --coverage-php=b --coverage-text",
		},
		"vendor/bin/paratest --no-coverage --coverage-xml a -p3 --path-coverage": {"vendor/bin/paratest --no-coverage -p3", "--no-coverage --coverage-xml a --path-coverage"},
		"vendor/bin/phpunit --coverage-filter lib --strict-coverage tests":       {"vendor/bin/phpunit --no-coverage --coverage-filter lib --strict-coverage tests", "--coverage-filter lib --strict-coverage"},
		"vendor/bin/phpunit --coverage-text -- --coverage-html":                  {"vendor/bin/phpunit --no-coverage -- --coverage-html", "--coverage-text"},
	} {
		args := strings.Fields(command)
		if args[0] != "php" {
			args = append([]string{"php"}, args...)
			want.line = "php " + want.line
		}
		c, err := (&Tests{}).parse(args)
		if err != nil {
			t.Fatal(err)
		}
		coverage, _ := c.split()
		if got := strings.Join(c.unreported(), " "); got != want.line || strings.Join(coverage, " ") != want.coverage {
			t.Errorf("%s: %s, coverage %v", command, got, coverage)
		}
	}
}

func TestInstead(t *testing.T) {
	const runner = "vendor/bin/phpunit --filter x"
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "paratest"), []byte("#!/usr/bin/env php\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for command, want := range map[string]string{
		"vendor/bin/phpunit":                             "vendor/bin/phpunit --filter x",
		"./paratest -p3 -c build/a.xml":                  "vendor/bin/phpunit -c build/a.xml --filter x",
		"php -d a=1 vendor/bin/phpunit --testsuite a":    "php -d a=1 vendor/bin/phpunit --filter x",
		"/opt/php -f vendor/bin/pest --no-configuration": "/opt/php -f vendor/bin/phpunit --no-configuration --filter x",
		"sh test.sh": "vendor/bin/phpunit --filter x",
	} {
		got, err := Tests{Dir: dir, Commands: [][]string{strings.Fields(command)}}.Instead([][]string{strings.Fields(runner), {"vendor/bin/behat"}})
		if err != nil || strings.Join(got.Commands[0], " ") != want || !strings.HasSuffix(strings.Join(got.Commands[1], " "), "vendor/bin/behat") {
			t.Errorf("%s: %v, %v", command, got.Commands, err)
		}
	}
}

func TestWithoutDropped(t *testing.T) {
	names := []string{"a", "a.1-b", "a.10-c", "a.1-b.0-d", "a.2-e", "f.1-g"}
	got := withoutDropped(slices.Clone(names), []string{"a.1", "f.2"})
	if want := []string{"a", "a.10-c", "a.2-e", "f.1-g"}; !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestChecked(t *testing.T) {
	for setting, want := range map[string]string{
		"extension=/a b/opcov.so": "", "memory_limit=1G": "", "zend.assertions": "",
		"a b=1": "no setting", "=1": "no setting", "opcov.enabled=0": "is made here", "a='b'": "quote", "a=b\nc=d": "new line",
	} {
		err := checked([]string{setting})
		if (err == nil) != (want == "") || err != nil && !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v", setting, err)
		}
	}
}
