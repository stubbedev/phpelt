package change

import (
	"cmp"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/stubbedev/phpkit/hostfs"
)

// overlay has texts by their absolute path, or nil for a file that is not there.
type overlay map[string]*string

// layered are the files of a disk with some of them in another version.
type layered struct {
	disk fs.FS
	over overlay
}

const (
	overlaid     = 0o644
	overlaidDirs = fs.ModeDir | 0o755
)

// info describes a file of an overlay, or a directory that only it has.
type info struct {
	name string
	size int64
	mode fs.FileMode
}

func (i info) Name() string               { return i.name }
func (i info) Size() int64                { return i.size }
func (i info) Mode() fs.FileMode          { return i.mode }
func (i info) ModTime() time.Time         { return time.Time{} }
func (i info) IsDir() bool                { return i.mode.IsDir() }
func (i info) Sys() any                   { return nil }
func (i info) Type() fs.FileMode          { return i.mode.Type() }
func (i info) Info() (fs.FileInfo, error) { return i, nil }

type opened struct {
	info
	*strings.Reader
}

func (o opened) Stat() (fs.FileInfo, error) { return o.info, nil }
func (o opened) Close() error               { return nil }

// Size is of both parts, which say the same.
func (o opened) Size() int64 { return o.size }

func missing(op, name string) error { return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist} }

// find gives what the overlay has for a name, if it says anything of it.
func (l layered) find(op, name string) (text string, is info, known bool, err error) {
	src, known := l.over[hostfs.Abs(name)]
	switch {
	case !known:
		return "", info{}, false, nil
	case src == nil:
		return "", info{}, true, missing(op, name)
	}
	return *src, info{path.Base(name), int64(len(*src)), overlaid}, true, nil
}

func (l layered) Open(name string) (fs.File, error) {
	if text, is, known, err := l.find("open", name); known {
		return opened{is, strings.NewReader(text)}, err
	}
	return l.disk.Open(name)
}

func (l layered) ReadFile(name string) ([]byte, error) {
	if text, _, known, err := l.find("read", name); known {
		return []byte(text), err
	}
	return fs.ReadFile(l.disk, name)
}

func (l layered) Stat(name string) (fs.FileInfo, error) { return l.stat(name, fs.Stat) }

func (l layered) Lstat(name string) (fs.FileInfo, error) { return l.stat(name, fs.Lstat) }

func (l layered) ReadLink(name string) (string, error) { return fs.ReadLink(l.disk, name) }

func (l layered) stat(name string, disk func(fs.FS, string) (fs.FileInfo, error)) (fs.FileInfo, error) {
	if _, is, known, err := l.find("stat", name); known {
		return is, err
	}
	found, err := disk(l.disk, name)
	if err != nil && len(l.entries(name)) > 0 {
		return info{name: path.Base(name), mode: overlaidDirs}, nil
	}
	return found, err
}

// entries gives what the overlay has in a directory, with those below it that lead to a file.
func (l layered) entries(name string) map[string]*info {
	dir := hostfs.Abs(name)
	found := map[string]*info{}
	for file, src := range l.over {
		below, is := hostfs.Within(dir, file)
		if !is {
			continue
		}
		first, _, deeper := strings.Cut(filepath.ToSlash(below), "/")
		switch {
		case deeper && src != nil:
			found[first] = &info{name: first, mode: overlaidDirs}
		case !deeper && src != nil:
			found[first] = &info{first, int64(len(*src)), overlaid}
		case !deeper:
			found[first] = nil
		}
	}
	return found
}

func (l layered) ReadDir(name string) ([]fs.DirEntry, error) {
	over := l.entries(name)
	entries, err := fs.ReadDir(l.disk, name)
	if err != nil && len(over) == 0 {
		return entries, err
	}
	entries = slices.DeleteFunc(entries, func(e fs.DirEntry) bool {
		is, known := over[e.Name()]
		if known && is != nil && is.IsDir() {
			delete(over, e.Name())
			return false
		}
		return known
	})
	for _, is := range over {
		if is != nil {
			entries = append(entries, is)
		}
	}
	slices.SortFunc(entries, func(x, y fs.DirEntry) int { return cmp.Compare(x.Name(), y.Name()) })
	return entries, nil
}

var (
	_ fs.ReadDirFS  = layered{}
	_ fs.ReadFileFS = layered{}
	_ fs.StatFS     = layered{}
	_ fs.ReadLinkFS = layered{}
	_ io.Reader     = opened{}
)
