package server_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

func changing() protocol.ClientCapabilities {
	can := everything()
	can.TextDocument.Rename = &protocol.RenameClientCapabilities{PrepareSupport: true}
	can.Workspace.WorkspaceEdit = &protocol.WorkspaceEditClientCapabilities{
		DocumentChanges: true, ResourceOperations: []protocol.ResourceOperationKind{protocol.ResourceOperationKindCreate, protocol.ResourceOperationKindRename},
	}
	return can
}

// after gives the files of the editor once an edit is made, by their names.
func (e *editor) after(edit *protocol.WorkspaceEdit) map[string]string {
	e.t.Helper()
	out := map[string]string{}
	name := func(uri protocol.DocumentURI) string { return strings.TrimPrefix(document.Path(uri), e.dir+"/") }
	change := func(uri protocol.DocumentURI, edits []protocol.TextEdit) {
		file := name(uri)
		if _, known := e.texts[file]; !known {
			src, made := out[file]
			if !made {
				src = e.read(file)
			}
			e.texts[file] = document.NewText(src, protocol.PositionEncodingKindUTF16)
			defer delete(e.texts, file)
		}
		out[file] = e.apply(file, edits)
	}
	for uri, edits := range edit.Changes {
		change(uri, edits)
	}
	for _, step := range edit.DocumentChanges {
		switch step := step.(type) {
		case *protocol.TextDocumentEdit:
			var edits []protocol.TextEdit
			for _, one := range step.Edits {
				edits = append(edits, *one.(*protocol.TextEdit))
			}
			change(step.TextDocument.URI, edits)
		case *protocol.CreateFile:
			out[name(step.URI)] = ""
		case *protocol.RenameFile:
			out[name(step.NewURI)] = out[name(step.OldURI)]
			delete(out, name(step.OldURI))
		}
	}
	return out
}

func TestRename(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", "<?php\nnamespace App;\n$x = new Oth|er();\n")
	place, ok := request(e, protocol.PrepareRenameRequest, protocol.PrepareRenameParams{TextDocument: at.TextDocument, Position: at.Position}).(*protocol.PrepareRenamePlaceholder)
	if !ok || place.Placeholder != "Other" || e.lines([]protocol.Location{{URI: at.TextDocument.URI, Range: place.Range}}) != "here.php:3 Other" {
		t.Errorf("%+v", place)
	}
	got := e.after(request(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: at.TextDocument, Position: at.Position, NewName: "Another"}))
	if got["src/here.php"] != "<?php\nnamespace App;\n$x = new Another();\n" || !strings.Contains(got["src/Another.php"], "class Another ") {
		t.Error(got)
	}
	if _, err := try(e, protocol.RenameRequest, protocol.RenameParams{TextDocument: at.TextDocument, Position: at.Position, NewName: "class"}); err == nil {
		t.Error("a reserved name was taken")
	}
	at = e.spot("src/here.php", here("str|len('');"))
	if _, err := try(e, protocol.PrepareRenameRequest, protocol.PrepareRenameParams{TextDocument: at.TextDocument, Position: at.Position}); err == nil {
		t.Error("a function of PHP can be renamed")
	}
}

func TestFormatting(t *testing.T) {
	files := shopFiles()
	e := edit(t, changing(), files)
	const src = "<?php\n\nfunction a( $x ){\n    return f( $x );\n}\n\nfunction b( $x ){\n    return f( $x );\n}\n"
	at := e.open("a.php", "<?php\n\nfunction a( $x ){\n    return f( $x );|\n}\n\nfunction b( $x ){\n    return f( $x );\n}\n")
	got := e.apply("a.php", request(e, protocol.DocumentFormattingRequest, protocol.DocumentFormattingParams{TextDocument: e.id("a.php")}))
	const one = "function a($x)\n{\n    return f($x);\n}\n"
	if want := "<?php\n\n" + one + "\n" + strings.Replace(one, "a(", "b(", 1); got != want {
		t.Error(got)
	}
	got = e.apply("a.php", request(e, protocol.DocumentRangeFormattingRequest, protocol.DocumentRangeFormattingParams{TextDocument: e.id("a.php"), Range: protocol.Range{Start: protocol.Position{Line: 3}, End: at}}))
	if want := "<?php\n\n" + one + src[strings.Index(src, "\nfunction b"):]; got != want {
		t.Error(got)
	}
	got = e.apply("a.php", request(e, protocol.DocumentOnTypeFormattingRequest, protocol.DocumentOnTypeFormattingParams{TextDocument: e.id("a.php"), Position: at, Ch: ";"}))
	if want := "<?php\n\n" + one + src[strings.Index(src, "\nfunction b"):]; got != want {
		t.Error(got)
	}
	at = e.open("doc.php", "<?php\n    /** Text.\n|\n     */\n    function a() {}\n")
	got = e.apply("doc.php", request(e, protocol.DocumentOnTypeFormattingRequest, protocol.DocumentOnTypeFormattingParams{TextDocument: e.id("doc.php"), Position: at, Ch: "\n"}))
	if want := "<?php\n    /** Text.\n     * \n     */\n    function a() {}\n"; got != want {
		t.Errorf("%q", got)
	}
}

func TestFormattingOnSave(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.open("a.php", "<?php\n\nif($a) {}\n")
	ask := func() string {
		return e.apply("a.php", request(e, protocol.WillSaveTextDocumentWaitUntilRequest, protocol.WillSaveTextDocumentParams{TextDocument: e.id("a.php"), Reason: protocol.TextDocumentSaveReasonManual}))
	}
	if got := ask(); got != "<?php\n\nif($a) {}\n" {
		t.Error(got)
	}
	e.configure(`{"onSave": {"format": true}}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	for range 100 {
		if ask() == "<?php\n\nif ($a) {\n}\n" {
			return
		}
	}
	t.Error(ask())
}

func TestFilesOfTheEditor(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.write("src/Deep/Made.php", "")
	made := e.after(request(e, protocol.WillCreateFilesRequest, protocol.CreateFilesParams{Files: []protocol.FileCreate{{URI: e.uri("src/Deep/Made.php")}}}))
	if got := made["src/Deep/Made.php"]; got != "<?php\n\nnamespace App\\Deep;\n\nclass Made\n{\n}\n" {
		t.Error(got)
	}
	e.write("src/Deep/Made.php", made["src/Deep/Made.php"])
	say(e, protocol.DidCreateFilesNotification, protocol.CreateFilesParams{Files: []protocol.FileCreate{{URI: e.uri("src/Deep/Made.php")}}})
	e.open("src/uses.php", "<?php\necho \\App\\Deep\\Made::class;\n")
	if found, _ := diagnosticsOf(e, "src/uses.php", ""); found != "" {
		t.Error(found)
	}
	request(e, protocol.WillDeleteFilesRequest, protocol.DeleteFilesParams{Files: []protocol.FileDelete{{URI: e.uri("src/Deep")}}})
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Message == "Still used: App\\Deep\\Made (1)" })
}

func TestContentOfWhatPHPDeclares(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	at := e.spot("src/here.php", here("str|len('');"))
	found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)
	text := request(e, protocol.TextDocumentContentRequest, protocol.TextDocumentContentParams{URI: found[0].URI}).Text
	declared := document.NewText(text, protocol.PositionEncodingKindUTF16)
	if got := declared.Span(found[0].Range).Text(text); got != "strlen" || !strings.HasPrefix(text, "<?php") {
		t.Error(got, text)
	}
}

func TestOrganizingImports(t *testing.T) {
	const src = "<?php\nnamespace App;\nuse Shop\\Priced;\nuse Shop\\Unused;\nuse Shop\\Book;\nfunction f(Book $b,Priced $p): void {}\n"
	const sorted = "use Shop\\Book;\nuse Shop\\Priced;\nfunction f(Book $b,Priced $p)"
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", src+"|")
	if got := e.acted(at, "Organize imports")["src/here.php"]; !strings.Contains(got, sorted) {
		t.Error(got)
	}
	set := func(settings string) {
		e.configure(settings)
		say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	}
	save := func() string {
		return e.apply("src/here.php", request(e, protocol.WillSaveTextDocumentWaitUntilRequest, protocol.WillSaveTextDocumentParams{TextDocument: at.TextDocument, Reason: protocol.TextDocumentSaveReasonManual}))
	}
	for settings, want := range map[string]string{
		`{"formatter": "none", "onSave": {"organizeImports": true}}`:                 sorted,
		`{"formatter": "pint", "onSave": {"format": true, "organizeImports": true}}`: "use Shop\\Book;\nuse Shop\\Priced;\n\nfunction f(Book $b, Priced $p)",
	} {
		set(settings)
		got := save()
		for until := time.Now().Add(10 * time.Second); !strings.Contains(got, want) && time.Now().Before(until); got = save() {
			time.Sleep(time.Millisecond)
		}
		if !strings.Contains(got, want) {
			t.Errorf("%s: %s", settings, got)
		}
	}
	e.open("src/broken.php", strings.Replace(src, "{}", "{", 1))
	if edits := request(e, protocol.WillSaveTextDocumentWaitUntilRequest, protocol.WillSaveTextDocumentParams{TextDocument: e.id("src/broken.php"), Reason: protocol.TextDocumentSaveReasonManual}); len(edits) > 0 {
		t.Errorf("%+v", edits)
	}
}
