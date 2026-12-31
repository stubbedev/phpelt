package cli

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/files"
)

const flagOutput = "output"

func (a *App) coverageCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "coverage",
		Short: "Work with the reports of what tests ran",
		Long: `Work with the reports that the extension opcov writes of a test run, which say of
each line, branch and loop the tests that ran it.`,
		GroupID: groupCoverage,
		Args:    onlyCommands,
		RunE:    showHelp,
	}
	cmd.AddCommand(a.coverageCheckCmd(), a.coverageRunCmd(), a.coverageGateCmd(), a.coverageImpactCmd(), a.coverageMergeCmd(), a.coverageStitchCmd(), a.coverageConvertCmd(), a.coverageDoctorCmd())
	return cmd
}

// refused tells whether a command did its work and found that reports do not go together.
func refused(err error) bool {
	_, is := errors.AsType[*report.Refusal](err)
	return is
}

func (a *App) coverageMergeCmd() *cobra.Command {
	var to string
	cmd := &cobra.Command{
		Use:   "merge <report>...",
		Short: "Make one report of the parts of a run",
		Long: `Make one report of those that the processes of a parallel run wrote. The result is
the report that one process would have written.

Reports of other code, another PHP or other settings are refused.`,
		Example: "  phpelt coverage merge build/part-*.json -o build/coverage.json",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			parts, done, err := a.reports(args...)
			if err != nil {
				return err
			}
			defer done()
			return a.write(to, func(out io.Writer) error { return report.Merge(out, parts...) })
		},
	}
	output(cmd, &to)
	return cmd
}

// output adds the flag for where the result of a command goes.
func output(cmd *cobra.Command, to *string) {
	cmd.Flags().StringVarP(to, flagOutput, "o", "", "write to this `file` (default: standard output)")
}

func (a *App) write(path string, to func(io.Writer) error) error {
	if path == "" {
		return files.Buffered(a.Stdout, to)
	}
	return files.Write(a.absolute(path), to)
}

// reports opens reports, and gives what closes them.
func (a *App) reports(paths ...string) (all []report.Input, done func(), err error) {
	var opened []io.Closer
	done = func() {
		for _, file := range opened {
			_ = file.Close()
		}
	}
	for _, path := range paths {
		file, err := os.Open(a.absolute(path))
		if err != nil {
			done()
			return nil, nil, fmt.Errorf("%s: %w", path, err)
		}
		opened = append(opened, file)
		all = append(all, report.Input{Name: path, From: file})
	}
	return all, done, nil
}
