package protocol

// Direction tells who sends a message.
type Direction uint8

const (
	ToServer Direction = iota
	ToClient
	BothWays
)

// Message is a request or a notification of the protocol.
type Message interface {
	Method() string
	Direction() Direction
	// Answered tells whether the message is a request.
	Answered() bool
}

type message struct {
	method    string
	direction Direction
	answered  bool
}

func (m message) Method() string       { return m.method }
func (m message) Direction() Direction { return m.direction }
func (m message) Answered() bool       { return m.answered }

// Request is a message with parameters P that is answered with an R.
type Request[P, R any] struct{ message }

// Notification is a message with parameters P that is not answered.
type Notification[P any] struct{ message }
