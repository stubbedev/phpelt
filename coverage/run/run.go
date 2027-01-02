// Package run runs the tests of a project with the extension opcov, and makes one report of what the
// processes of the run wrote.
//
// Every PHP of the run reads a directory of settings that is there for the run only. These turn the extension
// on and load the PHP code of this package before any other, which tells the tests apart and writes a part of
// the report when a process ends.
package run

import (
	"cmp"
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
	"github.com/stubbedev/phpelt/internal/files"
)

const (
	scripts     = "php"
	settings    = "ini"
	parts       = "parts"
	merged      = "merged"
	partialName = "partial.json"
	partSuffix  = ".json"
	noteSuffix  = ".note"

	testVariable = "PHPELT_COVERAGE_TEST"
	stepVariable = "PHPELT_COVERAGE_STEP"
)

//go:embed php/*.php
var code embed.FS

// Tests are the tests to run, and how. The fields are part of Means by the names given here, but for those that
// do not decide what comes of the tests.
type Tests struct {
	// Commands are the command lines that run them, one after the other.
	Commands [][]string `json:"command"`
	// Dir is the directory to run it in, and Root that of the project, both absolute.
	Dir  string `json:"directory"`
	Root string `json:"project"`
	// PHP is the binary to look at. Where it is empty, it is the one that the first command names, or that on the PATH.
	PHP string `json:"name of PHP"`
	// Settings are more settings for PHP, as name=value.
	Settings []string `json:"settings of PHP"`
	// Configuration is the phpunit.xml, or empty for the one that PHPUnit finds.
	Configuration string `json:"phpunit.xml"`
	// Paths has the way of each call through its function recorded.
	Paths bool `json:"recording of paths"`
	// Work is where the directory for the run is made, or empty for where the system has those that are temporary.
	Work string        `json:"-"`
	Host composer.Host `json:"-"`
}

// Unmeasurable is that PHP does not measure, and why. Nothing was run then.
type Unmeasurable struct{ Checkup extension.Checkup }

func (u *Unmeasurable) Error() string { return u.Checkup.Binary + " cannot measure what tests run" }

// Run is a run that is ready to start. It is to be closed.
type Run struct {
	// dir has what the run needs. It is empty for one that measures nothing.
	dir     string
	lines   [][]string
	workDir string
	scanned string
	// Loaded are the directories and files that are measured because composer.json loads them. It is empty
	// where PHPUnit has a <source>.
	Loaded []string
	// Missing are the paths of the <source> that are not there.
	Missing []string
	// Registered are the classes of the package opcov/phpunit that the phpunit.xml names.
	Registered []string
	// Wanted are the reports that PHPUnit was told to write, or nil. Withheld tells that the commands now tell
	// it not to, for which each has to be that of a runner.
	Wanted   *Wanted
	Withheld bool
	// Configuration is the phpunit.xml that was read, or empty.
	Configuration string
	// Read are the settings files that PHP and PHPUnit have read, as far as they were asked.
	Read []string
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
	r, commands, err := t.ready()
	if err != nil {
		return nil, err
	}
	checkup, err := extension.Examine(ctx, t.PHP, t.Work, t.Settings...)
	if err != nil {
		return nil, err
	}
	if len(checkup.Findings) > 0 {
		return nil, &Unmeasurable{checkup}
	}
	if r.dir, err = os.MkdirTemp(t.Work, "phpelt-coverage-*"); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, r.Close())
		}
	}()
	if strings.ContainsAny(r.dir, "'\r\n"+string(filepath.ListSeparator)) {
		return nil, fmt.Errorf("PHP cannot be told to read its settings from %q, for the characters in it", r.dir)
	}
	return r, t.fill(ctx, r, commands)
}

// Unmeasured gives a run without the extension, which has no report.
func (t Tests) Unmeasured() (*Run, error) {
	if err := checked(t.Settings); err != nil {
		return nil, err
	}
	r, _, err := t.ready()
	if err != nil {
		return nil, err
	}
	for i, line := range r.lines {
		if line[0] == t.PHP {
			r.lines[i] = slices.Concat(line[:1], t.defined(), line[1:])
		}
	}
	return r, nil
}

// defined gives the settings as options of PHP.
func (t *Tests) defined() []string {
	args := make([]string, 0, 2*len(t.Settings))
	for _, setting := range t.Settings {
		args = append(args, "-d", setting)
	}
	return args
}

// ready finds the PHP, and has the commands use it. It gives them taken apart.
func (t *Tests) ready() (r *Run, commands []command, err error) {
	r = &Run{workDir: t.Dir}
	for i, args := range t.Commands {
		c, err := t.parse(args)
		if err = cmp.Or(err, c.missing); err != nil {
			return nil, nil, err
		}
		if i == 0 {
			t.PHP = t.binary(c)
		}
		switch {
		case c.byName:
			c.args = append([]string{t.PHP}, c.args...)
		case c.php != "":
			c.args = append([]string{t.PHP}, c.args[1:]...)
		}
		r.lines = append(r.lines, c.args)
		commands = append(commands, c)
	}
	if len(r.lines) == 0 {
		return nil, nil, errors.New("no command runs the tests")
	}
	return r, commands, nil
}

// binary gives the PHP that runs a command.
func (t *Tests) binary(c command) string {
	php := cmp.Or(t.PHP, c.php, "php")
	if strings.ContainsRune(php, filepath.Separator) {
		return t.absolute(php)
	}
	return php
}

// Instead gives the run of other commands, each a runner with its arguments, in the way that the command
// here runs its own: with the same options of PHP and the same phpunit.xml.
func (t Tests) Instead(runners [][]string) (Tests, error) {
	c, err := t.parse(t.Commands[0])
	if err != nil {
		return t, err
	}
	php := c.interpreter()
	t.Commands = make([][]string, len(runners))
	for i, runner := range runners {
		line := append(slices.Clone(php), runner[0])
		if readsSettings.MatchString(filepath.Base(runner[0])) {
			line = append(line, c.configuration()...)
		}
		t.Commands[i] = append(line, runner[1:]...)
	}
	return t, nil
}

// fill writes the files of the run.
func (t *Tests) fill(ctx context.Context, r *Run, commands []command) error {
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
	is, err := t.ask(ctx, r.dir, commands[0], vendor)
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
	r.Missing, r.Registered, r.Wanted, r.Configuration = is.Missing, is.Registered, is.Wanted, is.File
	if r.Wanted != nil {
		r.withhold(commands)
		t.Paths = t.Paths || r.Withheld && r.Wanted.Paths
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
	if r.Read = is.Settings; is.File != "" {
		r.Read = append(r.Read, is.File)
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

// withhold has the commands tell PHPUnit to write no reports.
func (r *Run) withhold(commands []command) {
	r.Withheld = !slices.ContainsFunc(commands, func(c command) bool { return !c.isRunner() })
	if !r.Withheld {
		return
	}
	for i := range commands {
		r.lines[i] = commands[i].unreported()
	}
}

// Measures tells whether the run is measured, and so has a report.
func (r *Run) Measures() bool { return r.dir != "" }

// Close takes away what was written for the run.
func (r *Run) Close() error {
	if r.dir == "" {
		return nil
	}
	return os.RemoveAll(r.dir)
}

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

// Start runs the commands to their end, unless ctx is over before or a signal stops one. Signals to stop are
// for the command to obey. The code is that of the first command that failed.
func (r *Run) Start(ctx context.Context, with Streams) (Ending, error) {
	return r.each(with, func(cmd *exec.Cmd) (Ending, error) {
		if ctx.Err() != nil {
			return Ending{}, context.Cause(ctx)
		}
		return ended(cmd, nil)
	})
}

// Within is Start for commands that are stopped when ctx is over.
func (r *Run) Within(ctx context.Context, with Streams) (Ending, error) {
	return r.each(with, func(cmd *exec.Cmd) (Ending, error) { return within(ctx, cmd) })
}

func (r *Run) each(with Streams, run func(*exec.Cmd) (Ending, error)) (all Ending, err error) {
	for _, line := range r.lines {
		ending, err := run(r.command(line, with))
		if err != nil {
			return ending, fmt.Errorf("running %s: %w", line[0], err)
		}
		all = Ending{Code: cmp.Or(all.Code, ending.Code), Interrupted: ending.Interrupted}
		if all.Interrupted {
			break
		}
	}
	return all, nil
}

func (r *Run) command(line []string, with Streams) *exec.Cmd {
	cmd := exec.Command(line[0], line[1:]...) //nolint:gosec,noctx // The user names the command, and signals end it.
	cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = r.workDir, with.In, with.Out, with.Err
	if r.dir != "" {
		// Some programs give what they start only those variables that they began with, so these are there.
		cmd.Env = append(os.Environ(), scanVariable+"="+r.scanned, testVariable+"=", stepVariable+"=")
	}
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

// Notes tells what a report does not have, with paths as they are to be shown.
func (l Left) Notes(shown func(path string) string) (notes []string) {
	if l.Untold > 0 {
		notes = append(notes, "the phar of PHPUnit does not tell which test has a process of its own: the report has "+strconv.Itoa(l.Untold)+" as what ran outside of the tests")
	}
	for _, php := range l.Unmeasured {
		notes = append(notes, php+" does not load the extension opcov, so what it ran is not in the report")
	}
	for _, file := range slices.Sorted(maps.Keys(l.Failed)) {
		notes = append(notes, shown(file)+" is not in the report: "+l.Failed[file])
	}
	return notes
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

// Stitch writes the report that a run of every test would have, by laying that of the run over one from before a
// change, as report.Stitch does.
func (r *Run) Stitch(ctx context.Context, out io.Writer, before report.Input, now report.Project) (left Left, err error) {
	const name = "the tests that ran"
	partial, err := os.OpenFile(filepath.Join(r.dir, partialName), os.O_CREATE|os.O_EXCL|os.O_RDWR, private)
	if err != nil {
		return left, err
	}
	defer func() { err = errors.Join(err, partial.Close()) }()
	err = files.Buffered(partial, func(to io.Writer) error {
		left, err = r.Report(ctx, to)
		return err
	})
	if err != nil {
		return left, err
	}
	if _, err := partial.Seek(0, io.SeekStart); err != nil {
		return left, err
	}
	_, err = report.Stitch(out, before, report.Input{Name: name, From: partial}, now)
	return left, err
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
