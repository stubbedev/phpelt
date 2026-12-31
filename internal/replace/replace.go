// Package replace writes files at once, so that nobody finds a part of one.
package replace

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

const drafts = ".draft-*"

// File writes a file with a mode in place of the one that is there, and leaves that as it is when writing fails.
func File(path string, mode fs.FileMode, write func(io.Writer) error) (err error) {
	draft, err := os.CreateTemp(filepath.Dir(path), drafts)
	if err != nil {
		return err
	}
	if err = errors.Join(write(draft), draft.Chmod(mode), draft.Close()); err == nil {
		err = os.Rename(draft.Name(), path)
	}
	if err != nil {
		return errors.Join(err, os.Remove(draft.Name()))
	}
	return nil
}
