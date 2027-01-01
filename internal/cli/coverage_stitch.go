package cli

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	flagBaseline = "baseline"
	flagPartial  = "partial"
)

func (a *App) coverageStitchCmd() *cobra.Command {
	var baseline, partial, to string
	var gone, ignored []string
	var by patch
	var in chosen
	cmd := &cobra.Command{
		Use:   "stitch",
		Short: "Lay a run of some tests over the report of all of them",
		Long: `Make the report that a run of every test would write now, from that of a run before
a change and that of the tests which the change can reach.

It is refused where a test that ran a changed file did not run again, and where
that file ran outside every test.

With a --diff from the code of the baseline up to the files as they are, it is also
refused where the change does more than to run other code in functions that the
baseline measured: where it changes a constant, a signature or a parent class, a file
that is no PHP, or a helper of the tests, unless --ignore has it. A changed file of
tests takes their results out of the baseline. The baseline has to be of the code
that the diff begins from.

Without one, which files changed is told by the sources. A changed constant,
signature or parent class may then reach tests that never ran a line of its file, and
tests that were taken away from a class stay in the report. Neither is found: run
every test after the one, and name the class with --gone for the other.`,
		Example: "  git diff main | phpelt coverage stitch --baseline main.json --partial build/coverage.json --diff - -o branch.json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			now, err := a.changedSince(baseline, &by, &in, gone, ignored)
			if err != nil {
				return err
			}
			reports, done, err := a.reports(baseline, partial)
			if err != nil {
				return err
			}
			defer done()
			changes := 0
			err = a.write(to, func(out io.Writer) (err error) {
				changes, err = report.Stitch(out, reports[0], reports[1], now)
				return err
			})
			if err == nil && changes > 0 && by.diff == "" {
				a.warn(counted(changes, "file") + " changed: if a constant, a signature or a parent class did, run every test instead")
			}
			return err
		},
	}
	cmd.Flags().StringVar(&baseline, flagBaseline, "", "the `report` of a run of every test")
	cmd.Flags().StringVar(&partial, flagPartial, "", "the `report` of the tests that ran again")
	cmd.Flags().StringArrayVar(&gone, "gone", nil, "a test `class` that is no longer there or has other tests, which may be given again")
	by.flags(cmd)
	cmd.Flags().StringArrayVar(&ignored, "ignore", nil, "a `path` whose changes reach no test, as docs or README.md, which may be given again")
	in.project(cmd)
	cmd.MarkFlagsMutuallyExclusive(flagDiff, "gone")
	output(cmd, &to)
	for _, name := range []string{flagBaseline, flagPartial} {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	return cmd
}

// changedSince gives the project as it is now for a baseline.
func (a *App) changedSince(baseline string, by *patch, in *chosen, gone, ignored []string) (report.Project, error) {
	if by.diff == "" {
		if len(ignored) > 0 {
			return nil, fmt.Errorf("--ignore is for a --%s", flagDiff)
		}
		all := sources{disk: touched.OnDisk(a.Host.FS), gone: map[string]bool{}}
		for _, class := range gone {
			all.gone[class] = false
		}
		return all, nil
	}
	set, err := a.diffed(by)
	if err != nil {
		return nil, err
	}
	var header report.Header
	if err := a.reading(baseline, func(from *report.Reader) error {
		header = from.Header()
		return nil
	}); err != nil {
		return nil, err
	}
	layout, err := a.measuredLayout(in, header)
	if err != nil {
		return nil, err
	}
	project, err := touched.Unopened(layout, func() (*workspace.Opened, error) {
		read, err := a.open(in)
		if err != nil {
			return nil, err
		}
		return read.Opened, nil
	})
	if err != nil {
		return nil, err
	}
	bounds, err := set.Within(project, touched.Run{Header: header, Selection: report.FormerSelectionBelow(a.ran(by, header))}, change.Below(a.from(by.root), ignored))
	if err != nil {
		return nil, err
	}
	return bounds, nil
}

// sources is the code of a project as it is now.
type sources struct {
	disk touched.Disk
	// gone has the test classes that are gone, and whether the baseline has tests of them.
	gone map[string]bool
}

func (s sources) Gone(class string) bool {
	_, is := s.gone[class]
	if is {
		s.gone[class] = true
	}
	return is
}

func (s sources) Settle() error {
	for _, class := range slices.Sorted(maps.Keys(s.gone)) {
		if !s.gone[class] {
			return fmt.Errorf("the baseline has no tests of the class %s", class)
		}
	}
	return nil
}

func (sources) Runs(string) bool { return false }

func (sources) Was(string, report.Digest) error { return nil }

func (s sources) Digest(path string) (report.Digest, bool, error) { return s.disk(path) }
