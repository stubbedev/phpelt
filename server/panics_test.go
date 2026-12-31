package server_test

import (
	"io/fs"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/protocol"
)

// brittle is a disk that panics when a file is read whose name has a text, while it is armed.
type brittle struct {
	fs.FS
	at    string
	armed atomic.Bool
}

func (b *brittle) Open(name string) (fs.File, error) {
	if b.armed.Load() && strings.Contains(name, b.at) {
		panic("the disk is brittle")
	}
	return b.FS.Open(name)
}

func brittleHost(at string) (composer.Host, *brittle) {
	host := composer.OSHost()
	disk := &brittle{FS: host.FS, at: at}
	host.FS = disk
	return host, disk
}

func TestPanicsDoNotEndTheServer(t *testing.T) {
	const panics = "panicked: the disk is brittle"
	host, disk := brittleHost("Brittle")
	files := shopFiles()
	files["src/Brittle.php"] = files["src/Other.php"]
	e := editOn(t, host, everything(), files)
	answers := func() {
		t.Helper()
		if found := request(e, protocol.DocumentSymbolRequest, protocol.DocumentSymbolParams{TextDocument: e.id("shop.php")}); found == nil {
			t.Error("the server does not answer")
		}
	}
	logged := func(in string) {
		t.Helper()
		until(e, protocol.LogMessageNotification, func(p protocol.LogMessageParams) bool {
			return strings.Contains(p.Message, in) && strings.Contains(p.Message, panics) && strings.Contains(p.Message, "panics_test.go")
		})
	}
	answers()
	disk.armed.Store(true)
	_, err := try(e, protocol.CodeLensRequest, protocol.CodeLensParams{TextDocument: e.id("Brittle.txt")})
	if err == nil || !strings.Contains(err.Error(), panics) || strings.Contains(err.Error(), "goroutine") {
		t.Errorf("a request that panics: %v", err)
	}
	logged(protocol.CodeLensRequest.Method())
	answers()

	e.touched("src/Brittle.php")
	logged(protocol.DidChangeWatchedFilesNotification.Method())
	answers()

	if _, err := try(e, protocol.ExecuteCommandRequest, protocol.ExecuteCommandParams{Command: "phpelt.reopen"}); err != nil {
		t.Fatal(err)
	}
	logged(e.dir)
	disk.armed.Store(false)
	answers()
}
