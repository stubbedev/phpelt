package cli

import (
	"errors"
	"io/fs"
	"os"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/convert"
	"github.com/stubbedev/phpelt/coverage/report"
)

// targeting is whether tests count only for the code that they name, and where these tests are.
type targeting struct {
	in         chosen
	on, strict bool
	// found are the targets by the release whose rules they go by, once they are found.
	found map[codecoverage.Release]*convert.Targets
}

// untargeted is why it is not known which code the tests name.
type untargeted struct{ error }

func (u untargeted) Unwrap() error { return u.error }

// target finds what counts for the tests of a report in the project that they are of.
func (a *App) target(path string, of report.Header, by *targeting, options *convert.Options) error {
	release := options.Format.Release()
	if options.Targets = by.found[release]; options.Targets != nil {
		return nil
	}
	project, err := a.measured(&by.in, of)
	if err != nil {
		return err
	}
	var suites []convert.Suite
	if err := project.Tests(func(runner tests.Runner, found tests.Table) {
		suites = append(suites, convert.Suite{Runner: runner, Table: found})
	}); err != nil {
		return err
	}
	disk := measuredDisk{report.SelectionBelow(a.ran(&patch{}, of)), of}
	project.Read(func(known session.Declarations) {
		if options.Targets, err = convert.Target(of.Tests, suites, known, disk, release); err != nil || !by.strict {
			return
		}
		err = a.reading(path, func(from *report.Reader) error { return options.Targets.Refuse(from, *options) })
	})
	if err == nil {
		options.Targets.Notices(a.warn)
		if by.found == nil {
			by.found = map[codecoverage.Release]*convert.Targets{}
		}
		by.found[release] = options.Targets
	}
	return err
}

// measuredDisk tells of files what a run would have measured of them.
type measuredDisk struct {
	selection report.Selection
	run       report.Header
}

func (measuredDisk) Text(path string) (string, error) {
	src, err := os.ReadFile(path) //nolint:gosec // The files are those of the project.
	return string(src), err
}

func (d measuredDisk) Stands(path string) (string, codecoverage.Standing, error) {
	real, err := d.selection.Resolve(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, codecoverage.Missing, nil
	}
	if err != nil {
		return path, codecoverage.Missing, err
	}
	if _, measured, err := d.selection.Collects(real, d.run); err != nil || !measured {
		return real, codecoverage.Foreign, err
	}
	return real, codecoverage.Measured, nil
}
