// Package latest tells what the last report of a project says of its files as they are now, while they are edited.
//
// A report is of one text of each file. Where that text is known, what the report says of it is evaluated once and moved
// along with the lines that are still there. What was changed since is said to be so, and never guessed at.
package latest

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/report"
)

// ErrReplaced is given for a report that is no longer the last one, or whose file was written over.
var ErrReplaced = errors.New("the report was written over")

// Project gives the code of the project that a report is of.
type Project interface {
	// Disk gives a file as it is on disk.
	Disk(path string) (string, error)
	// Code lends use a text that a file has or had.
	Code(path, src string, use func(*gate.Code) error) error
}

// Texts are texts that files had, by their paths.
type Texts map[string][]string

func (t Texts) add(path, src string) {
	if !slices.Contains(t[path], src) {
		t[path] = append(t[path], src)
	}
}

// Report is a report that is open. It holds what it says only of the files that were asked for.
type Report struct {
	dir   string
	info  fs.FileInfo
	index *report.Index

	// reading is held to read from the file, and to close it.
	reading sync.RWMutex
	file    *os.File
	closed  bool

	lock  sync.Mutex
	kept  Texts
	files map[string]*known
}

// Open goes over the report in a file once. The project is in the directory dir, and kept has texts of its files that may
// be those of the report, though they are not on disk any more.
func Open(path, dir string, kept Texts) (*Report, error) {
	// A file that is opened below its directory can be replaced meanwhile on every system.
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenInRoot(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	r := &Report{dir: dir, file: file, kept: kept, files: map[string]*known{}}
	if r.info, err = file.Stat(); err == nil {
		r.index, err = report.IndexOf(file, r.info.Size())
	}
	if err == nil {
		err = r.unwritten()
	}
	if err != nil {
		return nil, errors.Join(fmt.Errorf("%s: %w", path, err), file.Close())
	}
	return r, nil
}

// Header gives how the report was made.
func (r *Report) Header() report.Header { return r.index.Header() }

// Same tells whether a file is the one that the report was read from, as it was then.
func (r *Report) Same(now fs.FileInfo) bool {
	return os.SameFile(r.info, now) && r.info.Size() == now.Size() && r.info.ModTime().Equal(now.ModTime())
}

// Close waits for those that read, after which files that were not asked for before are not known.
func (r *Report) Close() error {
	r.reading.Lock()
	defer r.reading.Unlock()
	r.closed = true
	return r.file.Close()
}

// unwritten checks that nobody wrote into the file since it was opened.
func (r *Report) unwritten() error {
	now, err := r.file.Stat()
	if err == nil && !r.Same(now) {
		err = ErrReplaced
	}
	return err
}

// Read lends use the whole report.
func (r *Report) Read(use func(io.Reader) error) error {
	r.reading.RLock()
	defer r.reading.RUnlock()
	if r.closed {
		return ErrReplaced
	}
	if err := r.unwritten(); err != nil {
		return err
	}
	return errors.Join(use(io.NewSectionReader(r.file, 0, r.info.Size())), r.unwritten())
}

// name gives the path that the report has for a file, if it has the file.
func (r *Report) name(path string) (string, bool) {
	base := r.index.Header().Base
	if base.Elsewhere(r.dir) {
		below, err := filepath.Rel(r.dir, path)
		return filepath.ToSlash(below), err == nil && r.index.Has(filepath.ToSlash(below))
	}
	if name, inside := base.Name(path); inside && r.index.Has(name) {
		return name, true
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	name, inside := base.Name(real)
	return name, inside && r.index.Has(name)
}

// ran reads what the report has of a file, or nil.
func (r *Report) ran(path string) (*report.File, error) {
	name, has := r.name(path)
	if !has {
		return nil, nil
	}
	ran := new(report.File)
	err := r.Read(func(io.Reader) error { return r.index.Read(name, ran) })
	return ran, err
}

func (r *Report) known(path string) *known {
	r.lock.Lock()
	defer r.lock.Unlock()
	k := r.files[path]
	if k == nil {
		k = &known{}
		r.files[path] = k
	}
	return k
}

// Unsound is that what the report has of a file cannot be used. It is told once, after which the report does not have the
// file.
type Unsound struct {
	Path string
	Err  error
}

func (u *Unsound) Error() string { return fmt.Sprintf("the report of %s: %v", u.Path, u.Err) }

func (u *Unsound) Unwrap() error { return u.Err }

// Of tells what the report says of a file with the text that it has now. It is nil for a file that the report does not
// have.
func (r *Report) Of(path, now string, project Project) (*File, error) {
	k := r.known(path)
	k.lock.Lock()
	defer k.lock.Unlock()
	if !k.read {
		ran, err := r.ran(path)
		if errors.Is(err, ErrReplaced) {
			return nil, err
		}
		if k.read = true; err != nil {
			return nil, &Unsound{path, err}
		}
		k.ran = ran
	}
	if k.ran == nil {
		return nil, nil
	}
	if k.last != nil && k.text == now {
		return k.last, nil
	}
	if k.evaluated == nil {
		src, found, err := r.text(path, now, k, project)
		if err != nil {
			return nil, err
		}
		if !found {
			k.text, k.last = now, &File{Older: true}
			return k.last, nil
		}
		err = k.evaluate(path, src, r.index.Header().Tests, project)
		if _, unsound := errors.AsType[*Unsound](err); unsound {
			k.ran = nil
		}
		if err != nil {
			return nil, err
		}
	}
	k.text, k.last = now, k.evaluated.in(now)
	return k.last, nil
}

// text looks for the text that the report is of.
func (r *Report) text(path, now string, k *known, project Project) (src string, found bool, err error) {
	is := func(src string) bool { return report.DigestOf([]byte(src)) == k.ran.Digest() }
	if is(now) {
		return now, true, nil
	}
	if k.searched {
		return "", false, nil
	}
	k.searched = true
	r.lock.Lock()
	kept := r.kept[path]
	r.lock.Unlock()
	if i := slices.IndexFunc(kept, is); i >= 0 {
		return kept[i], true, nil
	}
	src, err = project.Disk(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	return src, err == nil && is(src), err
}

// Forget lets go of what is held of a file.
func (r *Report) Forget(path string) {
	r.lock.Lock()
	defer r.lock.Unlock()
	delete(r.files, path)
	delete(r.kept, path)
}

// Texts gives the texts of files that a later report may be of as well: those that this one is of.
func (r *Report) Texts() Texts {
	r.lock.Lock()
	files := maps.Clone(r.files)
	r.lock.Unlock()
	texts := Texts{}
	for path, k := range files {
		k.lock.Lock()
		if k.evaluated != nil {
			texts.add(path, k.evaluated.src)
		}
		k.lock.Unlock()
	}
	return texts
}

// Since has a change begin at the code of the report where the text of that is known, instead of at a commit.
func (r *Report) Since(of *change.Change) error {
	texts := r.Texts()
	r.lock.Lock()
	for path, kept := range r.kept {
		for _, src := range kept {
			texts.add(path, src)
		}
	}
	r.lock.Unlock()
	for _, f := range slices.Clone(of.Files) {
		path := change.Path(f)
		if f.After != nil {
			texts.add(path, f.After.Src)
		}
		ran, err := r.ran(path)
		if err != nil {
			return err
		}
		is := func(src string) bool { return report.DigestOf([]byte(src)) == ran.Digest() }
		if ran == nil || f.Before != nil && is(f.Before.Src) {
			continue
		}
		if i := slices.IndexFunc(texts[path], is); i >= 0 {
			of.From(path, texts[path][i])
		}
	}
	return nil
}
