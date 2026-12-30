package server

import (
	"maps"
	"slices"

	"github.com/stubbedev/phpkit/ast"

	"github.com/stubbedev/phpls/document"
	"github.com/stubbedev/phpls/protocol"
)

// changes is something to do to files, by their paths.
type changes struct {
	edits map[string]ast.TextEdits
	// files are new ones with their text, and moves the new paths of others.
	files, moves map[string]string
}

// edit writes changes as the client can take them. One that cannot create or move files gets the
// rest, which is told by complete.
func (v *view) edit(todo changes) (out *protocol.WorkspaceEdit, complete bool, err error) {
	can := of(v.client.workspace.WorkspaceEdit)
	at := v.places()
	out, complete = &protocol.WorkspaceEdit{}, true
	texts := map[string][]protocol.TextEdit{}
	for path, edits := range todo.edits {
		text, err := at.in(path)
		if err != nil {
			return nil, false, err
		}
		if texts[path], err = text.Edits(edits); err != nil {
			return nil, false, err
		}
	}
	if !can.DocumentChanges {
		out.Changes = map[protocol.DocumentURI][]protocol.TextEdit{}
		for path, edits := range texts {
			out.Changes[v.uri(path)] = edits
		}
		return out, len(todo.files)+len(todo.moves) == 0, nil
	}
	for _, path := range slices.Sorted(maps.Keys(todo.files)) {
		if !slices.Contains(can.ResourceOperations, protocol.ResourceOperationKindCreate) {
			complete = false
			continue
		}
		uri := document.URI(path)
		out.DocumentChanges = append(out.DocumentChanges, &protocol.CreateFile{URI: uri},
			textChange(uri, nil, []protocol.TextEdit{{NewText: todo.files[path]}}))
	}
	for _, path := range slices.Sorted(maps.Keys(texts)) {
		out.DocumentChanges = append(out.DocumentChanges, textChange(v.uri(path), v.version(path), texts[path]))
	}
	for _, path := range slices.Sorted(maps.Keys(todo.moves)) {
		if !slices.Contains(can.ResourceOperations, protocol.ResourceOperationKindRename) {
			complete = false
			continue
		}
		out.DocumentChanges = append(out.DocumentChanges, &protocol.RenameFile{OldURI: v.uri(path), NewURI: document.URI(todo.moves[path])})
	}
	return out, complete, nil
}

func textChange(uri protocol.DocumentURI, version *int32, edits []protocol.TextEdit) *protocol.TextDocumentEdit {
	change := &protocol.TextDocumentEdit{TextDocument: protocol.OptionalVersionedTextDocumentIdentifier{URI: uri, Version: version}}
	for i := range edits {
		change.Edits = append(change.Edits, &edits[i])
	}
	return change
}
