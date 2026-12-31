package convert

import (
	"fmt"
	"slices"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Suite are the tests of a project that one runner finds.
type Suite struct {
	Runner tests.Runner
	tests.Table
}

// Targets has what the tests of a report count for, by the code that each names.
type Targets struct {
	tests report.Tests
	// scopes are those of the tests, by their place in the report.
	scopes []codecoverage.Scope
	scoper *codecoverage.Scoper
	strict bool
}

// Target finds what each test of a report names. The tests are those of the project as it is now,
// and a test that none of them is makes an error.
func Target(of report.Tests, suites []Suite, project session.Declarations, disk codecoverage.Disk, release codecoverage.Release) (*Targets, error) {
	t := &Targets{tests: of, scopes: make([]codecoverage.Scope, len(of.Names())), scoper: codecoverage.NewScoper(project, disk, release)}
	known := make([]map[tests.ID]*tests.Test, len(suites))
	for i := range suites {
		known[i] = make(map[tests.ID]*tests.Test, len(suites[i].Tests))
		for at := range suites[i].Tests {
			test := &suites[i].Tests[at]
			known[i][test.Whole()] = test
		}
	}
	for at, subject := range of.Names() {
		test, suite, err := find(subject.Name, suites, known)
		if err != nil {
			return nil, err
		}
		if test == nil {
			continue
		}
		if class, ok := project.Class(test.Class); ok {
			declared := class.Decl().File().Path()
			if slices.ContainsFunc(suite.Unread, func(u tests.Unread) bool { return u.Part == tests.PartTarget && u.File == declared }) {
				return nil, fmt.Errorf("only running %s tells what %s covers", declared, subject.Name)
			}
		}
		if t.scopes[at], err = t.scoper.Of(test); err != nil {
			return nil, fmt.Errorf("%s: %w", subject.Name, err)
		}
	}
	return t, nil
}

// find gives a test of the project by its name in a report, or none for a file that is run as a test,
// which names no code.
func find(name string, suites []Suite, known []map[tests.ID]*tests.Test) (*tests.Test, *Suite, error) {
	named := false
	for i := range suites {
		id, is := suites[i].Runner.Read(name)
		if !is {
			continue
		}
		named = true
		if test := known[i][id.Whole()]; test != nil {
			return test, &suites[i], nil
		}
	}
	if named || len(suites) == 0 {
		return nil, nil, fmt.Errorf("the project has no test %s, so what it covers is not known", name)
	}
	return nil, nil, nil
}

// counts tells whether a line counts for what ran it. For what is no test all does.
func (t *Targets) counts(ran uint32, path string, line uint32) bool {
	return int(ran) >= len(t.scopes) || t.scopes[ran].Counts(path, line)
}

// Refuse leaves out the tests that ran code which they do not name, as PHPUnit does when it is
// strict. It reads a report of the same run as the one to convert.
func (t *Targets) Refuse(from *report.Reader, with Options) error {
	t.strict = true
	with.Targets, with.Wanted = nil, nil
	c := &conversion{with, from.Header()}
	unnamed := make([]map[string]struct{}, len(t.scopes))
	err := report.Each(from, func(f *report.File, p *found) error {
		p.disk = c.header.Base.Disk(f.Path())
		if p.counted = c.wants(f, p.disk) && len(f.Lines()) > 0; !p.counted {
			return nil
		}
		return c.measure(f, p)
	}, func(p *found) error {
		if !p.counted {
			return nil
		}
		for _, line := range p.measured.lines {
			for _, test := range line.hits {
				code, is, err := t.scoper.Unnamed(&t.scopes[test], p.disk, line.number)
				if err != nil {
					return err
				}
				if !is {
					continue
				}
				if unnamed[test] == nil {
					unnamed[test] = map[string]struct{}{}
				}
				unnamed[test][code] = struct{}{}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for test, code := range unnamed {
		if len(code) > 0 {
			t.scopes[test].Refuse(code)
		}
	}
	return nil
}

func (t *Targets) isStrict() bool { return t != nil && t.strict }

// Notices gives what PHPUnit says of the tests that name code which is not there or run other code.
func (t *Targets) Notices(warn func(text string)) {
	for test := range t.scopes {
		for _, notice := range t.scopes[test].Notices {
			warn(t.tests.At(uint32(test)).Name + ": " + notice)
		}
	}
}
