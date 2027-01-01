package server_test

import (
	"errors"
	"testing"

	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/server"
)

const manifest = `{"name": "a/b", "require": {"php": "^8.4"}, "autoload": {"psr-4": {"App\\": "src/"}}}`

const (
	caller = "<?php\nnamespace App;\nfunction run(): int { return (new Service)->load(1); }\n"
	good   = "<?php\nnamespace App;\nclass Service { public function load(int $id): int { return $id; } }\n"
)

func files() map[string]string {
	return map[string]string{"composer.json": manifest, "src/Service.php": good, "src/run.php": caller}
}

func diagnosticsOf(e *editor, name, before string) (string, string) {
	e.t.Helper()
	switch r := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id(name), PreviousResultID: before}).(type) {
	case *protocol.RelatedFullDocumentDiagnosticReport:
		return codes(r.Items), r.ResultID
	case *protocol.RelatedUnchangedDocumentDiagnosticReport:
		return "unchanged", r.ResultID
	}
	return "", ""
}

func TestReportsFollowTheTextOfOtherFiles(t *testing.T) {
	e := edit(t, everything(), files())
	e.open("src/run.php", caller)
	found, id := diagnosticsOf(e, "src/run.php", "")
	if found != "" {
		t.Error(found)
	}
	if found, _ = diagnosticsOf(e, "src/run.php", id); found != "unchanged" {
		t.Error(found)
	}
	e.open("src/Service.php", good)
	e.replace("src/Service.php", "load(int", "fetch(int")
	if found, id = diagnosticsOf(e, "src/run.php", id); found != "non-existent-method" {
		t.Error(found)
	}
	say(e, protocol.DidCloseTextDocumentNotification, protocol.DidCloseTextDocumentParams{TextDocument: e.id("src/Service.php")})
	if found, _ = diagnosticsOf(e, "src/run.php", id); found != "" {
		t.Error(found)
	}
}

func TestReportsAreSentToWhoDoesNotAsk(t *testing.T) {
	e := edit(t, protocol.ClientCapabilities{}, files())
	e.open("src/run.php", caller)
	e.open("src/Service.php", good)
	e.replace("src/Service.php", "load(int", "fetch(int")
	until(e, protocol.PublishDiagnosticsNotification, func(p protocol.PublishDiagnosticsParams) bool {
		return p.URI == e.uri("src/run.php") && codes(p.Diagnostics) == "non-existent-method"
	})
}

func TestFilesChangedOnDisk(t *testing.T) {
	e := edit(t, everything(), files())
	e.open("src/run.php", caller)
	if found, _ := diagnosticsOf(e, "src/run.php", ""); found != "" {
		t.Error(found)
	}
	e.write("src/Service.php", "<?php\nnamespace App;\nclass Service {}\n")
	say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri("src/Service.php"), Type: protocol.FileChangeTypeChanged}}})
	if found, _ := diagnosticsOf(e, "src/run.php", ""); found != "non-existent-method" {
		t.Error(found)
	}
	e.write("composer.json", `{"name": "a/b", "require": {"php": "^7.4"}}`)
	e.open("src/new.php", "<?php\necho match (1) { 1 => 2 };\n")
	if found, _ := diagnosticsOf(e, "src/new.php", ""); found != "" {
		t.Error(found)
	}
	say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri("composer.json"), Type: protocol.FileChangeTypeChanged}}})
	if found, _ := diagnosticsOf(e, "src/new.php", ""); found == "" {
		t.Error("match is taken in PHP 7.4")
	}
}

func TestWorkspaceReports(t *testing.T) {
	all := files()
	all["src/bad.php"] = "<?php\necho $missing;\n"
	all["src/broken.php"] = "<?php\necho 1 +;\n"
	e := edit(t, everything(), all)
	found := map[protocol.DocumentURI]string{}
	var before []protocol.PreviousResultID
	for _, item := range request(e, protocol.WorkspaceDiagnosticRequest, protocol.WorkspaceDiagnosticParams{}).Items {
		r := item.(*protocol.WorkspaceFullDocumentDiagnosticReport)
		found[r.URI] = codes(r.Items)
		before = append(before, protocol.PreviousResultID{URI: r.URI, Value: r.ResultID})
	}
	if len(found) != 4 || found[e.uri("src/bad.php")] != "undefined-variable" || found[e.uri("src/broken.php")] == "" {
		t.Error(found)
	}
	for _, item := range request(e, protocol.WorkspaceDiagnosticRequest, protocol.WorkspaceDiagnosticParams{PreviousResultIds: before}).Items {
		if _, same := item.(*protocol.WorkspaceUnchangedDocumentDiagnosticReport); !same {
			t.Errorf("%#v", item)
		}
	}
	e.write("src/bad.php", "<?php\necho 1;\n")
	e.touched("src/bad.php")
	for _, item := range request(e, protocol.WorkspaceDiagnosticRequest, protocol.WorkspaceDiagnosticParams{PreviousResultIds: before}).Items {
		if r, again := item.(*protocol.WorkspaceFullDocumentDiagnosticReport); again && r.URI != e.uri("src/bad.php") {
			t.Errorf("%#v", item)
		}
	}
}

// TestWorkspaceReportsOfOpenFiles has the same said of an open file in the reports of the workspace and in its own.
func TestWorkspaceReportsOfOpenFiles(t *testing.T) {
	all := files()
	all["src/bad.php"] = "<?php\necho 1;\n"
	e := edit(t, everything(), all)
	e.open("src/bad.php", "<?php\necho $missing;\n")
	alone, _ := diagnosticsOf(e, "src/bad.php", "")
	among := ""
	for _, item := range request(e, protocol.WorkspaceDiagnosticRequest, protocol.WorkspaceDiagnosticParams{}).Items {
		r := item.(*protocol.WorkspaceFullDocumentDiagnosticReport)
		if r.URI == e.uri("src/bad.php") && r.Version != nil {
			among = codes(r.Items)
		}
	}
	if alone != "undefined-variable" || among != alone {
		t.Errorf("%q alone, and %q in the workspace", alone, among)
	}
}

func TestSettings(t *testing.T) {
	e := edit(t, everything(), files())
	e.open("src/x.php", "<?php\nfunction f($a) { return $a; }\n")
	byDefault, _ := diagnosticsOf(e, "src/x.php", "")
	e.configure(`{"level": 6}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	until(e, protocol.DiagnosticRefreshRequest, func(protocol.Null) bool {
		found, _ := diagnosticsOf(e, "src/x.php", "")
		return found == "missing-parameter-type, missing-return-type" || found == "missing-return-type, missing-parameter-type"
	})
	e.configure(`{"level": 99}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	until(e, protocol.ShowMessageNotification, func(p protocol.ShowMessageParams) bool { return p.Type == protocol.MessageTypeError })
	e.configure(`null`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	until(e, protocol.DiagnosticRefreshRequest, func(protocol.Null) bool {
		found, _ := diagnosticsOf(e, "src/x.php", "")
		return found == byDefault
	})
}

func TestTheLifeOfAServer(t *testing.T) {
	e := edit(t, protocol.ClientCapabilities{}, files())
	code := func(err error) protocol.ErrorCodes {
		var failed *jsonrpc.Error
		errors.As(err, &failed)
		if failed == nil {
			return 0
		}
		return protocol.ErrorCodes(failed.Code)
	}
	if _, err := try(e, protocol.InitializeRequest, protocol.InitializeParams{}); code(err) != protocol.ErrorCodesInvalidRequest {
		t.Error(err)
	}
	request(e, protocol.ShutdownRequest, protocol.Null{})
	if _, err := try(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{}); code(err) != protocol.ErrorCodesInvalidRequest {
		t.Error(err)
	}
	say(e, protocol.ExitNotification, protocol.Null{})
	if err := <-e.ended; err != nil {
		t.Error(err)
	}
	e.ended <- nil
}

func TestLeavingWithoutShutdownIsAnError(t *testing.T) {
	e := edit(t, protocol.ClientCapabilities{}, files())
	say(e, protocol.ExitNotification, protocol.Null{})
	if err := <-e.ended; !errors.Is(err, server.ErrNoShutdown) {
		t.Error(err)
	}
	e.ended <- nil
}

func TestReportsFollowTheSettingsOfTheProject(t *testing.T) {
	all := files()
	all["phpstan.neon"] = "parameters:\n    level: 0\n    ignoreErrors:\n        - identifier: function.notFound\n"
	e := edit(t, everything(), all)
	e.open("src/run.php", "<?php\nnamespace App;\nfunction run(Service $s): int { nowhere(); $s->away(); return 'text'; }\n")
	if found, _ := diagnosticsOf(e, "src/run.php", ""); found != "non-existent-method" {
		t.Error(found)
	}
	e.configure(`{"level": 5}`)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	reported := func(want string) {
		t.Helper()
		found := ""
		for range 400 {
			if found, _ = diagnosticsOf(e, "src/run.php", ""); found == want {
				return
			}
		}
		t.Errorf("%s, want %s", found, want)
	}
	reported("non-existent-method, invalid-return-statement")
	e.write("phpstan.neon", "parameters:\n    level: 0\n")
	say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri("phpstan.neon"), Type: protocol.FileChangeTypeChanged}}})
	reported("non-existent-function, non-existent-method, invalid-return-statement")
}

func TestDocumentsOutsideOfProjects(t *testing.T) {
	e := edit(t, everything(), nil)
	e.open("a.php", "<?php\nfunction a(int $b): int { return $b; }\n")
	e.open("c.php", "<?php\necho a('x');\n")
	if found, _ := diagnosticsOf(e, "c.php", ""); found != "invalid-argument" {
		t.Error(found)
	}
	untitled := protocol.TextDocumentIdentifier{URI: "untitled:Untitled-1"}
	say(e, protocol.DidOpenTextDocumentNotification, protocol.DidOpenTextDocumentParams{TextDocument: protocol.TextDocumentItem{URI: untitled.URI, LanguageID: protocol.LanguageKindPHP, Text: "<?php\nnowhere(strlen('a'), a(1));\n"}})
	report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: untitled}).(*protocol.RelatedFullDocumentDiagnosticReport)
	if codes(report.Items) != "non-existent-function" {
		t.Error(codes(report.Items))
	}
}
