// Package jsonrpc exchanges JSON-RPC 2.0 messages over a stream, framed as the Language Server
// Protocol has it.
package jsonrpc

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
)

const (
	headerLength    = "Content-Length"
	headerSeparator = ":"
	lineEnd         = "\r\n"
	// maxLength keeps a broken header from asking for all the memory there is.
	maxLength  = 1 << 30
	maxHeader  = 4 << 10
	bufferSize = 64 << 10
)

var (
	ErrHeader = errors.New("a message without a valid Content-Length")
	ErrLong   = errors.New("a message that is too long")
)

// Stream reads and writes the bodies of messages. One goroutine reads, any number write.
type Stream struct {
	in     *bufio.Reader
	out    io.Writer
	closer io.Closer

	lock  sync.Mutex
	frame []byte
}

func NewStream(rw io.ReadWriteCloser) *Stream {
	return &Stream{in: bufio.NewReaderSize(rw, bufferSize), out: rw, closer: rw}
}

func (s *Stream) Close() error { return s.closer.Close() }

// Read gives the next body, or io.EOF when the stream ends between two.
func (s *Stream) Read() ([]byte, error) {
	length, err := s.header()
	if err != nil {
		return nil, err
	}
	body := make([]byte, length)
	if _, err := io.ReadFull(s.in, body); err != nil {
		return nil, fmt.Errorf("reading a message of %d bytes: %w", length, noEOF(err))
	}
	return body, nil
}

func (s *Stream) header() (int, error) {
	length, read := -1, 0
	for {
		line, err := s.in.ReadSlice('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && read+len(line) == 0 {
				return 0, io.EOF
			}
			return 0, fmt.Errorf("reading a header: %w", noEOF(err))
		}
		if read += len(line); read > maxHeader {
			return 0, ErrHeader
		}
		text := strings.TrimRight(string(line), lineEnd)
		if text == "" {
			break
		}
		name, value, _ := strings.Cut(text, headerSeparator)
		if !strings.EqualFold(strings.TrimSpace(name), headerLength) {
			continue
		}
		if length, err = strconv.Atoi(strings.TrimSpace(value)); err != nil || length < 0 {
			return 0, fmt.Errorf("%w: %q", ErrHeader, text)
		}
	}
	switch {
	case length < 0:
		return 0, ErrHeader
	case length > maxLength:
		return 0, fmt.Errorf("%w: %d bytes", ErrLong, length)
	}
	return length, nil
}

func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// Write sends a body with its header in one piece.
func (s *Stream) Write(body []byte) error {
	s.lock.Lock()
	defer s.lock.Unlock()
	s.frame = append(s.frame[:0], headerLength+headerSeparator+" "...)
	s.frame = strconv.AppendInt(s.frame, int64(len(body)), 10)
	s.frame = append(s.frame, lineEnd+lineEnd...)
	s.frame = append(s.frame, body...)
	_, err := s.out.Write(s.frame)
	if cap(s.frame) > bufferSize {
		s.frame = nil
	}
	return err
}
