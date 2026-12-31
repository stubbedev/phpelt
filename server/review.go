package server

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/review"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	commandUses   = "phpelt.uses"
	commandGraph  = "phpelt.graph"
	commandImpact = "phpelt.impact"
)

// reviewed is what the commands for a review take. URI is that of a file or directory of the project.
type reviewed struct {
	URI protocol.DocumentURI `json:"uri"`
	// Names are members as code names them, and Position one in the file. Without both it is what changed.
	Names    []string           `json:"names,omitzero"`
	Position *protocol.Position `json:"position,omitzero"`
	// Depth is how many uses to follow one after the other, or 0 for all.
	Depth uint `json:"depth,omitzero"`
	// Base is the revision of git that the change begins at, or empty for the last commit.
	Base string `json:"base,omitzero"`
	// Report is the path of a report of the code before the change.
	Report string `json:"report,omitzero"`
	// Ignored are files and directories that no test depends on, below the project.
	Ignored []string `json:"ignored,omitzero"`
}

// asking gives what a command is asked with the project as the client has it.
func (c *call) asking(ctx context.Context, given []protocol.LSPAny) (of reviewed, v *view, err error) {
	if of, err = argument[reviewed](given); err != nil {
		return of, nil, err
	}
	v, err = c.view(ctx, c.projectOf(c.pathOf(of.URI)))
	return of, v, err
}

// changed gives what differs from a revision, with what is not saved, and the project before that.
func (v *view) changed(ctx context.Context, of reviewed) (*change.Change, func() (*workspace.Opened, error), error) {
	unsaved := map[string]string{}
	for path, open := range v.byPath {
		if !document.Virtual(path) {
			unsaved[path] = open[0].Whole.Src
		}
	}
	differs, err := change.FromGit(ctx, v.host.FS, v.Root.Dir, change.Revisions{Base: of.Base}, unsaved)
	if err != nil {
		return nil, nil, err
	}
	return differs, v.before(differs), nil
}

// before opens the project as it was before a change, once.
func (v *view) before(differs *change.Change) func() (*workspace.Opened, error) {
	return sync.OnceValues(func() (*workspace.Opened, error) {
		host := v.host
		host.FS = differs.Before()
		l, err := workspace.Read(host, v.Root.Dir, v.Options)
		if err != nil {
			return nil, err
		}
		return l.Open()
	})
}

func (v *view) now() (*workspace.Opened, error) { return v.Opened, nil }

// findUses gives what uses some members or what changed.
func findUses(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	of, v, err := c.asking(ctx, given)
	if err != nil {
		return nil, err
	}
	codes, err := review.Find(v.Known(v.Graph()), v.Root.Dir, of.Names)
	if err != nil {
		return nil, err
	}
	if of.Position != nil {
		p, err := c.at(ctx, of.URI)
		if err != nil {
			return nil, err
		}
		code, err := p.CodeAt(p.path, p.Offset(*of.Position))
		if err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	var found *review.Uses
	if len(codes) > 0 {
		found, err = v.usesOf(ctx, codes, int(of.Depth))
	} else {
		found, err = v.usesOfChange(ctx, of)
	}
	return found, errors.Join(err, v.stable())
}

func (v *view) usesOf(ctx context.Context, codes []session.Code, depth int) (*review.Uses, error) {
	known := v.Known(v.Graph())
	asked, err := review.Named(known, codes)
	if err != nil {
		return nil, err
	}
	return review.Of(ctx, known, asked, depth)
}

func (v *view) usesOfChange(ctx context.Context, of reviewed) (*review.Uses, error) {
	differs, before, err := v.changed(ctx, of)
	if err != nil {
		return nil, err
	}
	return review.OfChange(ctx, before, v.now, differs, int(of.Depth))
}

// baseline reads the report that a command names, below the project.
func (v *view) baseline(path string, of *change.Change) (baseline *impact.Baseline, err error) {
	err = v.report(path, func(from io.Reader) error {
		baseline, err = impact.Read(from, v.Root.Dir, of)
		return err
	})
	return baseline, err
}

func (v *view) report(path string, use func(from io.Reader) error) error {
	if !filepath.IsAbs(path) {
		path = filepath.Join(v.Root.Dir, path)
	}
	from, err := os.Open(path) //nolint:gosec // The client names a report of its project.
	if err != nil {
		return err
	}
	return errors.Join(use(from), from.Close())
}

// drawChange gives what changed with what leads to it, before and after.
func drawChange(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	of, v, err := c.asking(ctx, given)
	if err != nil {
		return nil, err
	}
	differs, open, err := v.changed(ctx, of)
	if err != nil {
		return nil, err
	}
	before, err := open()
	if err != nil {
		return nil, err
	}
	found, err := review.Draw(ctx, before, v.Opened, differs, int(of.Depth))
	if err := errors.Join(err, v.stable()); err != nil {
		return nil, err
	}
	if of.Report != "" {
		if err := v.report(of.Report, func(from io.Reader) error { return impact.Test(found, from, v.Root.Dir, differs) }); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// selection is that of the tests, with the filter that runs them where there is one.
type selection struct {
	*impact.Selection
	Filter string `json:"filter"`
}

// selectTests gives the tests that what changed can reach.
func selectTests(ctx context.Context, c *call, given []protocol.LSPAny) (any, error) {
	of, v, err := c.asking(ctx, given)
	if err != nil {
		return nil, err
	}
	differs, before, err := v.changed(ctx, of)
	if err != nil {
		return nil, err
	}
	question := impact.Question{Change: differs, Before: before, After: v.now, Project: v.Root.Dir, Ignored: change.Below(v.Root.Dir, of.Ignored)}
	var found *impact.Selection
	if of.Report == "" {
		found, err = impact.WithoutReport(ctx, question)
	} else {
		read, failed := v.baseline(of.Report, differs)
		if failed != nil {
			return nil, failed
		}
		found, err = impact.Select(ctx, question, read)
	}
	if err := errors.Join(err, v.stable()); err != nil {
		return nil, err
	}
	filter, _ := found.Filter()
	return selection{found, filter}, nil
}
