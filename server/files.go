package server

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/format"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpls/document"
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
	after, err := p.formatted()
	if err != nil {
		return nil, err
	}
	return p.Edits(format.Edits(p.Src, after))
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
		path := document.Path(file.URI)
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

func within(files []protocol.FileDelete) func(string) bool {
	return func(path string) bool {
		for _, f := range files {
			if dir := document.Path(f.URI); path == dir || strings.HasPrefix(path, dir+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
}

// willDelete tells what still uses that which the files declare.
func willDelete(ctx context.Context, c *call, params protocol.DeleteFilesParams) (*protocol.WorkspaceEdit, error) {
	gone := within(params.Files)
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

func didCreate(s *Server, p protocol.CreateFilesParams) error {
	for _, f := range p.Files {
		s.fileChanged(document.Path(f.URI))
	}
	return nil
}

func didDelete(s *Server, p protocol.DeleteFilesParams) error {
	gone := within(p.Files)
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
		s.fileChanged(document.Path(f.OldURI))
		s.fileChanged(document.Path(f.NewURI))
	}
	return nil
}

// fileChanged has the project take a file of PHP as it is now, unless the client has it open.
func (s *Server) fileChanged(path string) {
	if filepath.Ext(path) == phpExtension {
		if _, err := s.document(document.URI(path)); err != nil {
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
