package server_test

import (
	"context"
	"encoding/json/jsontext"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/server"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	limit = 30 * time.Second
	// cursor marks a place in the text of a test.
	cursor = "|"
)

// lasting is a directory for what a server keeps. Windows lets nobody remove what is mapped until the process ends.
func lasting(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "phpelt-kept-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil && runtime.GOOS != "windows" {
			t.Error(err)
		}
	})
	return dir
}

// editor is a client as an editor has it.
type editor struct {
	t     *testing.T
	conn  *jsonrpc.Conn
	dir   string
	ended chan error
	init  protocol.InitializeResult
	can   protocol.ClientCapabilities
	on    server.Machine

	lock     sync.Mutex
	heard    map[string][]jsontext.Value
	moved    chan struct{}
	settings string
	texts    map[string]document.Text
	versions map[string]int32
}

func (e *editor) Notified(_ context.Context, method string, params jsontext.Value) {
	e.lock.Lock()
	defer e.lock.Unlock()
	e.heard[method] = append(e.heard[method], params.Clone())
	close(e.moved)
	e.moved = make(chan struct{})
}

func (e *editor) Requested(ctx context.Context, method string, params jsontext.Value) (jsonrpc.Answer, error) {
	e.Notified(ctx, method, params)
	return func(context.Context) (any, error) {
		switch method {
		case protocol.ConfigurationRequest.Method():
			e.lock.Lock()
			defer e.lock.Unlock()
			return jsontext.Value("[" + e.settings + "]"), nil
		case protocol.WorkspaceFoldersRequest.Method():
			return []protocol.WorkspaceFolder{{URI: protocol.URI(document.URI(e.dir)), Name: "test"}}, nil
		case protocol.ShowMessageRequest.Method():
			var p protocol.ShowMessageRequestParams
			if err := protocol.Unmarshal(params, &p); err != nil {
				return nil, err
			}
			return p.Actions[0], nil
		case protocol.ApplyWorkspaceEditRequest.Method():
			return protocol.ApplyWorkspaceEditResult{Applied: true}, nil
		}
		return protocol.Null{}, nil
	}, nil
}

// everything is a client that can do all that the server looks for.
func everything() protocol.ClientCapabilities {
	return protocol.ClientCapabilities{
		General: &protocol.GeneralClientCapabilities{PositionEncodings: []protocol.PositionEncodingKind{protocol.PositionEncodingKindUTF16}},
		Window:  &protocol.WindowClientCapabilities{WorkDoneProgress: true},
		Workspace: &protocol.WorkspaceClientCapabilities{
			Configuration: true, ApplyEdit: true, WorkspaceFolders: true,
			DidChangeWatchedFiles:  &protocol.DidChangeWatchedFilesClientCapabilities{DynamicRegistration: true},
			DidChangeConfiguration: &protocol.DidChangeConfigurationClientCapabilities{DynamicRegistration: true},
			Diagnostics:            &protocol.DiagnosticWorkspaceClientCapabilities{RefreshSupport: true},
			TextDocumentContent:    &protocol.TextDocumentContentClientCapabilities{},
			FileOperations:         &protocol.FileOperationClientCapabilities{WillCreate: true, WillRename: true, WillDelete: true},
		},
		TextDocument: &protocol.TextDocumentClientCapabilities{Diagnostic: &protocol.DiagnosticClientCapabilities{}},
	}
}

// edit starts an editor in a folder with some files.
func edit(t *testing.T, can protocol.ClientCapabilities, files map[string]string) *editor {
	t.Helper()
	return editOn(t, composer.OSHost(), can, files)
}

// editOn is edit with a server on another machine.
func editOn(t *testing.T, host composer.Host, can protocol.ClientCapabilities, files map[string]string) *editor {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &editor{t: t, dir: dir, heard: map[string][]jsontext.Value{}, moved: make(chan struct{}), settings: "{}", texts: map[string]document.Text{}, versions: map[string]int32{}}
	for name, src := range files {
		e.write(name, src)
	}
	cache := lasting(t)
	keeper, err := workspace.NewKeeper(filepath.Join(cache, "projects"))
	if err != nil {
		t.Fatal(err)
	}
	e.can, e.on = can, server.Machine{Host: host, Cache: cache, Keeper: keeper}
	e.start()
	return e
}

// start starts a server for the folder.
func (e *editor) start() {
	e.t.Helper()
	a, b := net.Pipe()
	ctx, stop := context.WithCancel(context.Background())
	e.conn = jsonrpc.NewConn(jsonrpc.NewStream(a), func(c *jsonrpc.Conn, id jsonrpc.ID) {
		_ = c.Notify(protocol.CancelNotification.Method(), map[string]jsontext.Value{"id": jsontext.Value(id)})
	})
	conn, ended := e.conn, make(chan error, 1)
	e.ended = ended
	go func() { _ = conn.Serve(ctx, e) }()
	go func() { ended <- server.New(jsonrpc.NewStream(b), e.on, "test").Serve(ctx) }()
	e.t.Cleanup(func() {
		stop()
		select {
		case <-ended:
		case <-time.After(limit):
			e.t.Error("the server does not end")
		}
	})
	root := document.URI(e.dir)
	e.init = request(e, protocol.InitializeRequest, protocol.InitializeParams{
		Capabilities: e.can, RootURI: &root, WorkspaceFolders: []protocol.WorkspaceFolder{{URI: protocol.URI(root), Name: "test"}},
	})
	say(e, protocol.InitializedNotification, protocol.InitializedParams{})
}

// restart has the editor end its server and start another one.
func (e *editor) restart() {
	e.t.Helper()
	request(e, protocol.ShutdownRequest, protocol.Null{})
	say(e, protocol.ExitNotification, protocol.Null{})
	err := <-e.ended
	e.ended <- err
	if err != nil {
		e.t.Fatal(err)
	}
	e.lock.Lock()
	clear(e.heard)
	e.lock.Unlock()
	e.start()
}

func (e *editor) configure(settings string) {
	e.lock.Lock()
	defer e.lock.Unlock()
	e.settings = settings
}

func (e *editor) write(name, src string) {
	e.t.Helper()
	path := filepath.Join(e.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		e.t.Fatal(err)
	}
}

// touched has the editor tell that a file changed on disk.
func (e *editor) touched(name string) {
	say(e, protocol.DidChangeWatchedFilesNotification, protocol.DidChangeWatchedFilesParams{Changes: []protocol.FileEvent{{URI: e.uri(name), Type: protocol.FileChangeTypeChanged}}})
}

func (e *editor) uri(name string) protocol.DocumentURI {
	return document.URI(filepath.Join(e.dir, name))
}

// name gives that of a file in the folder.
func (e *editor) name(uri protocol.DocumentURI) string {
	return filepath.ToSlash(strings.TrimPrefix(document.Path(uri), e.dir+string(filepath.Separator)))
}

func (e *editor) id(name string) protocol.TextDocumentIdentifier {
	return protocol.TextDocumentIdentifier{URI: e.uri(name)}
}

func try[P, R any](e *editor, m protocol.Request[P, R], params P) (R, error) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var result R
	raw, err := e.conn.Call(ctx, m.Method(), params)
	if err != nil {
		return result, err
	}
	return result, protocol.Unmarshal(raw, &result)
}

func request[P, R any](e *editor, m protocol.Request[P, R], params P) R {
	e.t.Helper()
	result, err := try(e, m, params)
	if err != nil {
		e.t.Fatal(err)
	}
	return result
}

func say[P any](e *editor, m protocol.Notification[P], params P) {
	e.t.Helper()
	if err := e.conn.Notify(m.Method(), params); err != nil {
		e.t.Fatal(err)
	}
}

// open opens a document, and gives the place of the cursor that is marked in its text.
func (e *editor) open(name, src string) protocol.Position {
	e.t.Helper()
	at := strings.Index(src, cursor)
	src = strings.Replace(src, cursor, "", 1)
	text := document.NewText(src, protocol.PositionEncodingKindUTF16)
	e.texts[name], e.versions[name] = text, 1
	say(e, protocol.DidOpenTextDocumentNotification, protocol.DidOpenTextDocumentParams{
		TextDocument: protocol.TextDocumentItem{URI: e.uri(name), LanguageID: protocol.LanguageKindPHP, Version: 1, Text: src},
	})
	return text.Position(uint32(max(at, 0)))
}

// replace types over the first place where the document has a text.
func (e *editor) replace(name, old, with string) {
	e.t.Helper()
	was := e.texts[name]
	at := strings.Index(was.Src, old)
	if at < 0 {
		e.t.Fatalf("%s has no %q", name, old)
	}
	change := &protocol.TextDocumentContentChangePartial{
		Range: protocol.Range{Start: was.Position(uint32(at)), End: was.Position(uint32(at + len(old)))}, Text: with,
	}
	changes := []protocol.TextDocumentContentChangeEvent{change}
	next, err := was.Change(changes)
	if err != nil {
		e.t.Fatal(err)
	}
	e.texts[name] = next
	e.versions[name]++
	say(e, protocol.DidChangeTextDocumentNotification, protocol.DidChangeTextDocumentParams{
		TextDocument: protocol.VersionedTextDocumentIdentifier{URI: e.uri(name), Version: e.versions[name]}, ContentChanges: changes,
	})
}

// until waits for something that the server said that a function takes.
func until[P any](e *editor, m protocol.Message, takes func(P) bool) P {
	e.t.Helper()
	timeout := time.After(limit)
	for {
		e.lock.Lock()
		heard, moved := e.heard[m.Method()], e.moved
		e.lock.Unlock()
		for _, raw := range heard {
			var p P
			if len(raw) > 0 {
				if err := protocol.Unmarshal(raw, &p); err != nil {
					e.t.Fatal(err)
				}
			}
			if takes(p) {
				return p
			}
		}
		select {
		case <-moved:
		case <-timeout:
			e.t.Fatalf("the server does not say %s as expected, but %s", m.Method(), heard)
		}
	}
}

// codes lists the rules of some reports, or their text where they have none.
func codes(found []protocol.Diagnostic) string {
	var out []string
	for _, d := range found {
		if code, ok := d.Code.(protocol.String); ok {
			out = append(out, string(code))
			continue
		}
		out = append(out, string(d.Message.(protocol.String)))
	}
	return strings.Join(out, ", ")
}

func (e *editor) read(name string) string {
	e.t.Helper()
	src, err := os.ReadFile(filepath.Join(e.dir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return string(src)
}

// eventually asks until the answer has a text, as the server takes new settings when it gets to them.
func eventually(ask func() string, want string) (got string, ok bool) {
	for until := time.Now().Add(limit); time.Now().Before(until); time.Sleep(time.Millisecond) {
		if got = ask(); strings.Contains(got, want) {
			return got, true
		}
	}
	return got, false
}
