package protocol

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
)

type (
	DocumentURI string
	URI         string

	// LSPAny is any JSON value, as it was written.
	LSPAny = jsontext.Value

	String  string
	Integer int32
	Boolean bool

	// Offsets are the start and the end of a part of a label.
	Offsets [2]uint32

	EmptyObject struct{}

	// Null is what a message has that takes no parameters, or gives no result.
	Null struct{}
)

var (
	ErrLiteral = errors.New("another value than the only one allowed")
	ErrNoArm   = errors.New("a value that is none of those allowed")
)

func (Null) MarshalJSONTo(e *jsontext.Encoder) error { return e.WriteToken(jsontext.Null) }

func (Null) UnmarshalJSONFrom(d *jsontext.Decoder) error { return d.SkipValue() }

func readLiteral(d *jsontext.Decoder, want string) error {
	t, err := d.ReadToken()
	if err != nil {
		return err
	}
	if t.Kind() != jsontext.KindString || t.String() != want {
		return fmt.Errorf("%w: %s, not %s", ErrLiteral, t, want)
	}
	return nil
}

// Marshal writes a value of the protocol.
func Marshal(v any) ([]byte, error) { return json.Marshal(v) }

// Unmarshal reads a value of the protocol. What it does not know is left out, as the specification asks.
func Unmarshal(data []byte, v any) error {
	return json.Unmarshal(data, v, json.WithUnmarshalers(unions), jsontext.AllowInvalidUTF8(true))
}

// arm is one of the types that a union may be.
type arm[U any] struct {
	kind  jsontext.Kind
	shape shape
	read  func(*jsontext.Decoder, *U) error
}

// shape tells objects apart. For an array it is that of its items.
type shape struct {
	known, required []string
	literals        map[string]string
}

func oneOf[U any](arms ...arm[U]) *json.Unmarshalers {
	return json.UnmarshalFromFunc(func(d *jsontext.Decoder, to *U) error {
		kind := d.PeekKind()
		if kind == jsontext.KindNull {
			var none U
			*to = none
			return d.SkipValue()
		}
		if kind == jsontext.KindFalse {
			kind = jsontext.KindTrue
		}
		candidates := slices.DeleteFunc(slices.Clone(arms), func(a arm[U]) bool { return a.kind != kind })
		switch {
		case kind == jsontext.KindInvalid:
			_, err := d.ReadToken()
			return err
		case len(candidates) == 0:
			return fmt.Errorf("%w: %s", ErrNoArm, kind)
		case len(candidates) == 1:
			return candidates[0].read(d, to)
		}
		raw, err := d.ReadValue()
		if err != nil {
			return err
		}
		best, err := closest(candidates, raw)
		if err != nil {
			return err
		}
		return best.read(jsontext.NewDecoder(bytes.NewReader(raw), d.Options()), to)
	})
}

// closest picks the arm that has the most of the names in an object, among those whose
// required names are all there.
func closest[U any](arms []arm[U], raw jsontext.Value) (arm[U], error) {
	names, err := namesIn(raw)
	if err != nil {
		return arm[U]{}, err
	}
	best, most := -1, -1
	for i, a := range arms {
		if n := a.shape.match(names); n > most {
			best, most = i, n
		}
	}
	if best < 0 {
		return arm[U]{}, fmt.Errorf("%w: %.80s", ErrNoArm, raw)
	}
	return arms[best], nil
}

// match counts the names that an object has of the shape, or is negative when the object is another.
func (s shape) match(names map[string]jsontext.Value) int {
	if names == nil {
		return 0
	}
	for _, name := range s.required {
		if _, ok := names[name]; !ok {
			return -1
		}
	}
	for name, want := range s.literals {
		if text, err := jsontext.AppendUnquote(nil, names[name]); err != nil || string(text) != want {
			return -1
		}
	}
	found := 0
	for _, name := range s.known {
		if _, ok := names[name]; ok {
			found++
		}
	}
	return found
}

// namesIn gives the members of an object, or of the first item of an array. They are nil for an empty array.
func namesIn(raw jsontext.Value) (map[string]jsontext.Value, error) {
	var names map[string]jsontext.Value
	if raw.Kind() == jsontext.KindBeginArray {
		var items []jsontext.Value
		if err := json.Unmarshal(raw, &items); err != nil || len(items) == 0 {
			return nil, err
		}
		raw = items[0]
	}
	if raw.Kind() != jsontext.KindBeginObject {
		return nil, nil
	}
	return names, json.Unmarshal(raw, &names)
}

func pointer[T, U any](d *jsontext.Decoder, to *U) error {
	v := new(T)
	if err := json.UnmarshalDecode(d, v); err != nil {
		return err
	}
	*to = any(v).(U)
	return nil
}

func value[T, U any](d *jsontext.Decoder, to *U) error {
	var v T
	if err := json.UnmarshalDecode(d, &v); err != nil {
		return err
	}
	*to = any(v).(U)
	return nil
}
