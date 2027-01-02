package files

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	// patience is how long to wait for others to be done with a file, and pause how long at first.
	patience = 2 * time.Second
	pause    = time.Millisecond
)

// busy tells of an error that is there while another one has a file open or mapped, or is removing it.
func busy(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) || errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_USER_MAPPED_FILE)
}

// patiently does something again while others are at the same files.
func patiently(do func() error) error {
	until := time.Now().Add(patience)
	for next := pause; ; next *= 2 {
		err := do()
		if !busy(err) || time.Now().Add(next).After(until) {
			return err
		}
		time.Sleep(next)
	}
}

func move(from, to string) error {
	return patiently(func() error { return os.Rename(from, to) })
}

// place moves a file to where another one may be. That gets another name first where it is open or mapped, as Windows lets
// nothing take the place of it then.
func place(from, to string) error {
	return patiently(func() error {
		err := os.Rename(from, to)
		if !busy(err) {
			return err
		}
		was := beside(to)
		if os.Rename(to, was) != nil {
			return err
		}
		if err := os.Rename(from, to); err != nil {
			return errors.Join(err, putBack(was, to))
		}
		return left(os.Remove(was))
	})
}

// putBack gives a file its name again, unless there is a newer one of that name.
func putBack(was, name string) error {
	from, err := windows.UTF16PtrFromString(was)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	if err = windows.MoveFileEx(from, to, 0); errors.Is(err, fs.ErrExist) {
		return left(os.Remove(was))
	}
	return err
}

// left takes a file that is still in use as removed, and one that another process removed.
func left(err error) error {
	if busy(err) || errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// Remove removes a file that others may have mapped. Until they are done that stays there as an unfinished one.
func Remove(path string) error {
	err := os.Remove(path)
	switch {
	case !busy(err):
		return err
	case Unfinished(path):
		return nil
	}
	return os.Rename(path, beside(path))
}

// Read reads a file that others may be replacing.
func Read(path string) (text []byte, err error) {
	err = patiently(func() error {
		text, err = os.ReadFile(path) //nolint:gosec // The caller names the file.
		return err
	})
	return text, err
}

// Open opens a file to read, in the place of which others may put another one meanwhile.
func Open(path string) (file *os.File, err error) {
	err = patiently(func() error {
		file, err = openOnce(path)
		return err
	})
	return file, err
}

// openOnce lets others delete the file, which giving it another name needs as well.
func openOnce(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	file, err := windows.CreateFile(name, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &fs.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(file), path), nil
}

// view is a file that is mapped at an address, or an empty one.
type view struct {
	at   uintptr
	size uint64
}

func (v view) Bytes() []byte {
	return unsafe.Slice(*(**byte)(unsafe.Pointer(&v.at)), v.size) //nolint:gosec // The view is as long as the file was when it was mapped.
}

func (v view) Close() error {
	if v.size == 0 {
		return nil
	}
	return windows.UnmapViewOfFile(v.at)
}

// Map maps a file, which others may give another name meanwhile, or put another one in the place of.
func Map(path string) (mapped Mapped, err error) {
	err = patiently(func() error {
		mapped, err = mapOnce(path)
		return err
	})
	return mapped, err
}

func mapOnce(path string) (mapped Mapped, err error) {
	file, err := openOnce(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	is, err := file.Stat()
	if err != nil {
		return nil, err
	}
	size := uint64(is.Size())
	if size == 0 {
		return view{}, nil
	}
	section, err := windows.CreateFileMapping(windows.Handle(file.Fd()), nil, windows.PAGE_READONLY, 0, 0, nil)
	if err != nil {
		return nil, &fs.PathError{Op: "map", Path: path, Err: err}
	}
	defer func() { err = errors.Join(err, windows.CloseHandle(section)) }()
	at, err := windows.MapViewOfFile(section, windows.FILE_MAP_READ, 0, 0, uintptr(size))
	if err != nil {
		return nil, &fs.PathError{Op: "map", Path: path, Err: err}
	}
	return view{at, size}, nil
}

// Scratch gives a new file that is gone once it is closed.
func Scratch(name string) (*os.File, error) {
	return os.OpenFile(filepath.Join(os.TempDir(), free(name)), os.O_CREATE|os.O_EXCL|os.O_RDWR|windows.FILE_FLAG_DELETE_ON_CLOSE, 0o600)
}
