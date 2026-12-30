package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpls/protocol"
)

func willSave(*Server, protocol.WillSaveTextDocumentParams) error { return nil }

func beforeSave(ctx context.Context, c *call, params protocol.WillSaveTextDocumentParams) ([]protocol.TextEdit, error) {
	if !c.settings.OnSave.Format || params.Reason != protocol.TextDocumentSaveReasonManual {
		return []protocol.TextEdit{}, nil
	}
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	return p.format()
}

// phpFiles are the files and folders whose changes the client tells of before they are made.
func phpFiles() *protocol.FileOperationRegistrationOptions {
	return &protocol.FileOperationRegistrationOptions{Filters: []protocol.FileOperationFilter{
		{Scheme: "file", Pattern: protocol.FileOperationPattern{Glob: "**/*.php", Matches: protocol.FileOperationPatternKindFile}},
		{Scheme: "file", Pattern: protocol.FileOperationPattern{Glob: "**", Matches: protocol.FileOperationPatternKindFolder}},
	}}
}

// created writes the class into a new file for which the autoloader looks there.
func created(ctx context.Context, c *call, params protocol.CreateFilesParams) (*protocol.WorkspaceEdit, error) {
	out := &protocol.WorkspaceEdit{Changes: map[protocol.DocumentURI][]protocol.TextEdit{}}
	for _, file := range params.Files {
		path := c.pathOf(file.URI)
		name, isPHP := strings.CutSuffix(filepath.Base(path), phpExtension)
		if !isPHP || !lexer.IsLabel(name) {
			continue
		}
		if src, err := c.readFile(path); err == nil && src != "" {
			continue
		}
		v, err := c.view(ctx, c.projectOf(path))
		if err != nil {
			return nil, err
		}
		root := v.Autoload.Root()
		namespace, ok := root.Autoload.Namespace(filepath.Dir(path))
		if !ok {
			if namespace, ok = root.AutoloadDev.Namespace(filepath.Dir(path)); !ok {
				continue
			}
		}
		src := "<?php\n\n"
		if namespace = strings.Trim(namespace, "\\"); namespace != "" {
			src += "namespace " + namespace + ";\n\n"
		}
		out.Changes[file.URI] = []protocol.TextEdit{{NewText: src + "class " + name + "\n{\n}\n"}}
	}
	if len(out.Changes) == 0 {
		return nil, nil
	}
	return out, nil
}

// usedBesides gives the names of what files declare that code outside of these uses.
func usedBesides(ctx context.Context, v *view, gone func(path string) bool) ([]string, error) {
	var declared []session.Symbol
	v.Read(func(in session.Declarations) {
		for file := range in.Files() {
			if !gone(file.Path()) {
				continue
			}
			for k := range file.Classes() {
				if _, _, anonymous := codex.ParseAnonymousClassName(k.Name()); !anonymous {
					declared = append(declared, session.Symbol{Kind: session.SymbolClass, Name: k.Name()})
				}
			}
			for f := range file.Functions() {
				declared = append(declared, session.Symbol{Kind: session.SymbolFunction, Name: f.Name()})
			}
		}
	})
	var used []string
	for _, of := range declared {
		found, err := v.References(ctx, of)
		if err != nil {
			return nil, err
		}
		places := 0
		for _, r := range found {
			if !gone(r.Path) && r.Kind != session.ReferenceMayName {
				places++
			}
		}
		if places > 0 {
			used = append(used, fmt.Sprintf("%s (%d)", of.Name, places))
		}
	}
	return used, nil
}

func (s *Server) within(files []protocol.FileDelete) func(string) bool {
	return func(path string) bool {
		for _, f := range files {
			if dir := s.pathOf(f.URI); path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
}

// willDelete tells what still uses that which the files declare.
func willDelete(ctx context.Context, c *call, params protocol.DeleteFilesParams) (*protocol.WorkspaceEdit, error) {
	gone := c.within(params.Files)
	for _, project := range c.work.Projects() {
		v, err := c.view(ctx, project)
		if err != nil {
			return nil, err
		}
		used, err := usedBesides(ctx, v, gone)
		if err != nil {
			return nil, err
		}
		if len(used) > 0 {
			c.show(protocol.MessageTypeWarning, "Still used: "+strings.Join(used, ", "))
		}
	}
	return nil, nil
}

// applied has the client make an edit that it did not ask for.
func (c *call) applied(ctx context.Context, label string, edit *protocol.WorkspaceEdit) error {
	if edit == nil {
		return nil
	}
	done, err := ask(ctx, c.Server, protocol.ApplyWorkspaceEditRequest, protocol.ApplyWorkspaceEditParams{Label: label, Edit: *edit})
	if err == nil && !done.Applied {
		err = fmt.Errorf("%s: %w: %s", label, errNotApplied, done.FailureReason)
	}
	return err
}

var errNotApplied = errors.New("the client did not make the edit")

// didCreate writes what a new file is to have only now for a client that did not ask before.
func didCreate(s *Server, p protocol.CreateFilesParams) error {
	if w := s.client.workspace; w.ApplyEdit && !of(w.FileOperations).WillCreate {
		c := s.call()
		s.aside(func(ctx context.Context) {
			edit, err := created(ctx, c, p)
			if err == nil {
				err = c.applied(ctx, "Declare the class", edit)
			}
			if err != nil {
				s.log(protocol.MessageTypeWarning, err.Error())
			}
		})
	}
	for _, f := range p.Files {
		s.fileChanged(s.pathOf(f.URI))
	}
	return nil
}

func didDelete(s *Server, p protocol.DeleteFilesParams) error {
	gone := s.within(p.Files)
	for _, project := range s.work.Projects() {
		s.aside(func(ctx context.Context) {
			opened, _, err := project.At(ctx, 0)
			if err != nil {
				return
			}
			for _, path := range opened.Files() {
				if gone(path) {
					project.Remove(path)
				}
			}
		})
	}
	return nil
}

func didRename(s *Server, p protocol.RenameFilesParams) error {
	for _, f := range p.Files {
		s.fileChanged(s.pathOf(f.OldURI))
		s.fileChanged(s.pathOf(f.NewURI))
	}
	return nil
}

// fileChanged has the project take a file of PHP as it is now, unless the client has it open.
func (s *Server) fileChanged(path string) {
	if filepath.Ext(path) == phpExtension {
		if _, err := s.document(s.uriOf(path)); err != nil {
			s.readAgain(path)
		}
	}
}

// content gives the text of what no file declares, as PHP itself or a plugin does.
func content(ctx context.Context, c *call, params protocol.TextDocumentContentParams) (protocol.TextDocumentContentResult, error) {
	p, err := c.at(ctx, params.URI)
	if err != nil {
		return protocol.TextDocumentContentResult{}, err
	}
	return protocol.TextDocumentContentResult{Text: p.Src}, nil
}
