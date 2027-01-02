//go:build !windows

package files

import (
	"errors"
	"os"

	memory "github.com/stubbedev/memory-go"
)

func move(from, to string) error { return os.Rename(from, to) }

// place moves a file to where another one may be.
func place(from, to string) error { return os.Rename(from, to) }

// Remove removes a file that others may have mapped.
func Remove(path string) error { return os.Remove(path) }

// Read reads a file that others may be replacing.
func Read(path string) ([]byte, error) { return os.ReadFile(path) } //nolint:gosec // The caller names the file.

// Open opens a file to read, in the place of which others may put another one meanwhile.
func Open(path string) (*os.File, error) { return os.Open(path) } //nolint:gosec // The caller names the file.

// Map maps a file, which others may give another name meanwhile, or put another one in the place of.
func Map(path string) (Mapped, error) {
	file, err := memory.OpenConstFile(path)
	if err != nil {
		return nil, err
	}
	return file, nil
}

// Scratch gives a new file that is gone once it is closed.
func Scratch(name string) (*os.File, error) {
	file, err := os.CreateTemp("", name+"-*")
	if err != nil {
		return nil, err
	}
	if err := os.Remove(file.Name()); err != nil {
		return nil, errors.Join(err, file.Close())
	}
	return file, nil
}
