package server

import (
	"context"
	"errors"
	"fmt"

	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpls/document"
	"github.com/stubbedev/phpls/protocol"
	"github.com/stubbedev/phpls/workspace"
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
	// byPath has the open documents of the project by the path that it knows them by.
	byPath map[string]*document.Document
}

func (c *call) view(ctx context.Context, p *workspace.Project) (*view, error) {
	open, applied, err := p.At(ctx, c.taken[p])
	if err != nil {
		return nil, err
	}
	v := &view{call: c, Opened: open, project: p, applied: applied, byPath: map[string]*document.Document{}}
	for _, d := range c.documents {
		if d.PHP() && c.work.Of(d.Path) == p {
			v.byPath[open.Autoload.Physical(d.Path)] = d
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
	if d, ok := v.byPath[path]; ok {
		return d.URI
	}
	return document.URI(path)
}

// text gives the source of a file, as the client has it when it is open.
func (v *view) text(path string) (document.Text, error) {
	if d, ok := v.byPath[path]; ok {
		return d.Text, nil
	}
	src, err := v.ReadFile(path)
	if err != nil {
		return document.Text{}, err
	}
	return document.NewText(src, v.client.encoding), nil
}

// place is a file that a request is about.
type place struct {
	*view
	document.Text
	path string
	uri  protocol.DocumentURI
}

// at gives the place of a document, and an error if the project has another version of it.
func (c *call) at(ctx context.Context, uri protocol.DocumentURI) (*place, error) {
	path := document.Path(uri)
	v, err := c.view(ctx, c.projectOf(path))
	if err != nil {
		return nil, err
	}
	if !document.Virtual(path) {
		path = v.Autoload.Physical(path)
	}
	text, err := v.text(path)
	if err != nil {
		return nil, err
	}
	if src, err := v.Source(path); err == nil && src != text.Src {
		return nil, fmt.Errorf("%s: %w", uri, errModified)
	}
	return &place{view: v, Text: text, path: path, uri: uri}, nil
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
