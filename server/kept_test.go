package server_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpelt/protocol"
)

// settled is how long after a change a project can be kept.
const settled = 60 * time.Millisecond

// TestRestartedServer has a server go on from what the one before kept, with a file that changed in between.
func TestRestartedServer(t *testing.T) {
	const (
		cart = "<?php\nnamespace App;\nfinal class Cart\n{\n    public function total(): int\n    {\n        return 1;\n    }\n}\n"
		page = "<?php\nnamespace App;\nfinal class Page\n{\n    public function show(Cart $cart): int\n    {\n        return $cart->total();\n    }\n}\n"
		user = "<?php\nnamespace App;\nfinal class User\n{\n    public function pay(Cart $cart): int\n    {\n        unknown();\n        return $cart->sum();\n    }\n}\n"
		neon = "phpstan.neon"
	)
	e := edit(t, everything(), map[string]string{"src/Cart.php": cart, "src/Page.php": page, "src/User.php": user, neon: "parameters:\n    level: 9\n"})
	found := func(name string) string {
		t.Helper()
		found, _ := diagnosticsOf(e, name, "")
		return found
	}
	uses := func(name string) string {
		t.Helper()
		out, err := execute(e, "phpelt.uses", map[string]any{"uri": e.uri("src/Page.php"), "names": []string{name}})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	kept := func(kind string) bool {
		files, err := filepath.Glob(filepath.Join(e.on.Cache, "projects", "*"+kind))
		if err != nil {
			t.Fatal(err)
		}
		return len(files) > 0
	}
	// What changed just before it is read is not kept, as nobody can tell which version was read.
	time.Sleep(settled)
	e.restart()
	if got := found("src/Page.php"); got != "" {
		t.Error(got)
	}
	before := found("src/User.php")
	e.restart()
	if !kept(".opened") {
		t.Fatal("nothing is kept of the project")
	}
	if got := found("src/User.php"); got != before || before == "" {
		t.Errorf("the server finds %q after it started again, and not %q", got, before)
	}
	if err := os.WriteFile(filepath.Join(e.dir, "src/Cart.php"), []byte(strings.ReplaceAll(cart, "total", "sum")), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(settled)
	e.restart()
	if got := found("src/Page.php"); got == "" {
		t.Error("the call of a method that is gone is not reported")
	}
	if _, ok := eventually(func() string { return strconv.FormatBool(kept(".opened.asked")) }, "true"); !ok {
		t.Error("the server read all again after an edit")
	}
	if got := uses(`App\Cart::sum`); !strings.Contains(got, `App\\User::pay`) {
		t.Error(got)
	}
	e.open("src/User.php", user)
	e.replace("src/User.php", "$cart->sum()", "2")
	if got := uses(`App\Cart::sum`); strings.Contains(got, `App\\User::pay`) {
		t.Error(got)
	}
	e.write(neon, "parameters:\n    level: 0\n    ignoreErrors:\n        - identifier: function.notFound\n")
	say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri(neon), Type: protocol.FileChangeTypeChanged}}})
	if got := found("src/User.php"); strings.Contains(got, "unknown") {
		t.Errorf("the changed configuration is not followed: %s", got)
	}
}
