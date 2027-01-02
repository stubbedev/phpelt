// Package indexed opens reports by an index of them, which it keeps for who opens the same report again.
package indexed

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/workspace"
)

// ErrWritten is that a report was written to while it was read.
var ErrWritten = errors.New("the report was written to while it was read")

// Report is a report that is open, with its index.
type Report struct {
	*report.Index
	file *os.File
	was  os.FileInfo
	// kept holds the index where it was known, and version tells of which version of the report it is, or is empty where
	// nothing is kept of it.
	kept    *workspace.Derived
	version string
	keeper  *workspace.Keeper
	path    string
	// unkept is why the index could not be kept.
	unkept error
}

type indexing func(from io.ReaderAt, size int64) (*report.Index, error)

// Open opens a report by its absolute path. Without a keeper, its index is made each time.
func Open(host composer.Host, keeper *workspace.Keeper, path string) (*Report, error) {
	return open(host, keeper, path, report.IndexOf, func(*report.Index) bool { return true })
}

// OpenRun opens a report with an index of what ran.
func OpenRun(host composer.Host, keeper *workspace.Keeper, path string) (*Report, error) {
	return open(host, keeper, path, report.IndexOfRun, (*report.Index).HasRun)
}

func open(host composer.Host, keeper *workspace.Keeper, path string, index indexing, serves func(*report.Index) bool) (*Report, error) {
	r := &Report{keeper: keeper, path: path}
	var kept *workspace.Derived
	is, err := os.Stat(path)
	if at, failed := errors.AsType[*fs.PathError](err); failed {
		at.Op = "open"
		return nil, at
	}
	// What a pipe gives is there once.
	if keeper != nil && is.Mode().IsRegular() {
		if kept, err = keeper.Derived(host, workspace.DerivedIndex, filepath.Dir(path), path); err != nil {
			return nil, err
		}
		if err := noted(kept.Host(), path); err != nil {
			return nil, errors.Join(err, kept.Close())
		}
	}
	if err := r.read(kept, index, serves); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// noted has the host note the file, so that what is made of it from here on rests on what is there now.
func noted(host composer.Host, path string) error {
	file, err := host.FS.Open(hostfs.Name(path))
	if err != nil {
		return err
	}
	return file.Close()
}

func (r *Report) read(kept *workspace.Derived, index indexing, serves func(*report.Index) bool) (err error) {
	r.kept = kept
	if r.file, err = files.Open(r.path); err != nil {
		return err
	}
	if r.was, err = r.file.Stat(); err != nil {
		return err
	}
	if !r.was.Mode().IsRegular() {
		text, err := io.ReadAll(r.file)
		if err != nil {
			return err
		}
		r.Index, err = index(bytes.NewReader(text), int64(len(text)))
		return err
	}
	// The file that is open is the one of the index only where that still stands.
	if kept != nil && kept.Stands() {
		r.Index, err = report.StoredIndex(r.file, kept.Data())
		if err == nil && serves(r.Index) {
			r.version = kept.Version()
			return nil
		}
		if err != nil && !errors.Is(err, report.ErrNotStored) {
			return err
		}
	}
	if r.Index, err = index(r.file, r.was.Size()); err != nil {
		return err
	}
	if kept != nil {
		r.kept = nil
		r.version, r.unkept = kept.Keep(r.Store)
	}
	return nil
}

// Unwritten is ErrWritten where somebody wrote to the report since it was opened, so that what was read of it may be anything.
func (r *Report) Unwritten() error {
	if !r.was.Mode().IsRegular() {
		return nil
	}
	now, err := r.file.Stat()
	if err == nil && (now.Size() != r.was.Size() || !now.ModTime().Equal(r.was.ModTime())) {
		err = ErrWritten
	}
	return err
}

// Close ends the use of the report. What its index gave is not good after that.
func (r *Report) Close() error {
	var err error
	if r.file != nil {
		err = r.file.Close()
	}
	if r.kept != nil {
		err = errors.Join(err, r.kept.Close())
	}
	return err
}

// Unkept gives why what was found out of the report could not be kept, which is no error of who reads it.
func (r *Report) Unkept() error { return r.unkept }

// compared is what is kept of the files that were compared with a report. What these were read from tells which they are.
type compared struct {
	// Report is the version of the report.
	Report string `json:"report"`
	// Others are files that were asked for and not found to have the text that the report is of, sorted.
	Others []string `json:"others"`
}

// Compared gives use the files on disk, of which those are known that were compared with the report before and did not change
// since, and keeps which ones were where use finds more of them and gives no error.
func (r *Report) Compared(host composer.Host, dir string, of *change.Change, use func(impact.Disk) error) error {
	if r.version == "" {
		return use(impact.Anew(of))
	}
	kept, err := r.keeper.Derived(host, workspace.DerivedBaseline, dir, r.path)
	if err != nil {
		return err
	}
	same := map[string]bool{}
	if data := kept.Data(); data != nil {
		var was compared
		if err := json.Unmarshal(data, &was); err != nil {
			return errors.Join(fmt.Errorf("%s: %w", r.path, err), kept.Close())
		}
		if was.Report == r.version {
			for path := range kept.Asked() {
				same[path] = true
			}
			changed, _ := kept.Changed()
			for _, paths := range [][]string{was.Others, changed} {
				for _, path := range paths {
					delete(same, path)
				}
			}
		}
	}
	more := false
	if err := use(impact.Disk{FS: kept.Host().FS, Same: func(path string) bool { return same[path] }, Found: func(path string) {
		same[path], more = true, true
	}}); err != nil || !more {
		return errors.Join(err, kept.Close())
	}
	now := compared{Report: r.version, Others: []string{}}
	for path := range kept.Asked() {
		if !same[path] {
			now.Others = append(now.Others, path)
		}
	}
	slices.Sort(now.Others)
	now.Others = slices.Compact(now.Others)
	text, err := json.Marshal(now)
	if err != nil {
		return errors.Join(err, kept.Close())
	}
	_, r.unkept = kept.Keep(func(to io.Writer) error {
		_, err := to.Write(text)
		return err
	})
	return nil
}
