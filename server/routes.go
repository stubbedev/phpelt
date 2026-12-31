package server

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"reflect"

	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/internal/panics"
	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/protocol"
	"github.com/stubbedev/phpelt/workspace"
)

// route is what a message goes to. A request is prepared in the order of the messages, and what
// that gives answers it beside the later ones.
type route struct {
	message protocol.Message
	request func(c *call, params jsontext.Value) (jsonrpc.Answer, error)
	notify  func(s *Server, params jsontext.Value) error
}

func invalid(m protocol.Message, err error) error {
	return &jsonrpc.Error{Code: jsonrpc.InvalidParams, Message: fmt.Sprintf("%s: %v", m.Method(), err)}
}

func read[P any](m protocol.Message, params jsontext.Value) (P, error) {
	var p P
	if len(params) == 0 {
		return p, nil
	}
	if err := protocol.Unmarshal(params, &p); err != nil {
		return p, invalid(m, err)
	}
	return p, nil
}

// answers routes a request to a function that sees the documents and projects as they were when
// the request came.
func answers[P, R any](m protocol.Request[P, R], answer func(ctx context.Context, c *call, params P) (R, error)) route {
	return route{message: m, request: func(c *call, params jsontext.Value) (jsonrpc.Answer, error) {
		p, err := read[P](m, params)
		if err != nil {
			return nil, err
		}
		return func(ctx context.Context) (any, error) {
			result, err := guard(c.Server, m, func() (R, error) { return answer(ctx, c, p) })
			if errors.Is(err, session.ErrNotAnalysed) {
				var nothing R
				return nothing, nil
			}
			if err != nil {
				return nil, err
			}
			return inParts(c.Server, p, result), nil
		}, nil
	}}
}

// mostAtOnce is how many of a list are sent in one message to a client that takes them in parts.
const mostAtOnce = 256

// inParts sends a long list under the token that the client gave for it, and leaves nothing for the
// answer then, as the protocol has it.
func inParts(s *Server, params, result any) any {
	at, list := reflect.ValueOf(params).FieldByName("PartialResultToken"), reflect.ValueOf(result)
	if !at.IsValid() || at.IsNil() || list.Kind() != reflect.Slice || list.Len() <= mostAtOnce {
		return result
	}
	show := progress{s, nil, at.Interface().(protocol.ProgressToken)}
	for from := 0; from < list.Len(); from += mostAtOnce {
		show.part(list.Slice(from, min(from+mostAtOnce, list.Len())).Interface())
	}
	return reflect.MakeSlice(list.Type(), 0, 0).Interface()
}

// answersFirst routes a request that is answered before the next message is looked at.
func answersFirst[P, R any](m protocol.Request[P, R], answer func(s *Server, params P) (R, error)) route {
	return route{message: m, request: func(c *call, params jsontext.Value) (jsonrpc.Answer, error) {
		p, err := read[P](m, params)
		if err != nil {
			return nil, err
		}
		result, err := guard(c.Server, m, func() (R, error) { return answer(c.Server, p) })
		return func(context.Context) (any, error) { return result, err }, nil
	}}
}

func hears[P any](m protocol.Notification[P], hear func(s *Server, params P) error) route {
	return route{message: m, notify: func(s *Server, params jsontext.Value) error {
		p, err := read[P](m, params)
		if err != nil {
			return err
		}
		_, err = guard(s, m, func() (struct{}, error) { return struct{}{}, hear(s, p) })
		return err
	}}
}

// guard keeps what goes wrong with one message from ending the server.
func guard[R any](s *Server, m protocol.Message, do func() (R, error)) (result R, err error) {
	err = panics.Caught(func() (err error) {
		result, err = do()
		return err
	})
	if panicked, is := errors.AsType[*panics.Error](err); is {
		s.panicked(m.Method(), panicked)
		return result, failure(protocol.ErrorCodesInternalError, fmt.Sprintf("%s: %v", m.Method(), panicked))
	}
	return result, coded(err)
}

// panicked logs a panic with its stack.
func (s *Server) panicked(in string, p *panics.Error) {
	s.log(protocol.MessageTypeError, fmt.Sprintf("%s: %v\n%s", in, p, p.Stack))
}

// coded gives an error the code that the protocol has for it.
func coded(err error) error {
	var known *jsonrpc.Error
	code := protocol.LSPErrorCodesRequestFailed
	switch {
	case err == nil || errors.As(err, &known):
		return err
	case errors.Is(err, context.Canceled), errors.Is(err, jsonrpc.ErrCancelled):
		code = protocol.LSPErrorCodesRequestCancelled
	case errors.Is(err, errModified):
		code = protocol.LSPErrorCodesContentModified
	case errors.Is(err, workspace.ErrClosed):
		code = protocol.LSPErrorCodesServerCancelled
	}
	return &jsonrpc.Error{Code: jsonrpc.Code(code), Message: err.Error()}
}

func table(all []route) map[string]route {
	by := make(map[string]route, len(all))
	for _, r := range all {
		by[r.message.Method()] = r
	}
	return by
}
