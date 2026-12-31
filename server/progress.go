package server

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"

	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// progress reports what a request found so far, and that it is at work, under the tokens that the
// client gave.
type progress struct {
	s              *Server
	work, partials protocol.ProgressToken
}

func (s *Server) report(token protocol.ProgressToken, value any) {
	if token == nil {
		return
	}
	raw, err := protocol.Marshal(value)
	if err != nil {
		s.log(protocol.MessageTypeError, err.Error())
		return
	}
	notify(s, protocol.ProgressNotification, protocol.ProgressParams{Token: token, Value: raw})
}

func (p progress) begin(title string) {
	p.s.report(p.work, protocol.WorkDoneProgressBegin{Title: title})
}
func (p progress) end() { p.s.report(p.work, protocol.WorkDoneProgressEnd{}) }

// part sends some of the result, and tells whether the client takes it so.
func (p progress) part(value any) bool {
	p.s.report(p.partials, value)
	return p.partials != nil
}

// progressTokens are of the work that the server began by itself.
type progressTokens struct {
	next atomic.Int32
	lock sync.Mutex
	of   map[*workspace.Project]protocol.ProgressToken
}

func (t *progressTokens) make() protocol.ProgressToken {
	return protocol.String(fmt.Sprintf("%s-%d", name, t.next.Add(1)))
}

// begin shows that a project is being read.
func (t *progressTokens) begin(s *Server, p *workspace.Project) {
	if !s.client.window.WorkDoneProgress {
		return
	}
	token := t.make()
	t.lock.Lock()
	if t.of == nil {
		t.of = map[*workspace.Project]protocol.ProgressToken{}
	}
	t.of[p] = token
	t.lock.Unlock()
	s.aside(func(ctx context.Context) {
		if _, err := ask(ctx, s, protocol.WorkDoneProgressCreateRequest, protocol.WorkDoneProgressCreateParams{Token: token}); err != nil {
			return
		}
		t.lock.Lock()
		defer t.lock.Unlock()
		if t.of[p] == token {
			s.report(token, protocol.WorkDoneProgressBegin{Title: "Reading " + filepath.Base(p.Dir)})
			t.of[p] = begun{token}
		}
	})
}

// begun is a token under which the client was told of the begin.
type begun struct{ protocol.ProgressToken }

func (t *progressTokens) end(s *Server, p *workspace.Project) {
	t.lock.Lock()
	defer t.lock.Unlock()
	if token, ok := t.of[p].(begun); ok {
		s.report(token.ProgressToken, protocol.WorkDoneProgressEnd{})
	}
	delete(t.of, p)
}

// running has how to end what the client can cancel, by its token.
type running struct {
	lock sync.Mutex
	stop map[string]context.CancelFunc
}

func keyOf(token protocol.ProgressToken) string {
	raw, err := protocol.Marshal(token)
	if err != nil {
		return ""
	}
	return string(raw)
}

// token gives one that the client shows work of the server under, or none where it does not.
func (s *Server) token(ctx context.Context) protocol.ProgressToken {
	if !s.client.window.WorkDoneProgress {
		return nil
	}
	token := s.tokens.make()
	if _, err := ask(ctx, s, protocol.WorkDoneProgressCreateRequest, protocol.WorkDoneProgressCreateParams{Token: token}); err != nil {
		return nil
	}
	return token
}

// working shows that a request is at work until it is done, if there is a token for that. The context ends when the
// client cancels the work.
func (s *Server) working(ctx context.Context, token protocol.ProgressToken, title string) (context.Context, func()) {
	if token == nil {
		return ctx, func() {}
	}
	ctx, stop := context.WithCancel(ctx)
	key := keyOf(token)
	s.running.lock.Lock()
	if s.running.stop == nil {
		s.running.stop = map[string]context.CancelFunc{}
	}
	s.running.stop[key] = stop
	s.running.lock.Unlock()
	s.report(token, protocol.WorkDoneProgressBegin{Title: title, Cancellable: true})
	return ctx, func() {
		stop()
		s.running.lock.Lock()
		delete(s.running.stop, key)
		s.running.lock.Unlock()
		s.report(token, protocol.WorkDoneProgressEnd{})
	}
}

func cancelProgress(s *Server, p protocol.WorkDoneProgressCancelParams) error {
	s.running.lock.Lock()
	stop := s.running.stop[keyOf(p.Token)]
	s.running.lock.Unlock()
	if stop != nil {
		stop()
	}
	return nil
}
