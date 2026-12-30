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

// begin shows that a project is being read.
func (t *progressTokens) begin(s *Server, p *workspace.Project) {
	if !s.client.window.WorkDoneProgress {
		return
	}
	token := protocol.String(fmt.Sprintf("%s-%d", name, t.next.Add(1)))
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

func cancelProgress(*Server, protocol.WorkDoneProgressCancelParams) error { return nil }
