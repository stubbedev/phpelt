package impact

import (
	"regexp"
	"slices"
	"strings"
)

// longest is how long a filter may be: PCRE refuses to compile much more, and a command line has an
// end as well.
const longest = 24 << 10

// Filter gives the expression that has PHPUnit, Pest and paratest run the selected tests with their option
// --filter, and is empty where there are none. It cannot be told where every test is to run, a test has no name
// that they take, or there are too many.
func (s *Selection) Filter() (expression, cannot string) {
	switch {
	case s.Every:
		return "", "every test has to run"
	case len(s.Unnamed) > 0:
		return "", "no filter names " + s.Unnamed[0]
	case len(s.Tests)+len(s.Classes) == 0:
		return "", ""
	}
	type class struct {
		name  string
		tests []string
	}
	var all []class
	for _, test := range s.Tests {
		name, test, _ := strings.Cut(test, scope)
		if len(all) == 0 || all[len(all)-1].name != name {
			all = append(all, class{name: name})
		}
		all[len(all)-1].tests = append(all[len(all)-1].tests, regexp.QuoteMeta(test))
	}
	for _, name := range s.Classes {
		all = append(all, class{name: name})
	}
	slices.SortFunc(all, func(x, y class) int { return strings.Compare(x.name, y.name) })
	written := func(methods bool) string {
		parts := make([]string, len(all))
		for i, c := range all {
			parts[i] = regexp.QuoteMeta(c.name) + scope
			if methods && len(c.tests) > 0 {
				parts[i] += "(?:" + strings.Join(c.tests, "|") + ")(?: |$)"
			}
		}
		return "/^(?:" + strings.Join(parts, "|") + ")/i"
	}
	for _, methods := range []bool{true, false} {
		if expression = written(methods); len(expression) <= longest {
			return expression, ""
		}
	}
	return "", "the names of the selected tests are too long for a filter"
}
