package jsonrpc

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
)

const version = "2.0"

// ID names a request. It is a number or a text, kept as it was written.
type ID string

func numbered(n int64) ID { return ID(strconv.FormatInt(n, 10)) }

func (id ID) MarshalJSONTo(e *jsontext.Encoder) error { return e.WriteValue(jsontext.Value(id)) }

func (id *ID) UnmarshalJSONFrom(d *jsontext.Decoder) error {
	raw, err := d.ReadValue()
	if err != nil {
		return err
	}
	switch raw.Kind() {
	case jsontext.KindNumber, jsontext.KindString, jsontext.KindNull:
	default:
		return fmt.Errorf("%w: the id %s", ErrMessage, raw)
	}
	if err := raw.Canonicalize(); err != nil {
		return err
	}
	*id = ID(raw)
	return nil
}

var ErrMessage = errors.New("not a message of JSON-RPC")

// Code tells what kind of error a response has.
type Code int32

const (
	ParseError     Code = -32700
	InvalidRequest Code = -32600
	MethodNotFound Code = -32601
	InvalidParams  Code = -32602
	InternalError  Code = -32603
)

// Error is what a request is answered with that failed.
type Error struct {
	Code    Code           `json:"code"`
	Message string         `json:"message"`
	Data    jsontext.Value `json:"data,omitzero"`
}

func (e *Error) Error() string { return fmt.Sprintf("%s (%d)", e.Message, e.Code) }

// envelope is any message. A request has a method and an id, a notification only a method, and
// a response only an id.
type envelope struct {
	Version string         `json:"jsonrpc"`
	ID      ID             `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Error   *Error         `json:"error,omitzero"`
}

func parse(body []byte) (envelope, error) {
	var m envelope
	if err := json.Unmarshal(body, &m, jsontext.AllowInvalidUTF8(true)); err != nil {
		return m, fmt.Errorf("%w: %w", ErrMessage, err)
	}
	if m.Version != version || m.Method == "" && m.ID == "" {
		return m, ErrMessage
	}
	return m, nil
}
