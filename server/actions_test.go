package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpls/protocol"
)

// acted gives what an action makes of a document.
func (e *editor) acted(at protocol.TextDocumentPositionParams, title string) map[string]string {
	e.t.Helper()
	var titles []string
	for _, found := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: protocol.Range{Start: at.Position, End: at.Position}}) {
		action := *found.(*protocol.CodeAction)
		if titles = append(titles, action.Title); action.Title == title {
			return e.after(request(e, protocol.CodeActionResolveRequest, action).Edit)
		}
	}
	e.t.Errorf("no %q in %q", title, titles)
	return nil
}

func TestQuickFixes(t *testing.T) {
	later := changing()
	later.TextDocument.CodeAction = &protocol.CodeActionClientCapabilities{DataSupport: true, ResolveSupport: &protocol.ClientCodeActionResolveOptions{Properties: []string{"edit"}}}
	for _, can := range []protocol.ClientCapabilities{changing(), later} {
		e := edit(t, can, shopFiles())
		at := e.spot("src/here.php", "<?php\nnamespace App;\nnew Bo|ok(1);\n")
		if got := e.acted(at, "Import Shop\\Book")["src/here.php"]; !strings.Contains(got, "use Shop\\Book;\n") {
			t.Error(got)
		}
	}
}

func TestActionsOfTheKindsAskedFor(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\nnew Bo|ok(1);\n")
	for kind, want := range map[protocol.CodeActionKind]bool{protocol.CodeActionKindQuickFix: true, protocol.CodeActionKindSource: false} {
		found := request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: protocol.Range{Start: at.Position, End: at.Position}, Context: protocol.CodeActionContext{Only: []protocol.CodeActionKind{kind}}})
		if len(found) > 0 != want {
			t.Errorf("%s: %d", kind, len(found))
		}
	}
}

func TestInlineCompletion(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\nclass Free implements \\Shop\\Priced\n{\n    |\n}\n")
	found := request(e, protocol.InlineCompletionRequest, protocol.InlineCompletionParams{TextDocument: at.TextDocument, Position: at.Position}).(*protocol.InlineCompletionList)
	if len(found.Items) != 1 || !strings.HasPrefix(string(found.Items[0].InsertText.(protocol.String)), "public function price(") {
		t.Errorf("%+v", found.Items)
	}
}
