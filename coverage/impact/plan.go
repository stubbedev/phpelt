package impact

import (
	"errors"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/workspace"
)

// Plan is how the runners of a project run some of its tests.
type Plan struct {
	// Commands are to run one after the other in the directory of the project, each a program with its arguments.
	Commands [][]string `json:"commands"`
	// Blind are commands as well: those of runners of which no test is found, so that all of theirs run.
	Blind [][]string `json:"blind,omitzero"`
	// Widened are files of which every test runs, as the runner cannot be told to run only what is selected.
	Widened []string `json:"widened"`
	// Outside are files with tests that are selected and do not run: the report does not have them, and they are
	// in no suite that a run of every test has.
	Outside []string `json:"outside"`
}

// ErrNoTests is that a project has none of the tests that are to run.
var ErrNoTests = errors.New("the project has no such tests")

// ErrNoRunner is that a project has nothing that runs tests.
var ErrNoRunner = errors.New("no runner of tests is installed in the project")

// Everything gives the commands that run every test of a project.
func Everything(project *workspace.Opened) (*Plan, error) {
	all, err := suiteOf(project.Tests)
	if err != nil {
		return nil, err
	}
	return all.everything(newPlanner(project))
}

// Caches gives the files and directories in which the runners of a project keep what came of the last run.
func Caches(project *workspace.Opened) ([]string, error) {
	all, err := suiteOf(project.Tests)
	if err != nil {
		return nil, err
	}
	return all.cached, nil
}

// Plan gives the commands that run the selected tests, in a project that is as after the change.
func (s *Selection) Plan(project *workspace.Opened) (*Plan, error) {
	if s.Every {
		return Everything(project)
	}
	p := newPlanner(project)
	if s.suite == nil {
		return &p.Plan, nil
	}
	err := p.some(s.suite, func(i int) (wanted, bool) {
		return wanted{s.suite.tests[i].Choice(), s.known[i]}, s.chosen[i]
	})
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(s.Files, func(f File) bool { return f.Effect != None && f.Effect != Ignored }) {
		for i := range s.suite.runners {
			p.blind(s.suite, i)
		}
	}
	return &p.Plan, nil
}

// In gives the commands that run a test of a file, all of a class where it has no name, or all of the file where it
// has no class either. They run also where no suite has them.
func In(project *workspace.Opened, path string, test tests.ID) (*Plan, error) {
	one, ok := tests.Choose(path, test)
	if !ok {
		return nil, ErrNoTests
	}
	all, err := suiteOf(func(use func(tests.Runner, tests.Table)) error { return project.TestsIn(path, use) })
	if err != nil {
		return nil, err
	}
	return all.asked(project, func(i int) (tests.Choice, bool) {
		t := &all.tests[i]
		return one, (test.Class == "" || t.Class == test.Class) && (test.Name == "" || t.Name == test.Name)
	})
}

// Named gives the commands that run the tests which a report has by some names.
func Named(project *workspace.Opened, names []string) (*Plan, error) {
	all, err := suiteOf(project.Tests)
	if err != nil {
		return nil, err
	}
	are := map[int]bool{}
	for _, name := range names {
		if id, ok := all.id(name); ok {
			if at, there := all.at[id]; there {
				are[at] = true
			}
		}
	}
	return all.asked(project, func(i int) (tests.Choice, bool) { return all.tests[i].Choice(), are[i] })
}

// asked gives the commands for tests that somebody asks for, which run wherever they are.
func (s *suite) asked(project *workspace.Opened, want func(test int) (tests.Choice, bool)) (*Plan, error) {
	p := newPlanner(project)
	err := p.some(s, func(i int) (wanted, bool) {
		choice, is := want(i)
		return wanted{choice, true}, is
	})
	if err == nil && len(p.Commands) == 0 {
		err = ErrNoTests
	}
	return &p.Plan, err
}

// Notes tells what else runs than what was selected, and what does not.
func (p *Plan) Notes() []string {
	var notes []string
	for _, command := range p.Blind {
		notes = append(notes, "every test runs that "+command[0]+" has, as none of them is found")
	}
	for _, path := range p.Widened {
		notes = append(notes, "every test of "+path+" runs, as its runner cannot be told to run only some")
	}
	for _, path := range p.Outside {
		notes = append(notes, "the tests of "+path+" do not run, as no suite has them")
	}
	return notes
}

// All gives the commands with those that are blind.
func (p *Plan) All() [][]string { return slices.Concat(p.Commands, p.Blind) }

type planner struct {
	Plan
	layout composer.Layout
}

func newPlanner(project *workspace.Opened) *planner {
	return &planner{Plan{Commands: [][]string{}, Widened: []string{}, Outside: []string{}}, project.Autoload.Layout()}
}

// wanted is how a test is told to its runner, and whether it is known to run.
type wanted struct {
	tests.Choice
	known bool
}

// some adds the commands for the tests that are wanted, by where the suite has them.
func (p *planner) some(s *suite, want func(test int) (wanted, bool)) error {
	chosen := make([][]tests.Choice, len(s.runners))
	for i, test := range s.tests {
		one, is := want(i)
		if !is {
			continue
		}
		by := s.running(i, one.known)
		if by == nil {
			p.Outside = append(p.Outside, p.shown(test.In))
		}
		for _, runner := range by {
			if of := chosen[runner]; len(of) == 0 || of[len(of)-1] != one.Choice {
				chosen[runner] = append(of, one.Choice)
			}
		}
	}
	for i, some := range chosen {
		if err := p.only(&s.runners[i], some); err != nil {
			return err
		}
	}
	for _, list := range []*[]string{&p.Widened, &p.Outside} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	return nil
}

// running gives the runners that run a test: of those that find it, the ones that have it in a suite, or else
// the ones whose suites are not known. A test that is known to run has all of them where it is in no suite.
func (s *suite) running(test int, known bool) []int {
	file := s.tests[test].In
	var has, may []int
	for _, i := range s.by[test] {
		switch r := &s.runners[i]; {
		case r.runs(file):
			has = append(has, i)
		case len(r.suites) == 0:
			may = append(may, i)
		}
	}
	switch {
	case has != nil:
		return has
	case may == nil && known:
		return s.by[test]
	}
	return may
}

func (s *suite) everything(p *planner) (*Plan, error) {
	used := make([]bool, len(s.runners))
	for i := range s.tests {
		for _, runner := range s.running(i, false) {
			used[runner] = true
		}
	}
	for i := range s.runners {
		// What is not read of the tests may be one that only this runner has.
		if used[i] = used[i] || s.runners[i].unread; used[i] {
			used[s.instead(i)] = true
		}
	}
	for i := range s.runners {
		if used[i] && s.instead(i) == i {
			all, _ := s.runners[i].All()
			p.Commands = append(p.Commands, p.line(all))
			continue
		}
		p.blind(s, i)
	}
	if len(p.Commands)+len(p.Blind) == 0 {
		return nil, ErrNoRunner
	}
	return &p.Plan, nil
}

// instead gives the runner that runs every test of another one with its own, or that itself where there is none.
func (s *suite) instead(of int) int {
	its, _ := s.runners[of].All()
	if at := slices.IndexFunc(s.runners, func(r runner) bool {
		_, besides := r.All()
		return slices.Contains(besides, its.Binary)
	}); at >= 0 {
		return at
	}
	return of
}

// blind adds the command of a runner where neither it finds a test nor one that shares its tests does.
func (p *planner) blind(s *suite, i int) {
	for j := range s.runners {
		if s.runners[j].finds && (j == i || s.instead(j) == i || s.instead(i) == j) {
			return
		}
	}
	if s.instead(i) == i {
		all, _ := s.runners[i].All()
		p.Blind = append(p.Blind, p.line(all))
	}
}

// only adds the commands for some tests. Where the runner cannot be told to run one of them alone, every test
// of its file runs, and every test of all where it cannot be told that either.
func (p *planner) only(by *runner, some []tests.Choice) error {
	if len(some) == 0 {
		return nil
	}
	commands, err := by.Only(some)
	if errors.Is(err, tests.ErrInexact) {
		wider := make([]tests.Choice, len(some))
		for i, one := range some {
			wider[i] = one
			if _, err := by.Only(some[i : i+1]); errors.Is(err, tests.ErrInexact) {
				wider[i], _ = tests.Choose(one.File(), tests.ID{})
				p.Widened = append(p.Widened, p.shown(one.File()))
			}
		}
		commands, err = by.Only(wider)
	}
	if errors.Is(err, tests.ErrInexact) {
		all, _ := by.All()
		commands, err = []tests.Command{all}, nil
		for _, one := range some {
			p.Widened = append(p.Widened, p.shown(one.File()))
		}
	}
	for _, command := range commands {
		p.Commands = append(p.Commands, p.line(command))
	}
	return err
}

func (p *planner) line(command tests.Command) []string {
	return append([]string{p.shown(filepath.Join(p.layout.BinDir, command.Binary))}, command.Args...)
}

// shown gives a path from the project, or as it is where it is not below that.
func (p *planner) shown(path string) string {
	if below, is := hostfs.Within(p.layout.Dir, path); is {
		path = below
	}
	return filepath.ToSlash(path)
}
