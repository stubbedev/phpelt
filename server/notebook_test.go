package server_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

const book = "nb/a.ipynb"

func cell(name string) protocol.DocumentURI {
	return protocol.DocumentURI("vscode-notebook-cell:/nb/a.ipynb#" + name)
}

// openNotebook opens a notebook with cells of the names 0, 1 and so on, where text is no PHP.
func (e *editor) openNotebook(cells ...string) {
	e.t.Helper()
	open := protocol.DidOpenNotebookDocumentParams{NotebookDocument: protocol.NotebookDocument{URI: protocol.URI(e.uri(book)), NotebookType: "jupyter-notebook"}}
	for i, src := range cells {
		at := cell(string(rune('0' + i)))
		language, kind := protocol.LanguageKindPHP, protocol.NotebookCellKindCode
		if text, isText := strings.CutPrefix(src, "text:"); isText {
			language, kind, src = protocol.LanguageKindMarkdown, protocol.NotebookCellKindMarkup, text
		}
		open.NotebookDocument.Cells = append(open.NotebookDocument.Cells, protocol.NotebookCell{Kind: kind, Document: at})
		open.CellTextDocuments = append(open.CellTextDocuments, protocol.TextDocumentItem{URI: at, LanguageID: language, Version: 1, Text: src})
	}
	say(e, protocol.DidOpenNotebookDocumentNotification, open)
}

func (e *editor) cellReports(name string) string {
	report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: protocol.TextDocumentIdentifier{URI: cell(name)}})
	return codes(report.(*protocol.RelatedFullDocumentDiagnosticReport).Items)
}

func TestNotebooks(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.openNotebook("<?php\nuse Shop\\Book;\nfunction twice(int $n): int { return $n * 2; }\n$b = new Book()", "text:# Not PHP $(", "$total = twice($b->price(1));\n$total", "echo $total, $none; Pric")
	for name, want := range map[string]string{"0": "", "2": "", "3": "undefined-variable"} {
		if got := e.cellReports(name); !strings.HasPrefix(got, want) || want == "" && got != "" {
			t.Errorf("cell %s: %s, want %s", name, got, want)
		}
	}
	in := func(name string) protocol.TextDocumentIdentifier {
		return protocol.TextDocumentIdentifier{URI: cell(name)}
	}
	found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: in("2"), Position: protocol.Position{Character: 10}}).(protocol.Locations)
	if len(found) != 1 || found[0].URI != cell("0") || found[0].Range.Start != (protocol.Position{Line: 2, Character: 9}) {
		t.Errorf("%+v", found)
	}
	renamed := request(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: in("2"), Position: protocol.Position{Character: 10}, NewName: "double"})
	at := map[protocol.DocumentURI]protocol.Position{}
	for _, change := range renamed.DocumentChanges {
		edits := change.(*protocol.TextDocumentEdit)
		at[edits.TextDocument.URI] = edits.Edits[0].(*protocol.TextEdit).Range.Start
	}
	if len(at) != 2 || at[cell("0")] != (protocol.Position{Line: 2, Character: 9}) || at[cell("2")] != (protocol.Position{Character: 9}) {
		t.Errorf("%+v", at)
	}
	tokens := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: in("2")})
	if tokens.Data[0] != 0 || tokens.Data[1] != 0 || tokens.Data[2] != 6 {
		t.Error(tokens.Data[:5])
	}
	completions := request(e, protocol.CompletionRequest, protocol.CompletionParams{TextDocument: in("3"), Position: protocol.Position{Character: 24}}).(*protocol.CompletionList)
	for _, item := range completions.Items {
		if item.Label != "Priced" {
			continue
		}
		item = request(e, protocol.CompletionResolveRequest, item)
		if len(item.AdditionalTextEdits) != 1 || item.AdditionalTextEdits[0] != (protocol.TextEdit{NewText: "use Shop\\Priced;\n"}) {
			t.Errorf("%+v", item)
		}
	}
}

func TestActionsOfANotebook(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.openNotebook("use Shop\\Priced;\nuse Shop\\Book;", "function f(Book $b, Priced $p): void {}")
	for kind, want := range map[protocol.CodeActionKind]int{protocol.CodeActionKindNotebook: 1, protocol.CodeActionKindSourceOrganizeImports: 0} {
		found := request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: protocol.TextDocumentIdentifier{URI: cell("1")}, Context: protocol.CodeActionContext{Only: []protocol.CodeActionKind{kind}}})
		if len(found) != want {
			t.Errorf("%s: %d actions, want %d", kind, len(found), want)
			continue
		}
		for _, f := range found {
			edits := f.(*protocol.CodeAction).Edit.DocumentChanges
			if at := edits[0].(*protocol.TextDocumentEdit).TextDocument.URI; len(edits) != 1 || at != cell("0") {
				t.Errorf("%s changes %s", kind, at)
			}
		}
	}
}

func TestNotebooksChange(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.openNotebook("$a = 1;", "if(rand(0, $a)) {\n}")
	id := protocol.VersionedNotebookDocumentIdentifier{URI: protocol.URI(e.uri(book)), Version: 2}
	change := func(cells protocol.NotebookDocumentCellChanges) {
		say(e, protocol.DidChangeNotebookDocumentNotification, protocol.DidChangeNotebookDocumentParams{NotebookDocument: id, Change: protocol.NotebookDocumentChangeEvent{Cells: &cells}})
	}
	if got := e.cellReports("1"); got != "" {
		t.Error(got)
	}
	text := document.NewText("if(rand(0, $a)) {\n}", protocol.PositionEncodingKindUTF16)
	edits := request(e, protocol.DocumentFormattingRequest, protocol.DocumentFormattingParams{TextDocument: protocol.TextDocumentIdentifier{URI: cell("1")}})
	var changes []protocol.TextDocumentContentChangeEvent
	for _, edit := range slices.Backward(edits) {
		changes = append(changes, &protocol.TextDocumentContentChangePartial{Range: edit.Range, Text: edit.NewText})
	}
	if text, _ = text.Change(changes); text.Src != "if (rand(0, $a)) {\n}" {
		t.Errorf("%q", text.Src)
	}
	change(protocol.NotebookDocumentCellChanges{TextContent: []protocol.NotebookDocumentCellContentChanges{{
		Document: protocol.VersionedTextDocumentIdentifier{URI: cell("0"), Version: 2},
		Changes:  []protocol.TextDocumentContentChangeEvent{&protocol.TextDocumentContentChangePartial{Range: protocol.Range{Start: protocol.Position{Character: 1}, End: protocol.Position{Character: 2}}, Text: "b"}},
	}}})
	if got := e.cellReports("1"); got != "undefined-variable" {
		t.Error(got)
	}
	change(protocol.NotebookDocumentCellChanges{Structure: &protocol.NotebookDocumentCellChangeStructure{
		Array:   protocol.NotebookCellArrayChange{Start: 1, Cells: []protocol.NotebookCell{{Kind: protocol.NotebookCellKindCode, Document: cell("new")}}},
		DidOpen: []protocol.TextDocumentItem{{URI: cell("new"), LanguageID: protocol.LanguageKindPHP, Version: 1, Text: "$a = 2;"}},
	}})
	if got := e.cellReports("1"); got != "" {
		t.Error(got)
	}
	say(e, protocol.DidSaveNotebookDocumentNotification, protocol.DidSaveNotebookDocumentParams{NotebookDocument: protocol.NotebookDocumentIdentifier{URI: id.URI}})
	say(e, protocol.DidCloseNotebookDocumentNotification, protocol.DidCloseNotebookDocumentParams{NotebookDocument: protocol.NotebookDocumentIdentifier{URI: id.URI}})
	if _, err := try(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: protocol.TextDocumentIdentifier{URI: cell("1")}}); err == nil {
		t.Error("a cell of a closed notebook is still there")
	}
}
