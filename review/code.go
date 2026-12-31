// Package review tells what a change of a project reaches: who uses what changed, before and after it.
package review

import (
	"cmp"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/workspace"
)

// KindFile is the kind of the code of a file outside of what it declares.
const KindFile = "file"

// Code is a member of the project, or the code of a file outside of these, by what it is and how
// code names it.
type Code struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

func (c Code) String() string { return c.Kind + " " + c.Name }

func (c Code) compare(other Code) int {
	return cmp.Or(cmp.Compare(c.Name, other.Name), cmp.Compare(c.Kind, other.Kind))
}

// Lines are those of a piece of code, from the first to the last, in a file of the project.
type Lines struct {
	Path  string `json:"path"`
	First int    `json:"first"`
	Last  int    `json:"last"`
}

// Place is a line of a file of the project.
type Place struct {
	Path string `json:"path"`
	Line int    `json:"line"`
}

// project is one version of a project, with its graph and the lines of the files that were looked at.
type project struct {
	*workspace.Known
	own   map[string]struct{}
	lines map[string]ast.Lines
}

func looked(at *workspace.Known) *project {
	p := &project{at, map[string]struct{}{}, map[string]ast.Lines{}}
	for _, path := range at.Files() {
		p.own[path] = struct{}{}
	}
	return p
}

// text gives that of a file as the project has it, which may not be saved.
func (p *project) text(path string) (string, error) {
	if _, own := p.own[path]; own {
		return p.Source(path)
	}
	return p.ReadFile(path)
}

func (p *project) linesOf(path string) (ast.Lines, error) {
	if _, own := p.own[path]; own {
		return p.Lines(path)
	}
	src, err := p.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ast.NewLines(src), nil
}

// shown gives a path as it is below the project.
func (p *project) shown(path string) string {
	if below, err := filepath.Rel(p.Root.Dir, path); err == nil && filepath.IsLocal(below) {
		path = below
	}
	return filepath.ToSlash(path)
}

func (p *project) code(of session.Code) Code {
	if of.Symbol == (session.Symbol{}) {
		return Code{KindFile, p.shown(of.Path)}
	}
	name := of.Symbol.Qualified()
	return Code{of.Symbol.Kind.String(), strings.ReplaceAll(name, of.Path, p.shown(of.Path))}
}

// line gives that of an offset. A file that is not there has none.
func (p *project) line(path string, offset uint32) (int, error) {
	lines, read := p.lines[path]
	if !read {
		var err error
		if lines, err = p.linesOf(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		p.lines[path] = lines
	}
	if lines == nil {
		return 0, nil
	}
	line, _ := lines.Position(offset)
	return line + 1, nil
}

func (p *project) place(at session.Location) (Place, error) {
	line, err := p.line(at.Path, at.Span.Start)
	return Place{p.shown(at.Path), line}, err
}

func (p *project) span(path string, at ast.Span) (Lines, error) {
	first, err := p.line(path, at.Start)
	if err != nil {
		return Lines{}, err
	}
	last, err := p.line(path, at.End)
	return Lines{p.shown(path), first, last}, err
}

// whole gives where code is declared. The code of a file is all of it.
func (p *project) whole(of session.Code) (Lines, error) {
	if of.Symbol != (session.Symbol{}) {
		if at, ok := p.Whole(of.Symbol); ok && at.Path == of.Path {
			return p.span(at.Path, at.Span)
		}
	}
	src, err := p.text(of.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return Lines{Path: p.shown(of.Path)}, nil
	}
	if err != nil {
		return Lines{}, err
	}
	return p.span(of.Path, ast.Span{End: uint32(len(src))})
}

// How is what a change does to a member.
type How uint8

const (
	// Unchanged is of code that the change leaves as it is.
	Unchanged How = iota
	Added
	Removed
	// Redeclared is of what a member declares, and Rewritten of what it does and no more.
	Redeclared
	Rewritten
	// Moved is of a member that only has another name or place.
	Moved
	hows
)

var howTexts = [hows]string{
	Unchanged: "unchanged", Added: "added", Removed: "removed", Redeclared: "signature changed", Rewritten: "body changed", Moved: "moved",
}

func (h How) String() string { return howTexts[h] }

// MarshalText writes it as it is shown.
func (h How) MarshalText() ([]byte, error) { return []byte(h.String()), nil }

func howOf(c changes.Change) How {
	switch {
	case c.Added():
		return Added
	case c.Removed():
		return Removed
	case c.Parts&changes.Signature != 0:
		return Redeclared
	case c.Parts&changes.Body != 0:
		return Rewritten
	}
	return Moved
}

func absolute(dir, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path)
}
