package impact

import (
	"maps"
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
	case len(s.Tests)+len(s.Classes) == 0:
		return "", ""
	}
	byClass := map[string][]string{}
	for _, name := range slices.Concat(s.Classes, s.Tests) {
		id := s.filters[name]
		if id.Class == "" {
			return "", "no filter names " + name
		}
		if had, whole := byClass[id.Class]; id.Name == "" || whole && had == nil {
			byClass[id.Class] = nil
		} else {
			byClass[id.Class] = append(had, quoted(id.Name))
		}
	}
	classes := slices.Sorted(maps.Keys(byClass))
	written := func(methods bool) string {
		parts := make([]string, len(classes))
		for i, class := range classes {
			parts[i] = quoted(class) + scope
			if named := byClass[class]; methods && len(named) > 0 {
				parts[i] += "(?:" + strings.Join(named, "|") + ")(?: |$)"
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

// quoted has PCRE take a text as it is, between slashes.
func quoted(text string) string {
	return strings.ReplaceAll(regexp.QuoteMeta(text), "/", `\/`)
}
