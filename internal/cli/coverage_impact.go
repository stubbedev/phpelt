package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/internal/ui"
)

const formatFilter = "filter"

func (a *App) coverageImpactCmd() *cobra.Command {
	var of chosen
	var changed changed
	var path, format string
	var ignored []string
	var whole bool
	formats := []string{formatText, formatJSON, formatFilter}
	cmd := &cobra.Command{
		Use:   "impact",
		Short: "Select the tests that a change can reach",
		Long: `Select the tests to run for a change, from the report of a run of all tests before it
and from the code. A test is left out only where these show that the change does not
reach it. What is not known selects more tests, up to every one, with the reason.

` + changedText + `

The report has to be of the code before the change, file by file. Without one, list
what changed with what uses it, and select every test.

The exit code is 1 where every test has to run. The filter is what PHPUnit, Pest and
paratest take as --filter, and nothing where no test has to run.`,
		Example: `  phpelt coverage impact --report build/coverage.json --base main
  tests=$(phpelt coverage impact --report build/coverage.json -f filter) || tests=/./
  [ -z "$tests" ] || vendor/bin/phpunit --filter "$tests"`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := known(format, formats); err != nil {
				return err
			}
			selection, err := a.impact(cmd.Context(), &of, &changed, path, ignored, whole)
			if err != nil {
				return err
			}
			expression, cannot := selection.Filter()
			err = buffered(a.Stdout, func(out io.Writer) error {
				switch format {
				case formatJSON:
					return asJSON(out, selection)
				case formatFilter:
					if expression != "" {
						_, err := io.WriteString(out, expression+"\n")
						return err
					}
				default:
					a.impactText(out, selection)
				}
				return nil
			})
			if err != nil {
				return err
			}
			if format == formatFilter && cannot != "" {
				a.warn("run every test: " + cannot)
				for _, why := range reasons(selection) {
					a.warn(why)
				}
				return errFound
			}
			if selection.Every {
				return errFound
			}
			return nil
		},
	}
	of.project(cmd)
	changed.flags(cmd)
	cmd.Flags().StringVar(&path, flagReport, "", "the `report` of a run of every test before the change")
	cmd.Flags().StringArrayVar(&ignored, "ignore", nil, "a `file` or directory that no test depends on, which may be given again")
	cmd.Flags().BoolVar(&whole, "whole-files", false, "select also what ran any part of a file that changed, as coverage stitch needs")
	formatFlag(cmd, &format, formats)
	return cmd
}

func (a *App) impact(ctx context.Context, of *chosen, changed *changed, path string, ignored []string, whole bool) (*impact.Selection, error) {
	s, err := a.sides(ctx, of, changed)
	if err != nil {
		return nil, err
	}
	out := func(string) bool { return false }
	if len(ignored) > 0 {
		in, err := a.real(ignored)
		if err != nil {
			return nil, err
		}
		out = in.has
	}
	question := impact.Question{Change: s.Change, Before: s.Before, After: s.After, Project: s.dir, Ignored: out, WholeFiles: whole}
	if path == "" {
		return impact.WithoutReport(ctx, question)
	}
	baseline, err := a.baseline(path, s)
	if err != nil {
		return nil, err
	}
	return impact.Select(ctx, question, baseline)
}

// baseline reads a report of the code before a change.
func (a *App) baseline(path string, s *sides) (*impact.Baseline, error) {
	from, err := os.Open(a.absolute(path))
	if err != nil {
		return nil, err
	}
	baseline, err := impact.Read(from, s.dir, s.Change)
	return baseline, errors.Join(err, from.Close())
}

func reasons(s *impact.Selection) []string {
	why := s.Why
	for _, f := range s.Files {
		if f.Effect == impact.Every {
			why = append(why, f.Path+": "+f.Why)
		}
	}
	return why
}

func (a *App) impactText(out io.Writer, s *impact.Selection) {
	for _, f := range s.Files {
		fmt.Fprintf(out, "%s [%s]: %s\n", a.out.Paint(f.Path, ui.Bold), f.Change, impactOf(f))
		for _, fn := range f.Functions {
			fmt.Fprintf(out, "  lines %d-%d, %s: %d of %s and %d of %s ran, by %s\n", fn.First, fn.Last, fn.Code,
				fn.Ran.Covered, counted(fn.Ran.Total, "line"), fn.Outcomes.Covered, counted(fn.Outcomes.Total, "outcome"), strings.Join(append([]string{counted(fn.Tests, "test")}, fn.Outside...), " and "))
		}
	}
	if s.Uses != nil {
		a.usesText(out, s.Uses)
	}
	if s.Every {
		for _, why := range s.Why {
			fmt.Fprintln(out, why)
		}
		fmt.Fprintln(out, a.out.Paint("run every test", ui.Bold))
		return
	}
	for _, list := range []struct {
		title string
		names []string
	}{{"run all tests of", s.Classes}, {"run", s.Tests}, {"run, but no filter can name", s.Unnamed}} {
		if len(list.names) > 0 {
			a.heading(out, list.title)
		}
		for _, name := range list.names {
			fmt.Fprintf(out, "  %s\n", name)
		}
	}
	fmt.Fprintf(out, "run %s and all tests of %s\n", counted(len(s.Tests)+len(s.Unnamed), "test"), counted(len(s.Classes), "test case"))
}

func impactOf(f impact.File) string {
	switch f.Effect {
	case impact.None:
		return "PHP reads the same as before"
	case impact.Ignored:
		return "ignored"
	case impact.Functions:
		return "only what functions do"
	case impact.WholeFile:
		return "gone, so what ran it and what names it, " + counted(f.Tests, "test")
	case impact.Tests:
		return "has tests"
	case impact.NewFile:
		return "new, " + counted(f.Tests, "test") + " can lead to it"
	case impact.NeverLoaded:
		return "no test ran it"
	case impact.Used:
		return "the report does not have it, " + counted(f.Tests, "test") + " can lead to it"
	case impact.Every:
		return "every test, as " + f.Why
	}
	return f.Effect.String()
}
