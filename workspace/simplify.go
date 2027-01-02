package workspace

import (
	"slices"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/refactor"
	"github.com/stubbedev/phpkit/session"
)

// Simpler gives what some refactorings write simpler in a part of a file, without touching another one. The file is as
// InspectUses found it.
func (o *Opened) Simpler(path string, seen session.Inspection, within ast.Span, rules refactor.RuleSet) []refactor.Refactoring {
	return slices.DeleteFunc(refactor.In(o.Session, path, seen, within, rules), func(r refactor.Refactoring) bool {
		return len(r.Files) > 0 || len(r.Edits) != 1 || len(r.Edits[path]) == 0
	})
}
