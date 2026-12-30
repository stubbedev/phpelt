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
	type written struct {
		part
		edits []protocol.TextEdit
	}
	var texts []written
	for _, path := range slices.Sorted(maps.Keys(todo.edits)) {
		sorted, err := todo.edits[path].Sorted()
		if err != nil {
			return nil, false, err
		}
		for _, e := range sorted {
			in, err := at.in(path, e.Span)
			if err != nil {
				return nil, false, err
			}
			if len(texts) == 0 || texts[len(texts)-1].uri != in.uri {
				texts = append(texts, written{part: in})
			}
			to := &texts[len(texts)-1]
			to.edits = append(to.edits, protocol.TextEdit{Range: in.Range(e.Span), NewText: e.Text})
		}
	}
	if !can.DocumentChanges {
		out.Changes = map[protocol.DocumentURI][]protocol.TextEdit{}
		for _, in := range texts {
			out.Changes[in.uri] = in.edits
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
	for _, in := range texts {
		out.DocumentChanges = append(out.DocumentChanges, textChange(in.uri, in.version, in.edits))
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
