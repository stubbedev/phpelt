package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/tests"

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
			now, settle, err := a.changedSince(baseline, &by, &in, gone, ignored)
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
				if changes, err = report.Stitch(out, reports[0], reports[1], now); err != nil {
					return err
				}
				return settle()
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

// changedSince gives the project as it is now for a baseline, and what is left to check once that was read.
func (a *App) changedSince(baseline string, by *patch, in *chosen, gone, ignored []string) (now report.Project, settle func() error, err error) {
	if by.diff == "" {
		if len(ignored) > 0 {
			return nil, nil, fmt.Errorf("--ignore is for a --%s", flagDiff)
		}
		all := sources{}
		for _, class := range gone {
			all[class] = false
		}
		return all, all.unmet, nil
	}
	set, err := a.diffed(by)
	if err != nil {
		return nil, nil, err
	}
	var header report.Header
	if err := a.reading(baseline, func(from *report.Reader) error {
		header = from.Header()
		return nil
	}); err != nil {
		return nil, nil, err
	}
	project, err := a.measured(in, header)
	if err != nil {
		return nil, nil, err
	}
	for i := range ignored {
		ignored[i] = filepath.Join(a.from(by.root), ignored[i])
	}
	bounds, err := bound(&set, project, touched.Run{Header: header, Selection: a.selection(by, header, resolveGone)}, func(path string) bool {
		return slices.ContainsFunc(ignored, func(dir string) bool { return workspace.Under(dir, path) })
	})
	if err != nil {
		return nil, nil, err
	}
	return bounds, bounds.Settle, nil
}

// bound tells what a change of a project can reach that a report of before it does not have.
func bound(set *touched.Set, project *workspace.Opened, before touched.Run, ignored func(path string) bool) (*touched.Bounds, error) {
	code := touched.Code{Templates: project.Templates(), Tests: touched.Tests{}, Version: project.Version}
	var err error
	if code.Changes, err = changes.Of(set.Versions, code.Templates, code.Version); err != nil {
		return nil, err
	}
	err = project.Tests(func(_ tests.Runner, found tests.Table) {
		for i := range found.Tests {
			t := &found.Tests[i]
			if of := code.Tests[t.File]; !slices.Contains(of, t.Class) {
				code.Tests[t.File] = append(of, t.Class)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return set.Bound(code, before, digestNow, ignored)
}

// sources is the code of a project as it is now. It has the test classes that are gone from it, and
// whether the baseline has tests of them.
type sources map[string]bool

func (gone sources) Gone(class string) bool {
	_, is := gone[class]
	if is {
		gone[class] = true
	}
	return is
}

func (gone sources) unmet() error {
	for _, class := range slices.Sorted(maps.Keys(gone)) {
		if !gone[class] {
			return fmt.Errorf("the baseline has no tests of the class %s", class)
		}
	}
	return nil
}

func (sources) Runs(string) bool { return false }

func (sources) Was(string, report.Digest) error { return nil }

func (sources) Digest(path string) (report.Digest, bool, error) { return digestNow(path) }

func digestNow(path string) (d report.Digest, there bool, err error) {
	src, err := os.ReadFile(path) //nolint:gosec // The user trusts the reports with the files to read.
	if errors.Is(err, fs.ErrNotExist) {
		return d, false, nil
	}
	return report.DigestOf(src), err == nil, err
}
