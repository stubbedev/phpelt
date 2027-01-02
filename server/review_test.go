package server_test

import (
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/protocol"
)

func execute(e *editor, command string, given any) (string, error) {
	e.t.Helper()
	raw, err := json.Marshal(given)
	if err != nil {
		e.t.Fatal(err)
	}
	found, err := try(e, protocol.ExecuteCommandRequest, protocol.ExecuteCommandParams{Command: command, Arguments: []protocol.LSPAny{raw}})
	return string(found), err
}

func TestReviewCommands(t *testing.T) {
	const (
		cart = "<?php\nnamespace App;\nfinal class Cart\n{\n    public function total(): int\n    {\n        return 1;\n    }\n}\n"
		page = "<?php\nnamespace App;\nfinal class Page\n{\n    public function show(Cart $cart): int\n    {\n        return $cart->total();\n    }\n}\n"
	)
	e := edit(t, everything(), map[string]string{"src/Cart.php": cart, "src/Page.php": page})
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "--all"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "--quiet", "--message", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", e.dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	says := func(command string, given map[string]any, want ...string) {
		t.Helper()
		given["uri"] = e.uri("src/Page.php")
		out, err := execute(e, command, given)
		if err != nil {
			t.Errorf("%s: %v", command, err)
		}
		for _, text := range want {
			if !strings.Contains(out, text) {
				t.Errorf("%s %v: no %s in %s", command, given, text, out)
			}
		}
	}
	says("phpelt.uses", map[string]any{"names": []string{`App\Cart::total`}}, `"asked":[{"kind":"method","name":"App\\Cart::total"`, `"users":[{"kind":"method","name":"App\\Page::show"`)
	says("phpelt.uses", map[string]any{"position": protocol.Position{Line: 6, Character: 9}}, `"asked":[{"kind":"method","name":"App\\Page::show"`)
	says("phpelt.uses", map[string]any{}, `"asked":[]`)

	e.open("src/Cart.php", cart)
	e.replace("src/Cart.php", "return 1;", "return\n            2;")
	says("phpelt.uses", map[string]any{}, `"name":"App\\Cart::total","path":"src/Cart.php","first":5,"last":9,"change":"body changed"`, `App\\Page::show`)
	says("phpelt.graph", map[string]any{"base": "HEAD"}, `"change":"body changed"`, `"change":"kept"`)
	says("phpelt.impact", map[string]any{}, `"every":true`, `App\\Page::show`)
	says("phpelt.impact", map[string]any{"ignored": []string{"src"}}, `"every":false`)

	report := fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":["src"],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":["CartTest::testTotal"],"files":{"src/Cart.php":{"sha256":"%x","lines":{"7":[0]},"functions":{}}}}`, filepath.ToSlash(e.dir), sha256.Sum256([]byte(cart)))
	e.write(".git/report.json", report)
	says("phpelt.impact", map[string]any{"report": ".git/report.json"}, `"effect":"functions"`, `"filter":""`, "CartTest::testTotal, which is not found to be a test")
	says("phpelt.graph", map[string]any{"report": ".git/report.json"}, `"ran":{"covered":1,"total":1,"tests":["CartTest::testTotal"]}`)

	if _, err := execute(e, "phpelt.uses", map[string]any{"uri": e.uri("src/Page.php"), "names": []string{"Nothing"}}); err == nil || !strings.Contains(err.Error(), "the project has no Nothing") {
		t.Error(err)
	}
}
