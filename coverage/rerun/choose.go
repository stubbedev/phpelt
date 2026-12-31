// Package rerun runs chosen tests of a project, and brings its report up to date with what they ran.
package rerun

import (
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/workspace"
)

// ErrNoTests is given where the project has none of the tests that are to be run.
var ErrNoTests = errors.New("the project has no such tests")

// Commands are the command lines that run some tests, one after the other in the directory of the project.
type Commands [][]string

// Choice tells which tests of a runner to run.
type Choice func(runner tests.Runner, found tests.Table) []tests.Choice

// Every chooses all tests.
func Every(_ tests.Runner, found tests.Table) []tests.Choice {
	return chosen(found, func(tests.Test) (tests.ID, bool) { return tests.ID{}, true })
}

// Named chooses the tests that reports have by some names.
func Named(names []string) Choice {
	return func(runner tests.Runner, found tests.Table) []tests.Choice {
		wanted := map[tests.ID]bool{}
		for _, name := range names {
			if id, ok := runner.Read(name); ok {
				wanted[id.Whole()] = true
			}
		}
		return chosen(found, func(t tests.Test) (tests.ID, bool) { return t.Whole(), wanted[t.Whole()] })
	}
}

// Selected chooses the tests that a change can reach.
func Selected(s *impact.Selection) Choice {
	if s.Every {
		return Every
	}
	named := Named(s.Tests)
	return func(runner tests.Runner, found tests.Table) []tests.Choice {
		classes := chosen(found, func(t tests.Test) (tests.ID, bool) {
			return tests.ID{Class: t.Class}, slices.Contains(s.Classes, t.Class)
		})
		return append(classes, named(runner, found)...)
	}
}

// chosen gives each choice once, in the order of the tests.
func chosen(found tests.Table, wanted func(tests.Test) (tests.ID, bool)) (all []tests.Choice) {
	seen := map[tests.Choice]bool{}
	for _, t := range found.Tests {
		id, wants := wanted(t)
		if !wants {
			continue
		}
		if one, ok := tests.Choose(t.In, id); ok && !seen[one] {
			seen[one] = true
			all = append(all, one)
		}
	}
	return all
}

// Of gives the commands that run what is chosen of the tests of a project.
func Of(project *workspace.Opened, choose Choice) (Commands, error) {
	return commands(project, project.Tests, choose)
}

// In is Of for the tests of a file.
func In(project *workspace.Opened, path string, choose Choice) (Commands, error) {
	return commands(project, func(use func(tests.Runner, tests.Table)) error { return project.TestsIn(path, use) }, choose)
}

func commands(project *workspace.Opened, each func(func(tests.Runner, tests.Table)) error, choose Choice) (all Commands, err error) {
	var failed error
	err = each(func(runner tests.Runner, found tests.Table) {
		wanted := choose(runner, found)
		if len(wanted) == 0 || failed != nil {
			return
		}
		var only []tests.Command
		if only, failed = runner.Only(wanted); failed != nil {
			return
		}
		for _, command := range only {
			var program string
			if program, failed = exec.LookPath(filepath.Join(project.Autoload.Layout().BinDir, command.Binary)); failed != nil {
				failed = fmt.Errorf("%s is not installed: %w", command.Binary, failed)
				return
			}
			all = append(all, append([]string{program}, command.Args...))
		}
	})
	if err = errors.Join(err, failed); err == nil && len(all) == 0 {
		err = ErrNoTests
	}
	return all, err
}
