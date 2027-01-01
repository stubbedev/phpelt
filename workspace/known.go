package workspace

import (
	"context"

	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/session"
)

// Answers is what a project tells of its code and of what uses it.
type Answers interface {
	Files() []string
	Read(use func(session.Declarations))
	Source(path string) (string, error)
	Lines(path string) (ast.Lines, error)
	CodeAt(path string, offset uint32) (session.Code, error)
	Declaration(of session.Symbol) (session.Location, bool)
	Whole(of session.Symbol) (session.Location, bool)
	In(path string) []session.Code
	To(ctx context.Context, limit session.Limit, of ...session.Code) (session.Callers, error)
}

// Known is a project of which it is known what uses what: one that is Opened, or that was and is as it was then.
type Known struct {
	Layout
	Answers
}

// ReadFile gives the source of a file as the project has it, or as it is on disk.
func (k *Known) ReadFile(path string) (string, error) { return k.readFile(k.Source, path) }

// ReadFile gives the source of a file as the project has it, or as it is on disk.
func (o *Opened) ReadFile(path string) (string, error) { return o.readFile(o.Source, path) }

func (l *Layout) readFile(has func(path string) (string, error), path string) (string, error) {
	if src, err := has(path); err == nil {
		return src, nil
	}
	return hostfs.ReadString(l.Root.Host.FS, path)
}
