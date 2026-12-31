package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	formatFilter   = "filter"
	formatCommands = "commands"
)

func (a *App) coverageImpactCmd() *cobra.Command {
	var of chosen
	var changed changed
	var path, format string
	var ignored []string
	var whole bool
	formats := []string{formatText, formatJSON, formatFilter, formatCommands}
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
paratest take as --filter, and nothing where no test has to run. The commands are those
of the runners in the project, one on each line for a shell in its directory, also where every test runs.
A runner that cannot be told to run a test alone runs all of its file.`,
		Example: `  phpelt coverage impact --report build/coverage.json --base main
  tests=$(phpelt coverage impact --report build/coverage.json -f filter) || tests=/./
  [ -z "$tests" ] || vendor/bin/phpunit --filter "$tests"
  phpelt coverage impact --report build/coverage.json -f commands | sh -e`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := known(format, formats); err != nil {
				return err
			}
			selection, now, err := a.impact(cmd.Context(), &of, &changed, path, ignored, whole)
			if err != nil {
				return err
			}
			if err := a.tellImpact(selection, now, format); err != nil {
				return err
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

// planned is a selection with the commands that run it.
type planned struct {
	*impact.Selection
	*impact.Plan
}

func (a *App) tellImpact(selection *impact.Selection, now func() (*workspace.Opened, error), format string) error {
	plan := func() (*impact.Plan, error) {
		project, err := now()
		if err != nil {
			return nil, err
		}
		plan, err := selection.Plan(project)
		if err == nil {
			a.tellPlan(plan)
		}
		return plan, err
	}
	switch format {
	case formatJSON:
		plan, err := plan()
		if errors.Is(err, impact.ErrNoRunner) {
			a.warn(err.Error())
		} else if err != nil {
			return err
		}
		return files.Buffered(a.Stdout, func(out io.Writer) error { return asJSON(out, planned{selection, plan}) })
	case formatCommands:
		plan, err := plan()
		if err != nil {
			return err
		}
		return files.Buffered(a.Stdout, func(out io.Writer) error {
			for _, command := range slices.Concat(plan.Commands, plan.Blind) {
				fmt.Fprintln(out, shellLine(command))
			}
			return nil
		})
	case formatFilter:
		expression, cannot := selection.Filter()
		if cannot != "" {
			a.warn("run every test: " + cannot)
			for _, why := range reasons(selection) {
				a.warn(why)
			}
			return errFound
		}
		if expression != "" {
			fmt.Fprintln(a.Stdout, expression)
		}
		return nil
	}
	return files.Buffered(a.Stdout, func(out io.Writer) error {
		a.impactText(out, selection)
		return nil
	})
}

// tellPlan warns of what else runs than what was selected.
func (a *App) tellPlan(plan *impact.Plan) {
	for _, command := range plan.Blind {
		a.warn("every test runs that " + command[0] + " has, as none of them is found")
	}
	for _, path := range plan.Widened {
		a.warn("every test of " + path + " runs, as its runner cannot be told to run only some")
	}
	for _, path := range plan.Outside {
		a.warn("the tests of " + path + " do not run, as no suite has them")
	}
}

// impact selects tests, and gives the project as it is after the change.
func (a *App) impact(ctx context.Context, of *chosen, changed *changed, path string, ignored []string, whole bool) (*impact.Selection, func() (*workspace.Opened, error), error) {
	s, err := a.sides(ctx, of, changed)
	if err != nil {
		return nil, nil, err
	}
	out, err := a.below(ignored)
	if err != nil {
		return nil, nil, err
	}
	question := impact.Question{Change: s.Change, Before: s.Before, After: s.After, Project: s.dir, Ignored: out, WholeFiles: whole}
	if path == "" {
		selection, err := impact.WithoutReport(ctx, question)
		return selection, s.After, err
	}
	baseline, err := a.baseline(path, s)
	if err != nil {
		return nil, nil, err
	}
	selection, err := impact.Select(ctx, question, baseline)
	return selection, s.After, err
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
	a.changeText(out, s)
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
	}{{"run all tests of", s.Classes}, {"run", s.Tests}} {
		if len(list.names) > 0 {
			a.heading(out, list.title)
		}
		for _, name := range list.names {
			fmt.Fprintf(out, "  %s\n", name)
		}
	}
	fmt.Fprintf(out, "run %s and all tests of %s\n", counted(len(s.Tests), "test"), counted(len(s.Classes), "test case"))
}

// changeText tells what changed and what uses it.
func (a *App) changeText(out io.Writer, s *impact.Selection) {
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
