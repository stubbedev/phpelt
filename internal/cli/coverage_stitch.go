package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/report"
)

const (
	flagBaseline = "baseline"
	flagPartial  = "partial"
)

func (a *App) coverageStitchCmd() *cobra.Command {
	var baseline, partial, to string
	var gone []string
	cmd := &cobra.Command{
		Use:   "stitch",
		Short: "Lay a run of some tests over the report of all of them",
		Long: `Make the report that a run of every test would write now, from that of a run before
a change and that of the tests which the change can reach.

It is refused where a test that ran a changed file did not run again, and where
that file ran outside every test. Which files changed is told by the sources.

A changed constant, signature or parent class may reach tests that never ran a
line of its file. This is not found: run every test after such a change.`,
		Example: "  phpelt coverage stitch --baseline main.json --partial build/coverage.json -o branch.json",
		Args:    cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			in, done, err := a.reports(baseline, partial)
			if err != nil {
				return err
			}
			defer done()
			changes := 0
			err = a.write(to, func(out io.Writer) (err error) {
				changes, err = report.Stitch(out, in[0], in[1], sources(gone))
				return err
			})
			if err == nil && changes > 0 {
				a.warn(counted(changes, "file") + " changed: if a constant, a signature or a parent class did, run every test instead")
			}
			return err
		},
	}
	cmd.Flags().StringVar(&baseline, flagBaseline, "", "the `report` of a run of every test")
	cmd.Flags().StringVar(&partial, flagPartial, "", "the `report` of the tests that ran again")
	cmd.Flags().StringArrayVar(&gone, "gone", nil, "a test `class` that is no longer there or has other tests, which may be given again")
	output(cmd, &to)
	for _, name := range []string{flagBaseline, flagPartial} {
		if err := cmd.MarkFlagRequired(name); err != nil {
			panic(err)
		}
	}
	return cmd
}

// sources is the code of a project as it is now, by the test classes that are gone from it.
type sources []string

func (gone sources) Gone(class string) bool { return slices.Contains(gone, class) }

func (sources) Digest(path string) (d report.Digest, there bool, err error) {
	src, err := os.ReadFile(path) //nolint:gosec // The user trusts the reports with the files to read.
	if errors.Is(err, fs.ErrNotExist) {
		return d, false, nil
	}
	return report.DigestOf(src), err == nil, err
}
