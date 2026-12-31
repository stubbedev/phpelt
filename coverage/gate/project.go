package gate

import (
	"fmt"

	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/workspace"
)

// Proven lends use a file that a project has, with what its types rule out.
func Proven(project *workspace.Opened, path string, use func(*Code) error) error {
	seen, err := project.InspectProving(path)
	if err != nil {
		return err
	}
	source := compiled.Source{Tree: seen.Tree, Text: seen.Src, Names: seen.Names, Branches: branches.Find(seen.Tree, seen.Src)}
	project.Read(func(in session.Declarations) { err = use(Analyzed(source, in, seen.Scan, seen.Result)) })
	return err
}

// Untyped lends use a text that a file of a project had, of which no types are known.
func Untyped(project *workspace.Opened, path, src string, use func(*Code) error) error {
	tree, err := project.Templates().Parse(path, src, project.Version)
	if err != nil {
		return fmt.Errorf("reading %s as PHP %s: %w", path, project.Version, err)
	}
	source := compiled.Source{Tree: tree, Text: src, Names: names.Resolve(tree, src), Branches: branches.Find(tree, src)}
	project.Read(func(in session.Declarations) { err = use(Parsed(source, in)) })
	return err
}
