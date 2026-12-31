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
)

// Write writes a file at once, so that nobody finds a part of it only. What is no regular file, as a
// pipe, is written to as it is.
func Write(path string, to func(io.Writer) error) (err error) {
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
	name := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+strconv.FormatUint(rand.Uint64(), 36)) //nolint:gosec // The name has to be free, not secret.
	next, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)                                     //nolint:gosec // The umask decides who reads a new file.
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(name))
		}
	}()
	err = Buffered(next, to)
	if err == nil && was != nil {
		err = next.Chmod(was.Mode().Perm())
	}
	if err = errors.Join(err, next.Close()); err != nil {
		return err
	}
	return os.Rename(name, path)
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
