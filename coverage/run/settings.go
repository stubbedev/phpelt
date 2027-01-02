package run

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
)

const (
	scanVariable = "PHP_INI_SCAN_DIR"
	iniVariable  = "PHPRC"
	extensionINI = "opcov."
	prependINI   = "auto_prepend_file"
	autoloadFile = "autoload.php"
	pharSuffix   = ".phar"
	resultName   = "result.json"
	iniName      = "phpelt.ini"
	private      = 0o600
	own          = 0o700
)

// told is what project.php says of the settings of PHP and of the PHPUnit of the project.
type told struct {
	Scanned   *string `json:"scanned"`
	Prepended string  `json:"prepended"`
	// Selected tells that PHPUnit has a <source>, and File which phpunit.xml it read.
	Selected bool     `json:"selected"`
	File     string   `json:"file"`
	Include  []string `json:"include"`
	Exclude  []string `json:"exclude"`
	Problem  string   `json:"problem"`
	// Settings are the INI files that PHP read.
	Settings   []string `json:"settings"`
	Missing    []string `json:"missing"`
	Registered []string `json:"registered"`
	Wanted     *Wanted  `json:"wanted"`
}

// Wanted are the reports that PHPUnit was told to write, and how. It cannot as it has nothing that measures, so
// they are to be made of the report of the run.
type Wanted struct {
	// Reports are the files and directories to write, by the format.
	Reports map[string]string `json:"reports"`
	// Release is that of the php-code-coverage of the project.
	Release string `json:"release"`
	// Paths adds the paths through functions, Everything counts what annotations leave out as well, and
	// Deprecated leaves out what is marked as such.
	Paths      bool `json:"paths"`
	Everything bool `json:"everything"`
	Deprecated bool `json:"deprecated"`
	// Untargeted has a test count for all that it ran, and Strict leaves out those that ran what they do not name.
	Untargeted bool `json:"untargeted"`
	Strict     bool `json:"strict"`
	// Threshold is the CRAP index from which a method is crap.
	Threshold int `json:"threshold"`
	// Summary and Uncovered are for the text, WithoutSource for the XML of PHPUnit and GapsOnly for JSONL.
	Summary       bool `json:"summary"`
	Uncovered     bool `json:"uncovered"`
	WithoutSource bool `json:"without_source"`
	GapsOnly      bool `json:"gaps_only"`
}

// ask has PHP tell its settings, and those of the PHPUnit that the command runs.
func (t *Tests) ask(ctx context.Context, dir string, c command, vendor string) (is told, err error) {
	phpunit := ""
	if strings.HasSuffix(c.script, pharSuffix) {
		phpunit = t.absolute(c.script)
	} else if path := filepath.Join(vendor, autoloadFile); vendor != "" && exists(path) {
		phpunit = path
	}
	result := filepath.Join(dir, resultName)
	args := append(t.defined(), filepath.Join(dir, scripts, "project.php"), result, phpunit)
	if t.Configuration != "" {
		args = append(args, "--configuration", t.absolute(t.Configuration))
	} else {
		args = append(args, c.configuration()...)
	}
	if c.isRunner() {
		coverage, _ := c.split()
		args = append(args, coverage...)
	}
	cmd := exec.CommandContext(ctx, t.PHP, args...) //nolint:gosec // The user names the PHP.
	cmd.Dir = t.Dir
	output, died := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return is, context.Cause(ctx)
	}
	content, err := os.ReadFile(result) //nolint:gosec // The directory is our own.
	if errors.Is(err, fs.ErrNotExist) {
		return is, errors.Join(fmt.Errorf("%s did not tell its settings, but:\n%s", t.PHP, output), died)
	}
	if err == nil {
		err = json.Unmarshal(content, &is)
	}
	if err == nil && is.Problem != "" {
		err = fmt.Errorf("PHPUnit does not read its settings: %s", is.Problem)
	}
	return is, err
}

// selection is the code to measure, by paths without symbolic links.
type selection struct {
	include, exclude []string
	root             string
}

// choose gives the code that PHPUnit has as the source, or else what composer.json loads.
func (t *Tests) choose(is told) (s selection, err error) {
	if is.Selected {
		s.include, s.exclude = is.Include, is.Exclude
		if len(s.include) == 0 {
			return s, fmt.Errorf("the <source> in %s has no files", is.File)
		}
	} else if s, err = t.loaded(); err != nil {
		return s, err
	}
	for _, paths := range []*[]string{&s.include, &s.exclude} {
		if *paths, err = real(*paths); err != nil {
			return s, err
		}
	}
	if s.root, err = filepath.EvalSymlinks(t.Root); err != nil {
		return s, err
	}
	if slices.ContainsFunc(s.include, func(path string) bool { return !in(s.root, path) }) {
		s.root = ""
	}
	return s, nil
}

func (t *Tests) loaded() (s selection, err error) {
	project, err := composer.Load(t.Host, t.Root)
	if err != nil {
		return s, fmt.Errorf("nothing tells which code to measure, as there is no phpunit.xml with a <source>: %w", err)
	}
	rules := project.Root()
	for _, path := range rules.Autoload.Roots() {
		if exists(path) && !project.Vendored(path) {
			s.include = append(s.include, path)
		}
	}
	if len(s.include) == 0 {
		return s, fmt.Errorf("nothing tells which code to measure: there is no phpunit.xml with a <source>, and %s loads nothing", project.Layout().Manifest)
	}
	for _, path := range append(rules.AutoloadDev.Roots(), project.VendorDir()) {
		if exists(path) && !slices.Contains(s.include, path) {
			s.exclude = append(s.exclude, path)
		}
	}
	return s, nil
}

func in(dir, path string) bool {
	_, below := hostfs.Within(dir, path)
	return below || hostfs.Same(dir, path)
}

func exists(path string) bool {
	_, err := os.Stat(path) //nolint:gosec // The project names its paths.
	return err == nil
}

func real(paths []string) ([]string, error) {
	out := make([]string, len(paths))
	for i, path := range paths {
		path, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		// The extension reads a path from each line.
		if strings.TrimSpace(path) != path || strings.ContainsAny(path, "\r\n") {
			return nil, fmt.Errorf("the extension cannot be told to measure %q, for the white space in it", path)
		}
		out[i] = path
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// iniKey is the name of a setting.
var iniKey = regexp.MustCompile(`^[A-Za-z0-9_.]+$`)

// checked tells whether settings can be given to PHP in a file.
func checked(settings []string) error {
	for _, setting := range settings {
		key, value, _ := strings.Cut(setting, "=")
		switch {
		case !iniKey.MatchString(key):
			return fmt.Errorf("%q is no setting of PHP: it has the form name=value", setting)
		case strings.HasPrefix(key, extensionINI):
			return fmt.Errorf("the setting %s is not to be given, as it is made here", key)
		case strings.ContainsAny(value, "'\r\n"):
			return fmt.Errorf("the setting %s cannot have a quote or a new line", key)
		}
	}
	return nil
}

// ini gives the settings that every PHP reads which the command starts.
func (t *Tests) ini(dir string, s selection) (string, error) {
	var out strings.Builder
	line := func(key, value string) { out.WriteString(key + "='" + value + "'\n") }
	for _, setting := range t.Settings {
		key, value, given := strings.Cut(setting, "=")
		if !given {
			value = "1"
		}
		line(key, value)
	}
	list := func(name string, paths []string) error {
		if len(paths) == 0 {
			line(extensionINI+name, "")
			return nil
		}
		path := filepath.Join(dir, name)
		line(extensionINI+name, "@"+path)
		return os.WriteFile(path, []byte(strings.Join(paths, "\n")+"\n"), private)
	}
	line(extensionINI+"enabled", "1")
	if t.Paths {
		line(extensionINI+"path_coverage", "1")
	} else {
		line(extensionINI+"path_coverage", "0")
	}
	line(prependINI, filepath.Join(dir, scripts, "prepend.php"))
	err := errors.Join(list("collect_paths", s.include), list("exclude_paths", s.exclude))
	return out.String(), err
}
