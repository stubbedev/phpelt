package jsonrpc_test

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stubbedev/phpelt/jsonrpc"
)

type handler struct {
	conn  *jsonrpc.Conn
	order []string
}

func (h *handler) Notified(_ context.Context, method string, params jsontext.Value) {
	if method == "cancel" {
		h.conn.Cancel(jsonrpc.ID(params))
		return
	}
	h.order = append(h.order, method)
}

func (h *handler) Requested(_ context.Context, method string, params jsontext.Value) (jsonrpc.Answer, error) {
	seen := len(h.order)
	switch method {
	case "seen":
		return func(context.Context) (any, error) { return seen, nil }, nil
	case "echo":
		return func(context.Context) (any, error) { return params, nil }, nil
	case "wait":
		return func(ctx context.Context) (any, error) {
			<-ctx.Done()
			return nil, &jsonrpc.Error{Code: -32800, Message: context.Cause(ctx).Error()}
		}, nil
	case "broken":
		return func(context.Context) (any, error) { return nil, errors.New("it broke") }, nil
	}
	return nil, &jsonrpc.Error{Code: jsonrpc.MethodNotFound, Message: method}
}

func connected(t *testing.T) (client *jsonrpc.Conn, server *handler, closeClient func()) {
	t.Helper()
	a, b := net.Pipe()
	abandon := func(c *jsonrpc.Conn, id jsonrpc.ID) { _ = c.Notify("cancel", jsontext.Value(id)) }
	client = jsonrpc.NewConn(jsonrpc.NewStream(a), abandon)
	server = &handler{conn: jsonrpc.NewConn(jsonrpc.NewStream(b), abandon)}
	go func() { _ = client.Serve(t.Context(), &handler{conn: client}) }()
	go func() { _ = server.conn.Serve(t.Context(), server) }()
	return client, server, func() { _ = a.Close() }
}

func TestCalls(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _, done := connected(t)
		defer done()
		for range 3 {
			if err := client.Notify("changed", nil); err != nil {
				t.Fatal(err)
			}
		}
		for method, want := range map[string]string{"seen": "3", "echo": `{"a":"é😀"}`} {
			got, err := client.Call(t.Context(), method, jsontext.Value(`{"a":"é😀"}`))
			if err != nil || string(got) != want {
				t.Errorf("%s gives %s, %v and not %s", method, got, err, want)
			}
		}
		for method, want := range map[string]jsonrpc.Code{"broken": jsonrpc.InternalError, "none": jsonrpc.MethodNotFound} {
			_, err := client.Call(t.Context(), method, nil)
			var failed *jsonrpc.Error
			if !errors.As(err, &failed) || failed.Code != want {
				t.Errorf("%s gives %v and not %d", method, err, want)
			}
		}
	})
}

func TestACancelledCallEndsOnBothSides(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _, done := connected(t)
		defer done()
		ctx, cancel := context.WithCancel(t.Context())
		ended := make(chan error)
		go func() {
			_, err := client.Call(ctx, "wait", nil)
			ended <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-ended; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

func TestCallsEndWithTheConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client, _, done := connected(t)
		ended := make(chan error)
		go func() {
			_, err := client.Call(t.Context(), "wait", nil)
			ended <- err
		}()
		synctest.Wait()
		done()
		if err := <-ended; !errors.Is(err, jsonrpc.ErrClosed) {
			t.Error(err)
		}
		if _, err := client.Call(t.Context(), "seen", nil); err == nil {
			t.Error("a call on a closed connection is answered")
		}
	})
}

// unending is an input that gives one message and then blocks, also when it is closed.
type unending struct {
	io.Reader
	strings.Builder
}

func (*unending) Close() error { return nil }

type leaving struct {
	handler
	leave context.CancelFunc
}

func (l *leaving) Notified(context.Context, string, jsontext.Value) { l.leave() }

func TestServingEndsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	blocked, open := io.Pipe()
	defer open.Close()
	in := io.MultiReader(strings.NewReader("Content-Length: 33\r\n\r\n{\"jsonrpc\":\"2.0\",\"method\":\"exit\"}"), blocked)
	conn := jsonrpc.NewConn(jsonrpc.NewStream(&unending{Reader: in}), nil)
	if err := conn.Serve(ctx, &leaving{leave: cancel}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

type stream struct {
	io.Reader
	strings.Builder
}

func (*stream) Close() error { return nil }

func TestFrames(t *testing.T) {
	for name, c := range map[string]struct {
		in, body string
		err      error
	}{
		"one":             {"Content-Length: 2\r\n\r\n{}", "{}", nil},
		"another header":  {"Content-Type: x\r\ncontent-length:2\r\n\r\n{}", "{}", nil},
		"nothing":         {"", "", io.EOF},
		"no length":       {"Content-Type: x\r\n\r\n{}", "", jsonrpc.ErrHeader},
		"negative":        {"Content-Length: -1\r\n\r\n{}", "", jsonrpc.ErrHeader},
		"no number":       {"Content-Length: x\r\n\r\n{}", "", jsonrpc.ErrHeader},
		"too long":        {"Content-Length: 99999999999\r\n\r\n{}", "", jsonrpc.ErrLong},
		"cut in the body": {"Content-Length: 9\r\n\r\n{}", "", io.ErrUnexpectedEOF},
		"cut in the head": {"Content-Len", "", io.ErrUnexpectedEOF},
		"endless header":  {strings.Repeat("a: b\r\n", 1000), "", jsonrpc.ErrHeader},
	} {
		got, err := jsonrpc.NewStream(&stream{Reader: strings.NewReader(c.in)}).Read()
		if string(got) != c.body || !errors.Is(err, c.err) {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
}
