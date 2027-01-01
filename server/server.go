// Package server answers the messages of the Language Server Protocol for PHP.
package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/internal/panics"
	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	name             = "phpelt"
	optionalPrefix   = "$/"
	msgNotInitalized = "the client has not sent initialize"
	msgShutDown      = "the server was shut down"
	msgInitialized   = "initialize was sent before"
)

// ErrNoShutdown is what Serve gives when the client leaves without asking for it.
var ErrNoShutdown = errors.New("the client left without shutdown")

type phase uint8

const (
	started phase = iota
	initialized
	shutDown
	// exited is after shutdown, and left without it.
	exited
	left
)

// Server is one connection to a client.
type Server struct {
	conn     *jsonrpc.Conn
	host     composer.Host
	keeper   *workspace.Keeper
	version  string
	routes   map[string]route
	ctx      context.Context
	stop     context.CancelFunc
	beside   sync.WaitGroup
	reports  reporter
	marks    reporter
	covers   covered
	running  running
	tokens   progressTokens
	painted  painted
	lensed   lensed
	style    offeredStyle
	watching watching
	// mirror and homeless are settled by initialize, the latter for a client that names no folder.
	mirror   mirror
	homeless bool

	// fetching is held from asking for the settings until they are taken, so that none are taken after newer ones.
	fetching sync.Mutex
	// refreshing is set while the client is about to be told to ask again.
	refreshing atomic.Bool

	lock  sync.Mutex
	phase phase
	open  document.Open
	// edited is the path of the document that changed last.
	edited   string
	client   client
	settings Settings
	trace    protocol.TraceValue
	work     *workspace.Workspace
	books    map[protocol.URI]document.Notebook
}

// Machine is what the server uses of the machine that it runs on. What PHP itself declares is
// written into the directory Cache for a client that shows files only. Without a Keeper each project is read anew.
type Machine struct {
	Host   composer.Host
	Cache  string
	Keeper *workspace.Keeper
}

func New(stream *jsonrpc.Stream, on Machine, version string) *Server {
	s := &Server{
		host: on.Host, keeper: on.Keeper, mirror: mirror{dir: on.Cache}, version: version, routes: table(handled()), trace: protocol.TraceValueOff,
		reports: reporter{publish: publishReports}, marks: reporter{publish: publishMarks},
	}
	s.conn = jsonrpc.NewConn(stream, func(c *jsonrpc.Conn, id jsonrpc.ID) {
		_ = c.Notify(protocol.CancelNotification.Method(), map[string]jsontext.Value{"id": jsontext.Value(id)})
	})
	return s
}

// Serve answers the client until it leaves.
func (s *Server) Serve(ctx context.Context) error {
	s.ctx, s.stop = context.WithCancel(ctx)
	defer func() {
		s.stop()
		if s.work != nil {
			s.work.Wait()
		}
		s.beside.Wait()
		_ = s.covers.drop(nil)
	}()
	err := s.conn.Serve(s.ctx, s)
	s.lock.Lock()
	defer s.lock.Unlock()
	switch s.phase {
	case exited, shutDown:
		return nil
	case left:
		return ErrNoShutdown
	}
	if err == nil {
		return ErrNoShutdown
	}
	return err
}

func failure(code protocol.ErrorCodes, message string) error {
	return &jsonrpc.Error{Code: jsonrpc.Code(code), Message: message}
}

// Requested is of jsonrpc.Handler.
func (s *Server) Requested(_ context.Context, method string, params jsontext.Value) (jsonrpc.Answer, error) {
	s.logTrace("received "+method, params)
	r, ok := s.routes[method]
	if !ok || r.request == nil {
		return nil, failure(protocol.ErrorCodesMethodNotFound, method)
	}
	s.lock.Lock()
	at := s.phase
	s.lock.Unlock()
	first := method == protocol.InitializeRequest.Method()
	switch {
	case at == started && !first:
		return nil, failure(protocol.ErrorCodesServerNotInitialized, msgNotInitalized)
	case at == initialized && first:
		return nil, failure(protocol.ErrorCodesInvalidRequest, msgInitialized)
	case at >= shutDown:
		return nil, failure(protocol.ErrorCodesInvalidRequest, msgShutDown)
	}
	return r.request(s.call(), params)
}

// Notified is of jsonrpc.Handler.
func (s *Server) Notified(_ context.Context, method string, params jsontext.Value) {
	s.logTrace("received "+method, params)
	r, ok := s.routes[method]
	s.lock.Lock()
	at := s.phase
	s.lock.Unlock()
	switch {
	case method == protocol.ExitNotification.Method():
		s.lock.Lock()
		if s.phase = left; at == shutDown {
			s.phase = exited
		}
		s.lock.Unlock()
		s.stop()
	case !ok || r.notify == nil:
		if !strings.HasPrefix(method, optionalPrefix) {
			s.log(protocol.MessageTypeWarning, "not known: "+method)
		}
	case at == initialized:
		if err := r.notify(s, params); err != nil {
			s.log(protocol.MessageTypeError, fmt.Sprintf("%s: %v", method, err))
		}
	}
}

// aside runs something that ends with the server beside the messages.
func (s *Server) aside(do func(ctx context.Context)) {
	s.beside.Go(func() {
		s.kept("beside the messages", func() { do(s.ctx) })
	})
}

// kept does something, and logs it where that panics.
func (s *Server) kept(in string, do func()) {
	err := panics.Caught(func() error {
		do()
		return nil
	})
	if panicked, is := errors.AsType[*panics.Error](err); is {
		s.panicked(in, panicked)
	}
}

func notify[P any](s *Server, m protocol.Notification[P], params P) {
	_ = s.conn.Notify(m.Method(), params)
}

// ask sends the client a request and waits for its answer, so never in the order of the messages.
func ask[P, R any](ctx context.Context, s *Server, m protocol.Request[P, R], params P) (R, error) {
	var result R
	var sent any = params
	if _, none := sent.(protocol.Null); none {
		sent = nil
	}
	raw, err := s.conn.Call(ctx, m.Method(), sent)
	if err != nil {
		return result, err
	}
	if err := protocol.Unmarshal(raw, &result); err != nil {
		return result, fmt.Errorf("%s: %w", m.Method(), err)
	}
	return result, nil
}

func (s *Server) log(kind protocol.MessageType, message string) {
	notify(s, protocol.LogMessageNotification, protocol.LogMessageParams{Type: kind, Message: message})
}

func (s *Server) show(kind protocol.MessageType, message string) {
	notify(s, protocol.ShowMessageNotification, protocol.ShowMessageParams{Type: kind, Message: message})
}

// choose shows a message with something to do about it.
func (s *Server) choose(kind protocol.MessageType, message, action string, do func()) {
	s.aside(func(ctx context.Context) {
		chosen, err := ask(ctx, s, protocol.ShowMessageRequest, protocol.ShowMessageRequestParams{Type: kind, Message: message, Actions: []protocol.MessageActionItem{{Title: action}}})
		if err == nil && chosen != nil && chosen.Title == action {
			do()
		}
	})
}

func (s *Server) logTrace(message string, params jsontext.Value) {
	s.lock.Lock()
	trace := s.trace
	s.lock.Unlock()
	if trace == protocol.TraceValueOff {
		return
	}
	p := protocol.LogTraceParams{Message: message}
	if trace == protocol.TraceValueVerbose {
		p.Verbose = string(params)
	}
	notify(s, protocol.LogTraceNotification, p)
}
