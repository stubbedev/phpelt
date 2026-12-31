package impact

import (
	"slices"

	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"
	"github.com/stubbedev/phpkit/token"
)

// suite has the tests that the code after the change has, as every runner of the project finds them.
type suite struct {
	tests []tests.Test
	at    map[tests.ID]int
	// near has the tests that a file has something for, and based those that a class gives their object,
	// by its name in lower case.
	near, based map[string][]int
	unread      map[string][]tests.Part
	runners     []tests.Runner
}

func suiteOf(s *session.Session) (*suite, error) {
	all := &suite{at: map[tests.ID]int{}, near: map[string][]int{}, based: map[string][]int{}, unread: map[string][]tests.Part{}}
	hooks := map[string][]string{}
	err := s.Tests(func(runner tests.Runner, found tests.Table) {
		all.runners = append(all.runners, runner)
		for _, hook := range found.Hooks {
			hooks[hook.Class] = append(hooks[hook.Class], hook.File)
		}
		for _, test := range found.Tests {
			if _, twice := all.at[test.Whole()]; !twice {
				all.at[test.Whole()] = len(all.tests)
				all.tests = append(all.tests, test)
			}
		}
		for _, unread := range found.Unread {
			all.unread[unread.File] = append(all.unread[unread.File], unread.Part)
		}
	})
	for i, test := range all.tests {
		files := append([]string{test.File}, hooks[test.Class]...)
		for _, data := range test.Data {
			files = append(files, data.File)
		}
		slices.Sort(files)
		for _, file := range slices.Compact(files) {
			all.near[file] = append(all.near[file], i)
		}
		base := token.ToLowerASCII(test.Base)
		all.based[base] = append(all.based[base], i)
	}
	return all, err
}

// id reads the name that a test has in a report.
func (s *suite) id(written string) (tests.ID, bool) {
	for _, runner := range s.runners {
		if id, ok := runner.Read(written); ok {
			return id.Whole(), true
		}
	}
	return tests.ID{}, false
}

// of gives the tests that some code is part of: the test that it is, else all that its file has
// something for.
func (s *suite) of(code session.Code) (found []int) {
	near := s.near[code.Path]
	switch code.Symbol.Kind {
	case session.SymbolMethod:
		for _, i := range near {
			test := s.tests[i]
			if test.Kind == tests.KindMethod && test.File == code.Path && token.EqualFoldASCII(test.Name, code.Symbol.Name) {
				found = append(found, i)
			}
		}
		if found != nil {
			return found
		}
	case session.SymbolClass:
		return slices.Concat(near, s.based[token.ToLowerASCII(code.Symbol.Name)])
	}
	return near
}

// declares tells whether a file has tests of its own.
func (s *suite) declares(path string) bool {
	return slices.ContainsFunc(s.near[path], func(i int) bool { return s.tests[i].File == path })
}

// unnamed tells whether a file has a test whose name or object is not known.
func (s *suite) unnamed(path string) bool {
	return slices.Contains(s.unread[path], tests.PartName) || slices.Contains(s.unread[path], tests.PartBase)
}

// needy gives a file with a selected test of which it is not known which others it needs.
func (s *suite) needy(selected func(test int) bool) (path string, is bool) {
	for i, test := range s.tests {
		if slices.Contains(s.unread[test.File], tests.PartNeed) && selected(i) {
			return test.File, true
		}
	}
	return "", false
}
