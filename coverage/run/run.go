// Package run runs the tests of a project with the extension opcov, and makes one report of what the
// processes of the run wrote.
//
// Every PHP of the run reads a directory of settings that is there for the run only. These turn the extension
// on and load the PHP code of this package before any other, which tells the tests apart and writes a part of
// the report when a process ends.
package run

import (
	"context"
	"embed"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/coverage/extension"
	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	scripts    = "php"
	settings   = "ini"
	parts      = "parts"
	merged     = "merged"
	partSuffix = ".json"
	noteSuffix = ".note"

	testVariable = "PHPELT_COVERAGE_TEST"
	stepVariable = "PHPELT_COVERAGE_STEP"
)

//go:embed php/*.php
var code embed.FS

// Tests are the tests to run, and how.
type Tests struct {
	// Command is the command line that runs them.
	Command []string
	// Dir is the directory to run it in, and Root that of the project, both absolute.
	Dir, Root string
	// PHP is the binary to look at. Where it is empty, it is the one that the command names, or that on the PATH.
	PHP string
	// Settings are more settings for PHP, as name=value.
	Settings []string
	// Configuration is the phpunit.xml, or empty for the one that PHPUnit finds.
	Configuration string
	// Paths has the way of each call through its function recorded.
	Paths bool
	Host  composer.Host
}

// Unmeasurable is that PHP does not measure, and why. Nothing was run then.
type Unmeasurable struct{ Checkup extension.Checkup }

func (u *Unmeasurable) Error() string { return u.Checkup.Binary + " cannot measure what tests run" }

// Run is a run that is ready to start. It is to be closed.
type Run struct {
	dir     string
	args    []string
	workDir string
	scanned string
	// Loaded are the directories and files that are measured because composer.json loads them. It is empty
	// where PHPUnit has a <source>.
	Loaded []string
}

func (t *Tests) absolute(path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(t.Dir, path)
	}
	return filepath.Clean(path)
}

// Prepare looks at the PHP and the project, and writes what the run needs into a directory of its own. It is
// Unmeasurable where PHP does not have the extension as it should be.
func (t Tests) Prepare(ctx context.Context) (_ *Run, err error) {
	if err := checked(t.Settings); err != nil {
		return nil, err
	}
	c, err := t.parse(t.Command)
	if err != nil {
		return nil, err
	}
	if t.PHP == "" {
		t.PHP = "php"
		if c.php != "" {
			t.PHP = c.php
		}
	}
	if strings.ContainsRune(t.PHP, filepath.Separator) {
		t.PHP = t.absolute(t.PHP)
	}
	checkup, err := extension.Examine(ctx, t.PHP, t.Settings...)
	if err != nil {
		return nil, err
	}
	if len(checkup.Findings) > 0 {
		return nil, &Unmeasurable{checkup}
	}
	dir, err := os.MkdirTemp("", "phpelt-coverage-*")
	if err != nil {
		return nil, err
	}
	r := &Run{dir: dir, args: c.args, workDir: t.Dir}
	defer func() {
		if err != nil {
			err = errors.Join(err, r.Close())
		}
	}()
	switch {
	case c.byName:
		r.args = append([]string{t.PHP}, c.args...)
	case c.php != "":
		r.args = append([]string{t.PHP}, c.args[1:]...)
	}
	return r, t.fill(ctx, r, c)
}

// fill writes the files of the run.
func (t *Tests) fill(ctx context.Context, r *Run, c command) error {
	for _, name := range []string{scripts, settings, parts, merged} {
		if err := os.Mkdir(filepath.Join(r.dir, name), own); err != nil {
			return err
		}
	}
	files, err := fs.ReadDir(code, scripts)
	if err != nil {
		return err
	}
	for _, file := range files {
		src, err := code.ReadFile(scripts + "/" + file.Name())
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(r.dir, scripts, file.Name()), src, private); err != nil {
			return err
		}
	}
	vendor := ""
	layout, err := composer.Load(t.Host, t.Root)
	switch {
	case err == nil:
		vendor = layout.VendorDir()
	case !errors.Is(err, composer.ErrNoManifest):
		return err
	}
	is, err := t.ask(ctx, r.dir, c, vendor)
	if err != nil {
		return err
	}
	chosen, err := t.choose(is)
	if err != nil {
		return err
	}
	if !is.Selected {
		r.Loaded = chosen.include
	}
	options := map[string]any{"absolute_paths": true}
	if chosen.root != "" {
		options = map[string]any{"root": chosen.root}
	}
	forPHP, err := json.Marshal(map[string]any{
		"prepended": is.Prepended, "parts": filepath.Join(r.dir, parts), "part": partSuffix, "note": noteSuffix,
		"report": options, "environment": map[string]string{"test": testVariable, "step": stepVariable},
	}, json.Deterministic(true))
	if err != nil {
		return err
	}
	ini, err := t.ini(r.dir, chosen)
	if err != nil {
		return err
	}
	if is.Scanned != nil {
		r.scanned = *is.Scanned
	}
	r.scanned += string(filepath.ListSeparator) + filepath.Join(r.dir, settings)
	return errors.Join(
		os.WriteFile(filepath.Join(r.dir, scripts, "settings.json"), forPHP, private),
		os.WriteFile(filepath.Join(r.dir, settings, iniName), []byte(ini), private),
	)
}

// Close takes away what was written for the run.
func (r *Run) Close() error { return os.RemoveAll(r.dir) }

// Streams are those that the command has as its own.
type Streams struct {
	In       io.Reader
	Out, Err io.Writer
}

// Ending is how a command ended.
type Ending struct {
	// Code is its exit code, or as a shell has it where a signal ended it.
	Code int
	// Interrupted tells that this process was told to stop while the command ran.
	Interrupted bool
}

// Start runs the command to its end, unless ctx is over before. Signals to stop are for the command to obey.
func (r *Run) Start(ctx context.Context, with Streams) (Ending, error) {
	if ctx.Err() != nil {
		return Ending{}, context.Cause(ctx)
	}
	return ended(r.command(with), nil)
}

// Within is Start for a command that is stopped when ctx is over.
func (r *Run) Within(ctx context.Context, with Streams) (Ending, error) {
	return Within(ctx, r.command(with))
}

func (r *Run) command(with Streams) *exec.Cmd {
	cmd := exec.Command(r.args[0], r.args[1:]...) //nolint:gosec,noctx // The user names the command, and signals end it.
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = r.workDir, with.In, with.Out, with.Err
	// Some programs give what they start only those variables that they began with, so these are there.
	cmd.Env = append(os.Environ(), scanVariable+"="+r.scanned, testVariable+"=", stepVariable+"=")
	return cmd
}

// note is what a process says of its part of the report.
type note struct {
	// Dropped are the steps of tests that do not count, and with them what they started.
	Dropped []string `json:"dropped"`
	Problem string   `json:"problem"`
	// Failed are the files that the extension could not measure, and why.
	Failed map[string]string `json:"failed"`
	// Untold tells that a test ran of which only PHPUnit knows which it was.
	Untold bool `json:"untold"`
	// Unmeasured is a PHP that does not have the extension.
	Unmeasured string `json:"unmeasured"`
}

// Left is what a report does not have.
type Left struct {
	// Failed are files that the extension could not measure, and why.
	Failed map[string]string
	// Untold is how many tests are in the report as what ran outside of the tests.
	Untold int
	// Unmeasured are the PHPs without the extension that were run as well, sorted.
	Unmeasured []string
}

// Report writes the report of what all processes of the run wrote.
func (r *Run) Report(ctx context.Context, out io.Writer) (left Left, err error) {
	entries, err := os.ReadDir(filepath.Join(r.dir, parts))
	if err != nil {
		return left, err
	}
	var dropped, written []string
	left.Failed = map[string]string{}
	for _, entry := range entries {
		if name, is := strings.CutSuffix(entry.Name(), partSuffix); is && !strings.HasPrefix(name, ".") {
			written = append(written, name)
		}
		if !strings.HasSuffix(entry.Name(), noteSuffix) {
			continue
		}
		var n note
		content, err := os.ReadFile(filepath.Join(r.dir, parts, entry.Name()))
		if err == nil {
			err = json.Unmarshal(content, &n)
		}
		if err != nil {
			return left, err
		}
		if n.Problem != "" {
			return left, fmt.Errorf("there is no whole report, as a process of the tests failed: %s", n.Problem)
		}
		dropped = append(dropped, n.Dropped...)
		maps.Copy(left.Failed, n.Failed)
		if n.Untold {
			left.Untold++
		}
		if n.Unmeasured != "" {
			left.Unmeasured = append(left.Unmeasured, n.Unmeasured)
		}
	}
	slices.Sort(left.Unmeasured)
	left.Unmeasured = slices.Compact(left.Unmeasured)
	if len(written) == 0 {
		if len(entries) == len(left.Unmeasured) {
			return left, errors.New("no PHP was measured: the command starts none that has the extension, or one that reads no settings from " +
				scanVariable + " or has its own " + prependINI)
		}
		return left, errors.New("the tests loaded none of the files to measure")
	}
	written = withoutDropped(written, dropped)
	if len(written) == 0 {
		return left, errors.New("only tests that do not count ran the code to measure")
	}
	paths := make([]string, len(written))
	for i, name := range written {
		paths[i] = filepath.Join(r.dir, parts, name+partSuffix)
	}
	return left, r.merge(ctx, out, paths)
}

// withoutDropped takes out the parts of what was started in one of the steps. The name of a part begins with
// that of the step it was started in.
func withoutDropped(names, steps []string) []string {
	const below = '-'
	drop := make(map[string]bool, len(steps))
	for _, step := range steps {
		drop[step] = true
	}
	return slices.DeleteFunc(names, func(name string) bool {
		for i, c := range name {
			if c == below && drop[name[:i]] {
				return true
			}
		}
		return false
	})
}

// atOnce is how many reports are open at the same time.
const atOnce = 128

// merge lays the parts together, in rounds where there are many.
func (r *Run) merge(ctx context.Context, out io.Writer, paths []string) error {
	for round := 0; len(paths) > atOnce; round++ {
		var next []string
		for some := range slices.Chunk(paths, atOnce) {
			path := filepath.Join(r.dir, merged, strconv.Itoa(round)+"-"+strconv.Itoa(len(next)))
			to, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, private) //nolint:gosec // The directory is our own.
			if err != nil {
				return err
			}
			if err = errors.Join(mergeOnce(ctx, to, some), to.Close()); err != nil {
				return err
			}
			next = append(next, path)
		}
		paths = next
	}
	return mergeOnce(ctx, out, paths)
}

func mergeOnce(ctx context.Context, out io.Writer, paths []string) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	inputs := make([]report.Input, 0, len(paths))
	for _, path := range paths {
		file, err := os.Open(path) //nolint:gosec // The directory is our own.
		if err != nil {
			return err
		}
		defer file.Close()
		inputs = append(inputs, report.Input{Name: filepath.Base(path), From: file})
	}
	return report.Merge(out, inputs...)
}
