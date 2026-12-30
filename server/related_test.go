package server_test

import (
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

func TestRelatedPlaces(t *testing.T) {
	for _, shown := range []bool{true, false} {
		can := everything()
		can.TextDocument.Diagnostic.RelatedInformation = shown
		e := edit(t, can, shopFiles())
		e.open("src/a.php", "<?php\nnamespace App;\nfunction a(int $many): void {}\n")
		e.open("src/b.php", "<?php\nnamespace App;\na('x');\n")
		report := request(e, protocol.DocumentDiagnosticRequest, protocol.DocumentDiagnosticParams{TextDocument: e.id("src/b.php")}).(*protocol.RelatedFullDocumentDiagnosticReport)
		if len(report.Items) != 1 {
			t.Fatalf("%+v", report.Items)
		}
		places := report.Items[0].RelatedInformation
		if !shown {
			if len(places) > 0 {
				t.Errorf("%+v for a client that does not show it", places)
			}
			continue
		}
		if len(places) != 1 || !strings.HasSuffix(string(places[0].Location.URI), "/src/a.php") || places[0].Location.Range.Start != (protocol.Position{Line: 2, Character: 11}) {
			t.Errorf("%+v", places)
		}
	}
}

func TestOtherOpenFilesAreShownAnew(t *testing.T) {
	e := edit(t, everything(), shopFiles())
	e.open("src/b.php", "<?php\nnamespace App;\na('x');\n")
	e.open("src/a.php", "<?php\nnamespace App;\nfunction a(int $many): void {}\n")
	if found, _ := diagnosticsOf(e, "src/b.php", ""); found != "invalid-argument" {
		t.Fatal(found)
	}
	e.lock.Lock()
	delete(e.heard, protocol.DiagnosticRefreshRequest.Method())
	e.lock.Unlock()
	e.replace("src/a.php", "int", "string")
	until(e, protocol.DiagnosticRefreshRequest, func(protocol.Null) bool { return true })
	if found, _ := diagnosticsOf(e, "src/b.php", ""); found != "" {
		t.Error(found)
	}
}
