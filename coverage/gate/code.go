package gate

import (
	"fmt"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/branches/paths"
	"github.com/stubbedev/phpkit/branches/ruledout"
	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Declarations looks up what a project and PHP declare, as session.Declarations does.
type Declarations interface {
	paths.Declarations
	Constant(name string) (codex.Constant, bool)
}

// Code is a file as it is now, with what phpkit says of it.
type Code struct {
	compiled.Source
	known    Declarations
	compiled compiled.Code
	called   []compiled.Called
	lines    ast.Lines
	owners   []uint32
	// members are what each unit belongs to, where the project has the file.
	members []session.Code
	// typed tells whether the types of the file are known. Without them nothing is ruled out.
	typed     bool
	result    analyzer.Result
	ruled     map[uint32]ruledout.Outcome
	unreached []ruledout.Lines
}

// Parsed gives code of which the types are not known.
func Parsed(source compiled.Source, known Declarations) *Code {
	c := &Code{Source: source, known: known, compiled: compiled.Read(source, known), lines: ast.NewLines(source.Text)}
	c.called = c.compiled.Called(source)
	c.owners = c.ownersOf()
	return c
}

// Analyzed gives code with what an analyzer that proves tells of it.
func Analyzed(source compiled.Source, known Declarations, scan *codex.File, result analyzer.Result) *Code {
	c := Parsed(source, known)
	c.typed, c.result = true, result
	c.ruled = map[uint32]ruledout.Outcome{}
	for _, one := range ruledout.Find(c.Branches, c.Tree, result) {
		c.ruled[one.Outcome] = one
	}
	c.unreached = ruledout.FindLines(c.Branches, c.Tree, c.Text, result)
	for _, of := range c.called {
		c.members = append(c.members, session.CodeAt(scan, of.Declared.Start))
	}
	return c
}

func (c *Code) line(offset uint32) uint32 {
	line, _ := c.lines.Position(offset)
	return uint32(line) + 1
}

// ends gives the last line of a span.
func (c *Code) ends(span ast.Span) uint32 { return c.line(max(span.End, 1) - 1) }

func (c *Code) span(of ast.Span) report.Span {
	line, column := c.lines.Position(of.Start)
	endLine, endColumn := c.lines.Position(of.End)
	return report.Span{StartLine: uint32(line) + 1, StartColumn: uint32(column) + 1, EndLine: uint32(endLine) + 1, EndColumn: uint32(endColumn) + 1}
}

// owner gives the innermost unit that is on a line, the last one where there are several.
func (c *Code) owner(line uint32) int {
	if int(line) >= len(c.owners) {
		return 0
	}
	return int(c.owners[line])
}

// ownersOf gives the owner of each line. Units come after those that they are in.
func (c *Code) ownersOf() []uint32 {
	owners := make([]uint32, len(c.lines)+1)
	for i, unit := range c.Branches.Units {
		for line := c.line(unit.Span.Start); i > 0 && line <= c.ends(unit.Span); line++ {
			owners[line] = uint32(i)
		}
	}
	return owners
}

var keyKinds = [...]report.KeyKind{
	branches.UnitFile: report.MainKey, branches.UnitFunction: report.FunctionKey, branches.UnitMethod: report.MethodKey,
	branches.UnitHook: report.HookKey, branches.UnitClosure: report.ClosureKey, branches.UnitArrowFunction: report.ClosureKey,
}

func (c *Code) key(path string, unit int) (report.Key, error) {
	of := c.called[unit]
	key, err := report.KeyOf(path, report.Named{
		Kind: keyKinds[c.Branches.Units[unit].Kind], Class: of.Class, Made: report.Lines(of.Made), Name: of.Name, Hook: of.Hook, At: report.Lines(of.At),
	})
	if err != nil {
		return key, fmt.Errorf("naming the code at line %d of %s: %w", of.At.First, path, err)
	}
	return key, nil
}

// typeOf gives the type of a node as text.
func (c *Code) typeOf(node ast.NodeID) string { return c.result.TypeOf(node).String() }
