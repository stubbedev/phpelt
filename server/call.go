package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// errModified is given when a document changed since it was asked about.
var errModified = errors.New("the document changed meanwhile")

// call sees the documents and projects as they were when a request came.
type call struct {
	*Server
	documents document.Open
	taken     map[*workspace.Project]uint64
	settings  Settings
}

func (s *Server) call() *call {
	s.lock.Lock()
	c := &call{Server: s, documents: s.open, settings: s.settings}
	work := s.work
	s.lock.Unlock()
	if work != nil {
		c.taken = map[*workspace.Project]uint64{}
		for _, p := range work.Projects() {
			c.taken[p] = p.Taken()
		}
	}
	return c
}

// view is a project as a request sees it.
type view struct {
	*call
	*workspace.Opened
	project *workspace.Project
	applied uint64
	// byPath has the open documents of the project by the path that it knows them by: the cells of
	// a notebook, and else one for each path.
	byPath map[string][]*document.Document
}

func (c *call) view(ctx context.Context, p *workspace.Project) (*view, error) {
	open, applied, err := p.At(ctx, c.taken[p])
	if err != nil {
		return nil, err
	}
	v := &view{call: c, Opened: open, project: p, applied: applied, byPath: map[string][]*document.Document{}}
	for _, d := range c.documents {
		if d.Read() && c.projectOf(d.Path) == p {
			path := open.Autoload.Physical(d.Path)
			v.byPath[path] = append(v.byPath[path], d)
		}
	}
	return v, nil
}

// stable gives an error when the project changed since the view of it was made.
func (v *view) stable() error {
	if v.project.Applied() != v.applied {
		return errModified
	}
	return nil
}

// uri gives how the client knows a file of the project.
func (v *view) uri(path string) protocol.DocumentURI {
	if open := v.byPath[path]; len(open) == 1 && !open[0].Cell {
		return open[0].URI
	}
	return v.uriOf(path)
}

// part is what the client knows by one name of a file: all of it, or a cell of a notebook.
type part struct {
	document.Text
	uri     protocol.DocumentURI
	version *int32
}

// parts gives those of a file, as the client has them when it is open.
func (v *view) parts(path string) ([]part, error) {
	if open := v.byPath[path]; len(open) > 0 {
		out := make([]part, len(open))
		for i, d := range open {
			out[i] = part{d.Whole, d.URI, &d.Version}
		}
		return out, nil
	}
	src, err := v.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if v.mirror != "" && document.Virtual(path) {
		if err := v.mirror.write(path, src); err != nil {
			return nil, err
		}
	}
	return []part{{document.NewText(src, v.client.encoding), v.uriOf(path), nil}}, nil
}

// place is a file that a request is about.
type place struct {
	*view
	document.Text
	path string
	uri  protocol.DocumentURI
	// alone is the text without the other cells of a notebook.
	alone document.Text
	cell  bool
}

// at gives the place of a document, and an error if the project has another version of it.
func (c *call) at(ctx context.Context, uri protocol.DocumentURI) (*place, error) {
	d, open := c.documents[uri]
	path := c.pathOf(uri)
	if open {
		path = d.Path
	}
	v, err := c.view(ctx, c.projectOf(path))
	if err != nil {
		return nil, err
	}
	if !document.Virtual(path) {
		path = v.Autoload.Physical(path)
	}
	if open {
		return v.of(d, path)
	}
	parts, err := v.parts(path)
	if err != nil {
		return nil, err
	}
	return v.checked(&place{view: v, Text: parts[0].Text, path: path, uri: uri, alone: parts[0].Text})
}

// of gives the place of an open document.
func (v *view) of(d *document.Document, path string) (*place, error) {
	return v.checked(&place{view: v, Text: d.Whole, path: path, uri: d.URI, alone: d.Text, cell: d.Cell})
}

func (v *view) checked(p *place) (*place, error) {
	if src, err := v.Source(p.path); err == nil && src != p.Src {
		return nil, fmt.Errorf("%s: %w", p.uri, errModified)
	}
	return p, nil
}

// projectOf gives the project of a file. One that PHP itself declares is in every project.
func (c *call) projectOf(path string) *workspace.Project {
	if projects := c.work.Projects(); document.Virtual(path) && len(projects) > 0 {
		return projects[0]
	}
	return c.work.Of(path)
}

// inspect gives what the analyzer finds in the file.
func (p *place) inspect() (session.Inspection, error) {
	seen, err := p.Inspect(p.path)
	if err == nil && seen.Src != p.Src {
		return seen, fmt.Errorf("%s: %w", p.uri, errModified)
	}
	return seen, err
}

// readFile gives a file as it is on disk.
func (s *Server) readFile(path string) (string, error) { return hostfs.ReadString(s.host.FS, path) }
