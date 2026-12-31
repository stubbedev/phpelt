package files

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// Directory is one that is being written. No file of it can be outside it.
type Directory struct{ root *os.Root }

// Create writes a new file by its path in the directory, with slashes.
func (d Directory) Create(name string, to func(io.Writer) error) error {
	if err := d.root.MkdirAll(filepath.FromSlash(path.Dir(name)), 0o777); err != nil {
		return err
	}
	out, err := d.root.OpenFile(filepath.FromSlash(name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)
	if err != nil {
		return err
	}
	return errors.Join(Buffered(out, to), out.Close())
}

// WriteDirectory writes a whole directory or nothing. One that is there is replaced if each file in it
// is one that owns takes, by its path in the directory with slashes, so that no other work is lost.
func WriteDirectory(at string, owns func(path string) bool, to func(Directory) error) (err error) {
	was, err := os.Stat(at)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !was.IsDir():
		return fmt.Errorf("%s is no directory", at)
	default:
		if at, err = filepath.EvalSymlinks(at); err != nil {
			return err
		}
		if err := onlyOwn(at, owns); err != nil {
			return err
		}
	}
	next := beside(at)
	if err := os.Mkdir(next, 0o777); err != nil { //nolint:gosec // The umask decides who reads a new directory.
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(next))
		}
	}()
	if err := fill(next, to); err != nil {
		return err
	}
	if was == nil {
		return os.Rename(next, at)
	}
	if err := os.Chmod(next, was.Mode().Perm()); err != nil {
		return err
	}
	old := beside(at)
	if err := os.Rename(at, old); err != nil {
		return err
	}
	if err := os.Rename(next, at); err != nil {
		return errors.Join(err, os.Rename(old, at))
	}
	return os.RemoveAll(old)
}

func fill(name string, to func(Directory) error) error {
	root, err := os.OpenRoot(name)
	if err != nil {
		return err
	}
	return errors.Join(to(Directory{root}), root.Close())
}

func onlyOwn(at string, owns func(path string) bool) error {
	return fs.WalkDir(os.DirFS(at), ".", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && !owns(name) {
			err = fmt.Errorf("%s has %s, which would be lost: name a directory of its own", at, name)
		}
		return err
	})
}
