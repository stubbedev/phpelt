package jsonrpc

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"sync"
)

// ErrClosed is given to calls that the other side can no longer answer.
var ErrClosed = errors.New("the connection is closed")

// Answer gives the result of a request.
type Answer func(ctx context.Context) (any, error)

// Handler is what the messages of the other side go to. Both methods are called in the order in
// which the messages came, and hold back the next one until they return.
type Handler interface {
	Notified(ctx context.Context, method string, params jsontext.Value)
	// Requested gives what answers a request. That runs beside other answers and later messages,
	// so what has to be taken from the present state is taken before it is returned.
	Requested(ctx context.Context, method string, params jsontext.Value) (Answer, error)
}

// Conn is one side of a connection.
type Conn struct {
	stream *Stream
	// abandon tells the other side that a call is no longer waited for.
	abandon func(*Conn, ID)

	lock     sync.Mutex
	closed   bool
	next     int64
	pending  map[ID]chan envelope
	running  map[ID]context.CancelCauseFunc
	finished sync.WaitGroup
}

// ErrCancelled is the cause of the end of a request's context when the other side gave it up.
var ErrCancelled = errors.New("the request was cancelled")

func NewConn(stream *Stream, abandon func(*Conn, ID)) *Conn {
	return &Conn{stream: stream, abandon: abandon, pending: map[ID]chan envelope{}, running: map[ID]context.CancelCauseFunc{}}
}

// Serve hands the messages of the other side to a handler until the stream ends or the context is
// done, and waits for the answers that are being made.
func (c *Conn) Serve(ctx context.Context, h Handler) error {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(ctx, func() { _ = c.stream.Close() })
	defer func() {
		stop()
		cancel()
		c.close()
		c.finished.Wait()
	}()
	for ctx.Err() == nil {
		body, err := c.stream.Read()
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				break
			}
			return err
		}
		m, err := parse(body)
		switch {
		case err != nil:
			c.fail(ID(jsontext.Null.String()), &Error{Code: ParseError, Message: err.Error()})
		case m.Method == "":
			c.answered(m)
		case m.ID == "":
			h.Notified(ctx, m.Method, m.Params)
		default:
			c.request(ctx, h, m)
		}
	}
	return ctx.Err()
}

func (c *Conn) request(ctx context.Context, h Handler, m envelope) {
	ctx, cancel := context.WithCancelCause(ctx)
	c.lock.Lock()
	c.running[m.ID] = cancel
	c.lock.Unlock()
	answer, err := h.Requested(ctx, m.Method, m.Params)
	c.finished.Go(func() {
		var result any
		if err == nil {
			result, err = answer(ctx)
		}
		c.lock.Lock()
		delete(c.running, m.ID)
		c.lock.Unlock()
		cancel(nil)
		c.reply(m.ID, result, err)
	})
}

func (c *Conn) reply(id ID, result any, err error) {
	if err == nil {
		var raw []byte
		if raw, err = json.Marshal(result); err == nil {
			c.send(envelope{Version: version, ID: id, Result: raw})
			return
		}
	}
	var failed *Error
	if !errors.As(err, &failed) {
		failed = &Error{Code: InternalError, Message: err.Error()}
	}
	c.fail(id, failed)
}

func (c *Conn) fail(id ID, err *Error) { c.send(envelope{Version: version, ID: id, Error: err}) }

// send writes a message. When that fails, reading does too and ends the connection.
func (c *Conn) send(m envelope) {
	if body, err := json.Marshal(m, jsontext.AllowInvalidUTF8(true)); err == nil {
		_ = c.stream.Write(body)
	}
}

// Cancel ends the context of a request that the other side sent.
func (c *Conn) Cancel(id ID) {
	c.lock.Lock()
	cancel := c.running[id]
	c.lock.Unlock()
	if cancel != nil {
		cancel(ErrCancelled)
	}
}

func (c *Conn) answered(m envelope) {
	c.lock.Lock()
	waiting := c.pending[m.ID]
	delete(c.pending, m.ID)
	c.lock.Unlock()
	if waiting != nil {
		waiting <- m
	}
}

func (c *Conn) close() {
	c.lock.Lock()
	defer c.lock.Unlock()
	c.closed = true
	for id, waiting := range c.pending {
		delete(c.pending, id)
		close(waiting)
	}
}

// Notify sends a notification. Params are left out when nil.
func (c *Conn) Notify(method string, params any) error {
	raw, err := marshalParams(method, params)
	if err != nil {
		return err
	}
	body, err := json.Marshal(envelope{Version: version, Method: method, Params: raw}, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return err
	}
	return c.stream.Write(body)
}

// Call sends a request and waits for its answer.
func (c *Conn) Call(ctx context.Context, method string, params any) (jsontext.Value, error) {
	raw, err := marshalParams(method, params)
	if err != nil {
		return nil, err
	}
	waiting := make(chan envelope, 1)
	c.lock.Lock()
	if c.closed {
		c.lock.Unlock()
		return nil, fmt.Errorf("%s: %w", method, ErrClosed)
	}
	c.next++
	id := numbered(c.next)
	c.pending[id] = waiting
	c.lock.Unlock()
	body, err := json.Marshal(envelope{Version: version, ID: id, Method: method, Params: raw}, jsontext.AllowInvalidUTF8(true))
	if err == nil {
		err = c.stream.Write(body)
	}
	if err != nil {
		c.forget(id)
		return nil, fmt.Errorf("%s: %w", method, err)
	}
	select {
	case m, ok := <-waiting:
		switch {
		case !ok:
			return nil, fmt.Errorf("%s: %w", method, ErrClosed)
		case m.Error != nil:
			return nil, fmt.Errorf("%s: %w", method, m.Error)
		}
		return m.Result, nil
	case <-ctx.Done():
		c.forget(id)
		c.abandon(c, id)
		return nil, context.Cause(ctx)
	}
}

func (c *Conn) forget(id ID) {
	c.lock.Lock()
	defer c.lock.Unlock()
	delete(c.pending, id)
}

func marshalParams(method string, params any) (jsontext.Value, error) {
	if params == nil {
		return nil, nil
	}
	raw, err := json.Marshal(params, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return nil, fmt.Errorf("%s: writing the parameters: %w", method, err)
	}
	return raw, nil
}
