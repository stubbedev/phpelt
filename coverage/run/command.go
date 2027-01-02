package run

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

const phpSuffix = ".php"

var (
	phpBinary = regexp.MustCompile(`^php[0-9.]*(\.exe)?$`)
	// readsSettings are the runners that take the settings of PHPUnit as it does.
	readsSettings = regexp.MustCompile(`^(phpunit([-.0-9].*)?|pest|paratest)(\.phar)?$`)
)

// command is a command line, taken apart as far as it starts PHP.
type command struct {
	args []string
	// php is the PHP that it names, script the PHP file that it runs, and options are what that is given.
	php, script string
	options     []string
	// byName tells that the script is run by its name, without PHP in front of it.
	byName bool
	// missing is why the program that it names is not there.
	missing error
}

// parse finds the PHP script in a command line.
func (t *Tests) parse(args []string) (command, error) {
	c := command{args: args}
	if phpBinary.MatchString(filepath.Base(args[0])) {
		c.php = args[0]
		if rest := fromScript(args[1:]); len(rest) > 0 {
			c.script, c.options = rest[0], rest[1:]
		}
		return c, nil
	}
	path := t.absolute(args[0])
	if !strings.ContainsRune(args[0], filepath.Separator) && filepath.Ext(path) != phpSuffix {
		found, err := exec.LookPath(args[0])
		if err != nil {
			return c, err
		}
		path = found
	}
	is, err := isPHP(path)
	if errors.Is(err, fs.ErrNotExist) {
		c.missing = fmt.Errorf("%s is not installed: %w", args[0], err)
		return c, nil
	}
	if err != nil || !is {
		return c, err
	}
	c.script, c.options = path, args[1:]
	c.args = append([]string{path}, args[1:]...)
	c.byName = true
	return c, nil
}

// interpreter gives the PHP with its options where the command names it.
func (c *command) interpreter() []string {
	if c.php == "" || c.script == "" {
		return nil
	}
	return c.args[:len(c.args)-len(c.options)-1]
}

// fromScript gives the arguments of PHP from its script on, or none where it runs none.
func fromScript(args []string) []string {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "-d" || arg == "-c" || arg == "-z":
			i++
		case arg == "-f" && i+1 < len(args):
			return args[i+1:]
		case arg == "--" || arg == "-r" || arg == "-S":
			return nil
		case !strings.HasPrefix(arg, "-"):
			return args[i:]
		}
	}
	return nil
}

// isPHP tells whether a file is code for PHP, by its name or its first line.
func isPHP(path string) (is bool, err error) {
	file, err := os.Open(path) //nolint:gosec // The user names the file.
	if err != nil {
		return false, err
	}
	defer file.Close()
	if ext := filepath.Ext(path); ext == phpSuffix || ext == pharSuffix {
		return true, nil
	}
	const longest = 256
	first, err := bufio.NewReader(io.LimitReader(file, longest)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return strings.HasPrefix(first, "#!") && strings.Contains(first, "php") || strings.HasPrefix(first, "<?php"), nil
}

// coverageOption is an option of PHPUnit that has to do with coverage.
type coverageOption struct {
	// valued options have their value behind them where it is not in them.
	valued bool
	// writes tells that the option is about a report, for which PHPUnit would want to measure itself.
	writes bool
}

const withoutCoverage = "--no-coverage"

var coverageOptions = map[string]coverageOption{
	"--coverage-clover":                  {valued: true, writes: true},
	"--coverage-cobertura":               {valued: true, writes: true},
	"--coverage-crap4j":                  {valued: true, writes: true},
	"--coverage-html":                    {valued: true, writes: true},
	"--coverage-jsonl":                   {valued: true, writes: true},
	"--coverage-openclover":              {valued: true, writes: true},
	"--coverage-php":                     {valued: true, writes: true},
	"--coverage-xml":                     {valued: true, writes: true},
	"--coverage-text":                    {writes: true},
	"--branch-coverage":                  {writes: true},
	"--path-coverage":                    {writes: true},
	"--without-class-view":               {writes: true},
	"--without-file-view":                {writes: true},
	"--gaps-only":                        {writes: true},
	"--exclude-source-from-xml-coverage": {writes: true},
	"--only-summary-for-coverage-text":   {writes: true},
	"--show-uncovered-for-coverage-text": {writes: true},
	"--coverage-filter":                  {valued: true},
	"--disable-coverage-ignore":          {},
	"--disable-coverage-targeting":       {},
	"--strict-coverage":                  {},
	withoutCoverage:                      {},
}

// isRunner tells whether the command runs PHPUnit, or what takes its options.
func (c *command) isRunner() bool { return readsSettings.MatchString(filepath.Base(c.script)) }

// split takes the options on coverage out of those of a runner: all of them, and what is left without those
// that are about reports.
func (c *command) split() (coverage, rest []string) {
	for i := 0; i < len(c.options); i++ {
		if c.options[i] == "--" {
			return coverage, append(rest, c.options[i:]...)
		}
		name, _, inOne := strings.Cut(c.options[i], "=")
		option, is := coverageOptions[name]
		whole := c.options[i : i+1]
		if option.valued && !inOne && i+1 < len(c.options) {
			whole = c.options[i : i+2]
			i++
		}
		if is {
			coverage = append(coverage, whole...)
		}
		if !option.writes {
			rest = append(rest, whole...)
		}
	}
	return coverage, rest
}

// unreported gives the command line without the reports that it or its phpunit.xml asks for.
func (c *command) unreported() []string {
	_, rest := c.split()
	line := slices.Clone(c.args[:len(c.args)-len(c.options)])
	if !slices.Contains(rest, withoutCoverage) {
		line = append(line, withoutCoverage)
	}
	return append(line, rest...)
}

// configuration gives the options that tell a runner where its phpunit.xml is.
func (c *command) configuration() []string {
	if !c.isRunner() {
		return nil
	}
	for i, arg := range c.options {
		name, _, inOne := strings.Cut(arg, "=")
		switch {
		case arg == "--":
			return nil
		case arg == "--no-configuration":
			return []string{arg}
		case name == "--configuration" && inOne, strings.HasPrefix(arg, "-c") && arg != "-c":
			return []string{arg}
		case (arg == "-c" || arg == "--configuration") && i+1 < len(c.options):
			return slices.Clone(c.options[i : i+2])
		}
	}
	return nil
}
