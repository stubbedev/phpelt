package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/codex"
	"github.com/stubbedev/phpkit/format"
	"github.com/stubbedev/phpkit/lexer"
	"github.com/stubbedev/phpkit/refactor"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/protocol"
)

func willSave(*Server, protocol.WillSaveTextDocumentParams) error { return nil }

func beforeSave(ctx context.Context, c *call, params protocol.WillSaveTextDocumentParams) ([]protocol.TextEdit, error) {
	on := c.settings.OnSave
	if !on.Format && !on.OrganizeImports || params.Reason != protocol.TextDocumentSaveReasonManual {
		return []protocol.TextEdit{}, nil
	}
	p, err := c.at(ctx, params.TextDocument.URI)
	if err != nil {
		return nil, err
	}
	if _, tree, err := p.Tree(p.path); err != nil || !tree.Clean() {
		return []protocol.TextEdit{}, err
	}
	if !on.OrganizeImports || p.cell || !p.Ours(p.path) {
		return p.format()
	}
	edits, err := p.organized()
	if err != nil {
		return nil, err
	}
	after, err := edits.Apply(p.Src)
	if err != nil {
		return nil, err
	}
	if on.Format {
		if after, err = p.formattedAs(after); err != nil {
			return nil, err
		}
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
		namespace, ok := v.namespace(path)
		if !ok {
			continue
		}
		src := "<?php\n\n"
		if namespace != "" {
			src += "namespace " + namespace + ";\n\n"
		}
		out.Changes[file.URI] = []protocol.TextEdit{{NewText: src + "class " + name + "\n{\n}\n"}}
	}
	if len(out.Changes) == 0 {
		return nil, nil
	}
	return out, nil
}

// namespace gives that of the classes in a file for which the autoloader looks there.
func (v *view) namespace(path string) (string, bool) {
	root, dir := v.Autoload.Root(), filepath.Dir(path)
	namespace, ok := root.Autoload.Namespace(dir)
	if !ok {
		namespace, ok = root.AutoloadDev.Namespace(dir)
	}
	return strings.Trim(namespace, "\\"), ok
}

// below gives the path that is left of one in a directory, or of the directory itself.
func below(dir, path string) (string, bool) {
	rest, ok := strings.CutPrefix(path, dir)
	return rest, ok && (rest == "" || rest[0] == filepath.Separator)
}

// following finds what to change for classes to be found by the autoloader when files and folders
// are renamed, and for all code to name them so. The edits are by the old paths.
func (c *call) following(ctx context.Context, files []protocol.FileRename) (v *view, found session.Renaming, err error) {
	if len(files) == 0 {
		return nil, found, nil
	}
	if v, err = c.view(ctx, c.projectOf(c.pathOf(files[0].OldURI))); err != nil {
		return nil, found, err
	}
	var moving []refactor.Moving
	for _, path := range v.Files() {
		if !v.Ours(path) {
			continue
		}
		for _, f := range files {
			rest, moves := below(c.pathOf(f.OldURI), path)
			if !moves {
				continue
			}
			to := c.pathOf(f.NewURI) + rest
			if namespace, ok := v.namespace(to); ok && filepath.Ext(to) == phpExtension {
				moving = append(moving, refactor.Moving{From: path, To: to, Namespace: namespace})
			}
			break
		}
	}
	if len(moving) == 0 {
		return v, found, nil
	}
	found, err = refactor.Move(ctx, v.Session, moving)
	return v, found, err
}

// willRename gives the edits only, as the client moves the files. What keeps the names from
// following does not keep the files from being moved.
func willRename(ctx context.Context, c *call, params protocol.RenameFilesParams) (*protocol.WorkspaceEdit, error) {
	v, found, err := c.following(ctx, params.Files)
	if err != nil {
		if ctx.Err() == nil {
			c.show(protocol.MessageTypeWarning, fmt.Sprintf("The names were left as they are: %v", err))
		}
		return nil, ctx.Err()
	}
	if len(found.Edits) == 0 {
		return nil, nil
	}
	found.Moves = nil
	return v.renamed(found)
}

// renamedAlready has a client that did not ask before make the edits in the files where they are now.
func (c *call) renamedAlready(ctx context.Context, files []protocol.FileRename) error {
	v, found, err := c.following(ctx, files)
	if err != nil || len(found.Edits) == 0 {
		return err
	}
	for from, to := range found.Moves {
		if edits, ok := found.Edits[from]; ok {
			delete(found.Edits, from)
			found.Edits[to] = edits
		}
	}
	found.Moves = nil
	edit, err := v.renamed(found)
	if err != nil {
		return err
	}
	return c.applied(ctx, "Rename what the files declare", edit)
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
		return slices.ContainsFunc(files, func(f protocol.FileDelete) bool {
			_, in := below(s.pathOf(f.URI), path)
			return in
		})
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
	moved := func() {
		for _, f := range p.Files {
			s.fileChanged(s.pathOf(f.OldURI))
			s.fileChanged(s.pathOf(f.NewURI))
		}
	}
	if w := s.client.workspace; !w.ApplyEdit || of(w.FileOperations).WillRename {
		moved()
		return nil
	}
	c := s.call()
	s.aside(func(ctx context.Context) {
		err := c.renamedAlready(ctx, p.Files)
		moved()
		if err != nil {
			s.log(protocol.MessageTypeWarning, err.Error())
		}
	})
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
