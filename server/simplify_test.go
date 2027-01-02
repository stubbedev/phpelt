package server_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

const (
	hintsOnSimpler = `{"simplify": {"diagnostics": true}}`
	simplifyKind   = protocol.CodeActionKind("source.simplify")
	simplifyRule   = "arrow-function"
	simplifyTitle  = "Write an arrow function"

	closures = `<?php
namespace App;
/** @return list<\Closure> */
function closures(): array
{
    return [
        function (int $n): int { return $n * 2; },
        function (int $n): int { return $n * 3; },
    ];
}
`
	arrows = `<?php
namespace App;
/** @return list<\Closure> */
function closures(): array
{
    return [
        fn(int $n): int => $n * 2,
        fn(int $n): int => $n * 3,
    ];
}
`
)

// resolving is a client that asks for the edits of an action when it is chosen.
func resolving() protocol.ClientCapabilities {
	can := changing()
	can.TextDocument.CodeAction = &protocol.CodeActionClientCapabilities{DataSupport: true, ResolveSupport: &protocol.ClientCodeActionResolveOptions{Properties: []string{"edit"}}}
	return can
}

// hinting has the server take some settings, and waits until it has the hints of them on an open document.
func (e *editor) hinting(of protocol.TextDocumentIdentifier, settings string) {
	e.t.Helper()
	e.configure(settings)
	say(e, protocol.DidChangeConfigurationNotification, protocol.DidChangeConfigurationParams{})
	hinted := func() string {
		report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: of})
		return strconv.FormatBool(strings.Contains(codes(report.(*protocol.RelatedFullDocumentDiagnosticReport).Items), simplifyRule))
	}
	if got, ok := eventually(hinted, strconv.FormatBool(settings == hintsOnSimpler)); !ok {
		e.t.Fatalf("hints are %s with %s", got, settings)
	}
}

func (e *editor) offers(of protocol.TextDocumentIdentifier, at protocol.Range, only ...protocol.CodeActionKind) (found []protocol.CodeAction) {
	e.t.Helper()
	for _, one := range request(e, protocol.CodeActionRequest, protocol.CodeActionParams{TextDocument: of, Range: at, Context: protocol.CodeActionContext{Only: only}}) {
		found = append(found, *one.(*protocol.CodeAction))
	}
	return found
}

func TestSimplifying(t *testing.T) {
	const name = "src/here.php"
	first := strings.Replace(closures, "function (int $n): int { return $n * 2; }", "fn(int $n): int => $n * 2", 1)
	second := strings.Replace(closures, "function (int $n): int { return $n * 3; }", "fn(int $n): int => $n * 3", 1)
	for client, can := range map[string]protocol.ClientCapabilities{"at once": changing(), "resolved": resolving()} {
		for _, settings := range []string{"{}", hintsOnSimpler} {
			t.Run(client+" "+settings, func(t *testing.T) {
				e := edit(t, can, shopFiles())
				at := e.spot(name, strings.Replace(closures, "function (int $n): int { return $n * 3", "func|tion (int $n): int { return $n * 3", 1))
				e.hinting(at.TextDocument, settings)
				cursor, all := protocol.Range{Start: at.Position, End: at.Position}, e.texts[name].All()
				hints := settings == hintsOnSimpler
				for _, tc := range []struct {
					what string
					at   protocol.Range
					only []protocol.CodeActionKind
					kind protocol.CodeActionKind
					want []string
				}{
					{"at the cursor", cursor, []protocol.CodeActionKind{protocol.CodeActionKindRefactorRewrite}, protocol.CodeActionKindRefactorRewrite, []string{second}},
					{"in the selection", all, []protocol.CodeActionKind{protocol.CodeActionKindRefactorRewrite}, protocol.CodeActionKindRefactorRewrite, []string{first, second}},
					{"the file", cursor, []protocol.CodeActionKind{protocol.CodeActionKindSource}, simplifyKind, []string{arrows}},
					{"the file by its kind", cursor, []protocol.CodeActionKind{simplifyKind}, simplifyKind, []string{arrows}},
					{"anything at the cursor", cursor, nil, "", []string{second}},
					{"anything in the selection", all, nil, "", []string{first, second}},
				} {
					var got []string
					for _, one := range e.offers(at.TextDocument, tc.at, tc.only...) {
						if tc.kind != "" && one.Kind != tc.kind || tc.kind == "" && !strings.HasPrefix(one.Title, simplifyTitle) {
							continue
						}
						if quick := one.Kind == protocol.CodeActionKindQuickFix; tc.kind == "" && (quick != hints || len(one.Diagnostics) > 0 != hints) {
							t.Errorf("%s: %s with %v", tc.what, one.Kind, one.Diagnostics)
						}
						got = append(got, e.after(request(e, protocol.CodeActionResolveRequest, one).Edit)[name])
					}
					if !slices.Equal(got, tc.want) {
						t.Errorf("%s: %q", tc.what, got)
					}
				}
			})
		}
	}
}

func TestFixAllDoesNotSimplify(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	at := e.spot("src/here.php", closures+"|")
	if got := e.offers(at.TextDocument, protocol.Range{}, protocol.CodeActionKindSourceFixAll); len(got) > 0 {
		t.Errorf("%+v", got)
	}
}

func TestHintsOnSimplerCode(t *testing.T) {
	const name = "src/here.php"
	e := edit(t, changing(), shopFiles())
	e.open(name, closures)
	told := func(before string) *protocol.RelatedFullDocumentDiagnosticReport {
		report, ok := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id(name), PreviousResultID: before}).(*protocol.RelatedFullDocumentDiagnosticReport)
		if !ok {
			t.Fatal("nothing new is told")
		}
		return report
	}
	without := told("")
	if got := codes(without.Items); got != "" {
		t.Errorf("%q without the setting", got)
	}
	e.hinting(e.id(name), hintsOnSimpler)
	with := told(without.ResultID)
	if got := codes(with.Items); got != simplifyRule+", "+simplifyRule {
		t.Errorf("%q with the setting", got)
	}
	for _, one := range with.Items {
		if one.Severity != protocol.DiagnosticSeverityHint {
			t.Errorf("%+v", one)
		}
	}
	e.replace(name, "function closures(", "function closures((")
	if got := codes(told("").Items); got == "" || strings.Contains(got, simplifyRule) {
		t.Errorf("%q in code that does not parse", got)
	}
	if got := e.offers(e.id(name), e.texts[name].All(), simplifyKind, protocol.CodeActionKindRefactorRewrite); len(got) > 0 {
		t.Errorf("%+v in code that does not parse", got)
	}
	e.replace(name, "function closures((", "function closures(")
	e.hinting(e.id(name), "{}")
	told(with.ResultID)
}

func TestSimplifyingANotebook(t *testing.T) {
	e := edit(t, changing(), shopFiles())
	e.openNotebook("$a = function (int $n): int { return $n * 2; };", "$b = function (int $n): int { return $n * 3; };")
	e.hinting(protocol.TextDocumentIdentifier{URI: cell("0")}, hintsOnSimpler)
	for at, want := range map[string]int{"0": 1, "1": 1} {
		if got := strings.Count(e.cellReports(at), simplifyRule); got != want {
			t.Errorf("cell %s has %d hints", at, got)
		}
	}
	found := e.offers(protocol.TextDocumentIdentifier{URI: cell("0")}, protocol.Range{}, protocol.CodeActionKindNotebook)
	if len(found) != 1 || found[0].Kind != protocol.CodeActionKindNotebook+"."+simplifyKind || len(found[0].Edit.DocumentChanges) != 2 {
		t.Errorf("%+v", found)
	}
	if got := e.offers(protocol.TextDocumentIdentifier{URI: cell("0")}, protocol.Range{}, simplifyKind); len(got) > 0 {
		t.Errorf("%+v for a cell alone", got)
	}
}

func TestTemplatesAreNotSimplified(t *testing.T) {
	files := laravelFiles()
	e := edit(t, changing(), files)
	e.open("app/here.php", closures)
	e.hinting(e.id("app/here.php"), hintsOnSimpler)
	const name = "resources/views/list.blade.php"
	e.open(name, "@php\n$twice = function (int $n): int { return $n * 2; };\n@endphp\n")
	report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id(name)})
	if got := codes(report.(*protocol.RelatedFullDocumentDiagnosticReport).Items); strings.Contains(got, simplifyRule) {
		t.Error(got)
	}
	if got := e.offers(e.id(name), e.texts[name].All(), simplifyKind, protocol.CodeActionKindRefactorRewrite); len(got) > 0 {
		t.Errorf("%+v", got)
	}
}
