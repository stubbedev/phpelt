// Package files writes files.
package files

import (
	"bufio"
	"errors"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Write writes a file at once, so that nobody finds a part of it only. What is no regular file, as a
// pipe, is written to as it is.
func Write(path string, to func(io.Writer) error) error {
	was, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !was.Mode().IsRegular():
		out, err := os.OpenFile(path, os.O_WRONLY, 0) //nolint:gosec // The user names the file.
		if err != nil {
			return err
		}
		return errors.Join(Buffered(out, to), out.Close())
	default:
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
	}
	return replace(path, func(next *os.File) error {
		if was == nil {
			return nil
		}
		return next.Chmod(was.Mode().Perm())
	}, to)
}

// WriteAs is Write for a file that has a mode of its own, whatever is there.
func WriteAs(path string, mode fs.FileMode, to func(io.Writer) error) error {
	return replace(path, func(next *os.File) error { return next.Chmod(mode) }, to)
}

func replace(path string, permit func(next *os.File) error, to func(io.Writer) error) (err error) {
	name := beside(path)
	next, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666) //nolint:gosec // The umask decides who reads a new file.
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(name))
		}
	}()
	if err = errors.Join(Buffered(next, to), permit(next), next.Close()); err != nil {
		return err
	}
	return place(name, path)
}

// Mapped is a file whose bytes are there until it is closed.
type Mapped interface {
	Bytes() []byte
	Close() error
}

// unfinished begins the names of files that are being written.
const unfinished = "."

// Unfinished tells whether a file is one that is being written, of those in a directory where all files are written here
// and none has a name that begins with a dot.
func Unfinished(path string) bool { return strings.HasPrefix(filepath.Base(path), unfinished) }

// beside gives a free name for what is to take the place of a path.
func beside(path string) string {
	return filepath.Join(filepath.Dir(path), unfinished+free(filepath.Base(path)))
}

func free(name string) string {
	return name + "." + strconv.FormatUint(rand.Uint64(), 36) //nolint:gosec // The name has to be free, not secret.
}

// Buffered writes with few calls to the system.
func Buffered(out io.Writer, to func(io.Writer) error) error {
	const size = 1 << 16
	w := bufio.NewWriterSize(out, size)
	if err := to(w); err != nil {
		return err
	}
	return w.Flush()
}
