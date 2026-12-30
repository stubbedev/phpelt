package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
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
	for kind, want := range map[protocol.CodeActionKind]bool{protocol.CodeActionKindQuickFix: true, protocol.CodeActionKindSource: true, protocol.CodeActionKindRefactorExtract: false} {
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

func TestAddingToTheBaseline(t *testing.T) {
	const config = "phpstan.neon"
	files := shopFiles()
	files[config] = "parameters:\n\tlevel: 5\n"
	e := edit(t, changing(), files)
	at := e.spot("src/here.php", "<?php\nnamespace App;\nnew Bo|ok(1);\n")
	got := e.acted(at, "Add to the baseline as class.notFound")[config]
	if !strings.Contains(got, "identifier: class.notFound\n") || !strings.Contains(got, "path: src/here.php\n") {
		t.Error(got)
	}
	say(e, protocol.DidOpenTextDocumentNotification, protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{URI: e.uri(config), LanguageID: "neon", Text: "parameters:\n"}})
	for _, found := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: protocol.Range{Start: at.Position, End: at.Position}}) {
		if title := found.(*protocol.CodeAction).Title; strings.HasPrefix(title, "Add to the baseline") {
			t.Errorf("%q while the baseline is edited", title)
		}
	}
}

func TestAddingToTheBaselineOfPsalm(t *testing.T) {
	files := shopFiles()
	files["psalm.xml"] = `<psalm errorBaseline="baseline.xml"><projectFiles><directory name="src"/></projectFiles></psalm>`
	files["baseline.xml"] = "<files>\n</files>\n"
	e := edit(t, changing(), files)
	at := e.spot("src/here.php", "<?php\nnamespace App;\nnew Bo|ok(1);\n")
	if got := e.acted(at, "Add to the baseline as UndefinedClass")["baseline.xml"]; !strings.Contains(got, "<UndefinedClass occurrences=\"1\"/>") {
		t.Error(got)
	}
}

func TestRefactorings(t *testing.T) {
	can := changing()
	can.Workspace.WorkspaceEdit = &protocol.WorkspaceEditClientCapabilities{DocumentChanges: true, ResourceOperations: []protocol.ResourceOperationKind{protocol.ResourceOperationKindCreate}}
	e := edit(t, can, shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\nclass Here\n{\n    public function twice(int $n): int\n    {\n        $two = 2;\n        return $n * $t|wo;\n    }\n}\n")
	here := protocol.Range{Start: at.Position, End: at.Position}
	for _, only := range [][]protocol.CodeActionKind{nil, {protocol.CodeActionKindRefactor}, {protocol.CodeActionKindRefactorInline}} {
		found := request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: here, Context: protocol.CodeActionContext{Only: only}})
		var inlined string
		for _, one := range found {
			if a := one.(*protocol.CodeAction); a.Kind == protocol.CodeActionKindRefactorInline {
				inlined = e.after(a.Edit)["src/here.php"]
			}
		}
		if !strings.Contains(inlined, "return $n * 2;") {
			t.Errorf("%q: %s", only, inlined)
		}
	}
}

func TestInlineOverriding(t *testing.T) {
	files := shopFiles()
	files["src/Base.php"] = "<?php\nnamespace App;\nclass Base { protected function sum(int $a, int $b = 2): int { return $a + $b; } }\n"
	e := edit(t, changing(), files)
	at := e.spot("src/here.php", "<?php\nnamespace App;\nclass Here extends Base\n{\n    protected function su|m\n}\n")
	at.Position.Character++
	found := request(e, protocol.InlineCompletionRequest, protocol.InlineCompletionParams{TextDocument: at.TextDocument, Position: at.Position}).(*protocol.InlineCompletionList)
	want := "(int $a, int $b = 2): int\n    {\n        return parent::sum($a, $b);\n    }"
	if len(found.Items) != 1 || string(found.Items[0].InsertText.(protocol.String)) != want {
		t.Errorf("%+v", found.Items)
	}
}

func TestSuppressing(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\nno|where();\n")
	for _, one := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: protocol.Range{Start: at.Position, End: at.Position}}) {
		if a := one.(*protocol.CodeAction); strings.Contains(e.after(a.Edit)["src/here.php"], "@phpstan-ignore function.notFound\nnowhere") {
			return
		}
	}
	t.Error("no action writes a comment")
}

func TestFixingAll(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\nfunction f(int $a = null, string $b = null): void {}|\n")
	if got := e.acted(at, "Fix all that has one safe fix")["src/here.php"]; !strings.Contains(got, "f(?int $a = null, ?string $b = null)") {
		t.Error(got)
	}
}

// TestFixingAnotherFile has a method written into the class that lacks it.
func TestFixingAnotherFile(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\n(new Other())->mis|sing(1);\n")
	for _, one := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: at.TextDocument, Range: protocol.Range{Start: at.Position, End: at.Position}}) {
		if a := one.(*protocol.CodeAction); strings.Contains(e.after(a.Edit)["src/Other.php"], "function missing(int ") {
			return
		}
	}
	t.Error("no action writes the method into the other file")
}
