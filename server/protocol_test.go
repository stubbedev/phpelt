package server_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/protocol"
)

func TestEveryMessageToTheClientIsSent(t *testing.T) {
	var sources strings.Builder
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if src, err := os.ReadFile(file); err == nil && !strings.HasSuffix(file, "_test.go") {
			sources.Write(src)
		}
	}
	declared, err := os.ReadFile("../protocol/messages.gen.go")
	if err != nil {
		t.Fatal(err)
	}
	found := regexp.MustCompile(`(?m)^\s*(\w+)\s*= .*(ToClient|BothWays),`).FindAllSubmatch(declared, -1)
	if len(found) == 0 {
		t.Fatal("no messages")
	}
	for _, m := range found {
		if !strings.Contains(sources.String(), "protocol."+string(m[1])) {
			t.Errorf("%s is never sent", m[1])
		}
	}
}

func TestDeclarationsOfPHPAsFiles(t *testing.T) {
	can := everything()
	can.Workspace.TextDocumentContent = nil
	e := edit(t, can, shopFiles())
	at := e.spot("src/here.php", here("str|len('');"))
	found := request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)
	src, err := os.ReadFile(document.Path(found[0].URI))
	if err != nil {
		t.Fatal(err)
	}
	text := document.NewText(string(src), protocol.PositionEncodingKindUTF16)
	if got := text.Span(found[0].Range).Text(text.Src); got != "strlen" {
		t.Error(got)
	}
	say(e, protocol.DidOpenTextDocumentNotification, protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{URI: found[0].URI, LanguageID: protocol.LanguageKindPHP, Text: text.Src}})
	there := protocol.ReferenceParams{TextDocument: protocol.TextDocumentIdentifier{URI: found[0].URI}, Position: found[0].Range.Start}
	if uses := request(e, protocol.ReferencesRequest, there); e.lines(uses) != "here.php:6 strlen" {
		t.Error(e.lines(uses))
	}
	e.asksOf(found[0])
}

func TestDeclarationsOfPHP(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	at := e.spot("src/here.php", here("str|len('');"))
	e.asksOf(request(e, protocol.DefinitionRequest, protocol.DefinitionParams{TextDocument: at.TextDocument, Position: at.Position}).(protocol.Locations)[0])
}

// asksOf asks all that an editor does of a document that it shows.
func (e *editor) asksOf(at protocol.Location) {
	e.t.Helper()
	id := protocol.TextDocumentIdentifier{URI: at.URI}
	if h := request(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: id, Position: at.Range.Start}); h == nil {
		e.t.Error("no hover")
	}
	if h := request(e, protocol.DocumentHighlightRequest, protocol.DocumentHighlightParams{TextDocument: id, Position: at.Range.Start}); len(h) != 1 {
		e.t.Error(h)
	}
	if t := request(e, protocol.SemanticTokensRequest, protocol.SemanticTokensParams{TextDocument: id}); len(t.Data) == 0 {
		e.t.Error("no tokens")
	}
	if s := request(e, protocol.DocumentSymbolRequest, protocol.DocumentSymbolParams{TextDocument: id}).(protocol.SymbolInformations); len(s) != 1 {
		e.t.Error(s)
	}
	if r := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: id}).(*protocol.RelatedFullDocumentDiagnosticReport); len(r.Items) != 0 {
		e.t.Error(r.Items)
	}
	request(e, protocol.InlayHintRequest, protocol.InlayHintParams{TextDocument: id, Range: protocol.Range{End: protocol.Position{Line: 9}}})
	request(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: id})
	request(e, protocol.FoldingRangeRequest, protocol.FoldingRangeParams{TextDocument: id})
	request(e, protocol.DocumentLinkRequest, protocol.DocumentLinkParams{TextDocument: id})
	request(e, protocol.DocumentFormattingRequest, protocol.DocumentFormattingParams{TextDocument: id})
}

func TestStyleIsOfferedAsTheUserWants(t *testing.T) {
	can := everything()
	can.TextDocument.Formatting = &protocol.DocumentFormattingClientCapabilities{DynamicRegistration: true}
	can.TextDocument.RangeFormatting = &protocol.DocumentRangeFormattingClientCapabilities{DynamicRegistration: true}
	can.TextDocument.OnTypeFormatting = &protocol.DocumentOnTypeFormattingClientCapabilities{DynamicRegistration: true}
	e := edit(t, can, nil)
	if e.init.Capabilities.DocumentFormattingProvider != nil {
		t.Error("formatting is offered twice")
	}
	until(e, protocol.RegistrationRequest, func(p protocol.RegistrationParams) bool {
		return p.Registrations[0].Method == protocol.DocumentFormattingRequest.Method()
	})
	e.configure(`{"formatter": "none"}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	until(e, protocol.UnregistrationRequest, func(p protocol.UnregistrationParams) bool { return len(p.Unregisterations) == 3 })
}

func TestLongListsAreSentInParts(t *testing.T) {
	e := edit(t, everything(), nil)
	e.open("a.php", "<?php\n"+strings.Repeat("$a = '#fff';\n", 600))
	rest := request(e, protocol.DocumentColorRequest, protocol.DocumentColorParams{TextDocument: e.id("a.php"), PartialResultToken: protocol.String("parts")})
	if len(rest) != 0 {
		t.Error(len(rest))
	}
	all := 0
	until(e, protocol.ProgressNotification, func(p protocol.ProgressParams) bool {
		var part []protocol.ColorInformation
		if p.Token == protocol.String("parts") && protocol.Unmarshal(p.Value, &part) == nil {
			all += len(part)
		}
		return all == 600
	})
}

func TestTelemetryOnlyWhenWanted(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	e.configure(`{"telemetry": true, "level": 3}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	until(e, protocol.TelemetryEventNotification, func(p protocol.LSPAny) bool { return strings.Contains(string(p), `"files":`) })
}

func TestProjectsThatCannotBeReadAreTriedAgain(t *testing.T) {
	files := shopFiles()
	files["composer.json"] = "{"
	e := edit(t, everything(), files)
	until(e, protocol.ShowMessageRequest, func(p protocol.ShowMessageRequestParams) bool { return p.Actions[0].Title == "Try again" })
	e.write("composer.json", manifest)
	e.open("src/here.php", here("$book->price();"))
	for range 1000 {
		if _, err := try(e, protocol.HoverRequest, protocol.HoverParams{TextDocument: e.id("src/here.php")}); err == nil {
			return
		}
	}
	t.Error("the project is not read again")
}
