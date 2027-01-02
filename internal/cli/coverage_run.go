package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/run"
)

func (a *App) coverageRunCmd() *cobra.Command {
	to := "coverage.json"
	tests := run.Tests{Dir: a.Dir, Host: a.Host}
	cmd := &cobra.Command{
		Use:   "run [flags] -- <command>...",
		Short: "Run the tests and write the report of what they ran",
		Long: `Run the tests of a project with the extension opcov, and write one report of which
test ran each line, branch and loop. The project needs no package for it, and its
files stay as they are.

The tests of PHPUnit 12 and 13, Pest 4 and 5, paratest and pest --parallel are told
apart, whatever command starts them. What a test starts itself is measured as part
of the test. Any other PHP is one run without tests.

What is measured is the <source> in the phpunit.xml that PHPUnit reads. Without one
it is what composer.json loads, but not what only its autoload-dev does.

Reports that the command or the phpunit.xml asks PHPUnit for, as with --coverage-html
or <coverage><report>, are written from that report, in the formats of coverage
convert. That takes a command that names phpunit, pest or paratest itself.

The exit code is that of the command, and a report is also written when tests fail.
Where PHP cannot measure, nothing is run and the exit code is 3.`,
		Example: "  phpelt coverage run -- vendor/bin/phpunit\n  phpelt coverage run -o build/coverage.json -- vendor/bin/pest --parallel\n  phpelt coverage run -d extension=/opt/opcov.so -- composer test",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			tests.Commands = [][]string{args}
			if tests.Root, err = a.closest(); err != nil {
				return err
			}
			if err = os.MkdirAll(filepath.Dir(a.absolute(to)), 0o777); err != nil { //nolint:gosec // The umask decides who reads a new directory.
				return err
			}
			ready, err := tests.Prepare(cmd.Context())
			if cannot, is := errors.AsType[*run.Unmeasurable](err); is {
				a.tellCheckup(a.Stderr, cannot.Checkup)
				a.fail(errors.New("nothing was run, as " + cannot.Error()))
				return ended(exitUnmeasurable)
			}
			if err != nil {
				return err
			}
			return errors.Join(a.runTests(cmd.Context(), ready, to), ready.Close())
		},
	}
	flags := cmd.Flags()
	flags.SetInterspersed(false)
	flags.StringVarP(&to, flagOutput, "o", to, "write the report to this `file`")
	flags.StringVarP(&tests.Configuration, "configuration", "c", "", "the phpunit.xml or its `directory` (default: the one that the command names or PHPUnit finds)")
	flags.StringArrayVarP(&tests.Settings, "define", "d", nil, "a `setting` for every PHP of the run, as name=value, which may be given again")
	flags.StringVar(&tests.PHP, flagPHP, "", "the `binary` of PHP to use (default: the one that the command names, or php)")
	flags.BoolVar(&tests.Paths, "paths", false, "record the way of each call through its function as well")
	return cmd
}

// runTests runs the tests and writes their report. A failure of the tests goes before one of the report, and
// both are told.
func (a *App) runTests(ctx context.Context, ready *run.Run, to string) error {
	ending, err := a.start(ctx, ready, a.Stdout)
	if err != nil {
		return err
	}
	if ending.Interrupted {
		a.warn("stopped, so there is no report")
		return ended(max(ending.Code, exitFound))
	}
	err = a.write(to, func(out io.Writer) error { return a.collect(ctx, ready, out) })
	if err != nil {
		if ending.Code == exitOK {
			return err
		}
		a.fail(err)
	} else if err = a.writeWanted(ready, to); err != nil {
		if ending.Code == exitOK {
			return err
		}
		a.fail(err)
	}
	if ending.Code != exitOK {
		return ended(ending.Code)
	}
	return nil
}

// start tells what is worth knowing of the settings, and runs the tests.
func (a *App) start(ctx context.Context, ready *run.Run, out io.Writer) (run.Ending, error) {
	if len(ready.Loaded) > 0 {
		shown := make([]string, len(ready.Loaded))
		for i, path := range ready.Loaded {
			shown[i] = a.shown(path)
		}
		fmt.Fprintf(a.Stderr, "measuring what composer.json loads, as no phpunit.xml has a <source>: %s\n", strings.Join(shown, ", "))
	}
	for _, path := range ready.Missing {
		a.warn(fmt.Sprintf("the <source> in %s names %s, which is not there", a.shown(ready.Configuration), a.shown(path)))
	}
	for _, class := range ready.Registered {
		a.warn(fmt.Sprintf("%s names %s, of which nothing is used: take it out, and the package opcov/phpunit as well", a.shown(ready.Configuration), class))
	}
	if ready.Wanted != nil && !ready.Withheld {
		a.warn(a.shown(ready.Configuration) + " asks for reports of the coverage, for which PHPUnit wants a driver: name phpunit, pest or paratest as the command, and they are written here")
	}
	return ready.Start(ctx, run.Streams{In: a.Stdin, Out: out, Err: a.Stderr})
}

// collect writes the report of a run that ended.
func (a *App) collect(ctx context.Context, ready *run.Run, out io.Writer) error {
	left, err := ready.Report(ctx, out)
	a.tellLeft(left)
	return err
}

// tellLeft warns of what the report of a run does not have.
func (a *App) tellLeft(left run.Left) {
	for _, note := range left.Notes(a.shown) {
		a.warn(note)
	}
}
