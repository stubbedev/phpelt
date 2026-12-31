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

// ErrNoRunner is that a project has nothing that runs tests.
var ErrNoRunner = errors.New("no runner of tests is installed in the project")

// Everything gives the commands that run every test of a project.
func Everything(project *workspace.Opened) (*Plan, error) {
	all, err := suiteOf(project.Session)
	if err != nil {
		return nil, err
	}
	return all.everything(project.Autoload.Layout())
}

// Caches gives the files and directories in which the runners of a project keep what came of the last run.
func Caches(project *workspace.Opened) ([]string, error) {
	all, err := suiteOf(project.Session)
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
	p := &planner{Plan: newPlan(), layout: project.Autoload.Layout()}
	if s.suite == nil {
		return &p.Plan, nil
	}
	chosen := make([][]tests.Choice, len(s.suite.runners))
	for i, test := range s.suite.tests {
		if !s.chosen[i] {
			continue
		}
		by := s.suite.running(i, s.known[i])
		if by == nil {
			p.Outside = append(p.Outside, p.shown(test.In))
		}
		for _, runner := range by {
			chosen[runner] = append(chosen[runner], test.Choice())
		}
	}
	for i, some := range chosen {
		if err := p.only(&s.suite.runners[i], some); err != nil {
			return nil, err
		}
	}
	if slices.ContainsFunc(s.Files, func(f File) bool { return f.Effect != None && f.Effect != Ignored }) {
		for i := range s.suite.runners {
			p.blind(s.suite, i)
		}
	}
	for _, list := range []*[]string{&p.Widened, &p.Outside} {
		slices.Sort(*list)
		*list = slices.Compact(*list)
	}
	return &p.Plan, nil
}

func newPlan() Plan { return Plan{Commands: [][]string{}, Widened: []string{}, Outside: []string{}} }

type planner struct {
	Plan
	layout composer.Layout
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

func (s *suite) everything(project composer.Layout) (*Plan, error) {
	p := &planner{Plan: newPlan(), layout: project}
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
		return below
	}
	return path
}
