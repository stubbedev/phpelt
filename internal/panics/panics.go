// Package panics keeps what panics from ending the process.
package panics

import (
	"fmt"
	"runtime/debug"

	"github.com/stubbedev/phpkit/session"
)

// Error is a panic, with the stack of where it was.
type Error struct {
	Value any
	Stack []byte
}

func (e *Error) Error() string { return fmt.Sprintf("panicked: %v", e.Value) }

// Caught does something, and gives an Error where that panics.
func Caught(do func() error) (err error) {
	defer func() {
		switch value := recover().(type) {
		case nil:
		case *session.Panic:
			err = &Error{value.Value, value.Stack}
		default:
			err = &Error{value, debug.Stack()}
		}
	}()
	return do()
}
