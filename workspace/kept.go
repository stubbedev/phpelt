package workspace

import (
	"bytes"
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/internal/files"
)

const (
	// keptUses and keptFindings are what the names of the files of what is kept end in.
	keptUses     = ".uses"
	keptFindings = ".findings"
	// askedExt is of the file beside, which tells for which version of an edited project somebody asked last.
	askedExt = ".asked"
	// fewChanged is in how many files something may be found anew after an edit without that being worth to keep.
	fewChanged = 200
	// keptFor is how long a project is kept that nobody asks for, and keptMost how many bytes all may take.
	keptFor  = 30 * 24 * time.Hour
	keptMost = 4 << 30
	// usedAgain is how old the time of the last use may be. It is not written each time.
	usedAgain = time.Hour
	// writtenFor is how long a file may take to be written. An older one was left by a process that was killed.
	writtenFor = time.Hour
	// keptFormat begins each file, and is another one whenever the front is.
	keptFormat uint64 = 0x01_74_6c_65_70_68_70
	// wordSize is what the parts of a kept project begin at a multiple of.
	wordSize = 8
)

// Keeper keeps what is known of projects in a directory, so that it need not be found out again for what did not change.
// Of each project it keeps the last of each kind, by what it was looked at with. Any number of processes may use the same
// directory: a file takes the place of another one at once, and who has that open goes on with it.
type Keeper struct {
	dir string
	// build tells this program from all others.
	build string
}

// NewKeeper gives one that keeps projects below a directory.
func NewKeeper(dir string) (*Keeper, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	is, err := os.Stat(program)
	if err != nil {
		return nil, err
	}
	build, err := json.Marshal([]any{program, is.Size(), is.ModTime().UnixNano()})
	return &Keeper{dir, string(build)}, err
}

// keeping is a kind of what is kept of a project, by how that is looked at.
type keeping struct {
	*Keeper
	dir     string
	options Options
	kind    string
	// looked is what all of that kind rests on beside the files: this program, the project, and the options.
	looked string
}

func (k *Keeper) of(dir string, options Options, kind string) (*keeping, error) {
	looked, err := json.Marshal([]any{k.build, dir, options})
	return &keeping{k, dir, options, kind, string(looked)}, err
}

func (k *keeping) path() string {
	of := fnv.New128a()
	_, _ = io.WriteString(of, k.looked)
	return filepath.Join(k.Keeper.dir, hex.EncodeToString(of.Sum(nil))+k.kind)
}

// identity is what is known of a project rests on, with what it was read from.
func (k *keeping) identity(record []byte) string { return k.looked + string(record) }

// keptFront begins the file of a kept project. After it come the directory of that, the record of what it was read from,
// what else is kept, and its state, each from the next multiple of wordSize on.
type keptFront struct{ format, dir, record, beside uint64 }

type kept struct {
	file                       *memory.ConstFile
	dir, record, beside, state []byte
}

// openKept opens a file, or gives nil where there is none or it is none of a kept project.
func openKept(path string) (*kept, error) {
	file, err := memory.OpenConstFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	of := &kept{file: file}
	var front keptFront
	rest := file.Bytes()
	begins := len(memory.BorrowValueBytes(&front))
	if copy(memory.BorrowValueBytes(&front), rest) < begins || front.format != keptFormat {
		return nil, file.Close()
	}
	rest = rest[begins:]
	for _, part := range []struct {
		to   *[]byte
		size uint64
	}{{&of.dir, front.dir}, {&of.record, front.record}, {&of.beside, front.beside}} {
		if part.size > uint64(len(rest)) || filled(part.size) > uint64(len(rest)) {
			return nil, file.Close()
		}
		*part.to, rest = rest[:part.size], rest[filled(part.size):]
	}
	of.state = rest
	return of, nil
}

// filled gives the length of something with what the next part is to begin after.
func filled(length uint64) uint64 { return (length + wordSize - 1) / wordSize * wordSize }

func (k *kept) Close() error {
	if k == nil {
		return nil
	}
	return k.file.Close()
}

// changes gives the files of a kept project that are others now, or tells that more is.
func (k *kept) changes(host composer.Host) (paths []string, known bool) {
	if k == nil {
		return nil, false
	}
	return composer.Changes(host, k.record)
}

// Reading is a project that is read, with what has to be known to keep it. What it gives may refer to the file that it goes
// on from, and is good until it is closed.
type Reading struct {
	*Opened
	graph     *session.Graph
	keeping   *keeping
	recording *composer.Recording
	was       *kept
	changed   []string
}

// Changed gives the files in which something else may be found than was kept, and tells whether the project goes on from
// that. Else it was read anew.
func (r *Reading) Changed() (paths []string, goesOn bool) { return r.changed, r.was != nil }

// Close ends the use of the project.
func (r *Reading) Close() error {
	was := r.was
	r.was = nil
	return was.Close()
}

// anew reads all of a project.
func (k *keeping) anew(host composer.Host) (*Reading, error) {
	recording := composer.Record(host)
	opened, err := open(recording.Host(), k.dir, k.options)
	if err != nil {
		return nil, err
	}
	return &Reading{Opened: opened, graph: opened.Graph(), keeping: k, recording: recording}, nil
}

// goOn reads the files that changed of a project, or all where it is not known that nothing else did. It closes what was
// kept, unless the reading is to.
func (k *keeping) goOn(host composer.Host, was *kept, changed []string, known bool) (*Reading, error) {
	if known {
		read, err := k.edited(host, was, changed)
		if err != nil {
			return nil, errors.Join(err, was.Close())
		}
		if read != nil {
			return read, nil
		}
	}
	if err := was.Close(); err != nil {
		return nil, err
	}
	return k.anew(host)
}

// edited gives a project in which some code changed since it was kept, or nil where that is not all.
func (k *keeping) edited(host composer.Host, was *kept, changed []string) (*Reading, error) {
	// What changes from here on is found when the project is kept.
	recording := composer.Record(host)
	if !recording.GoOn(was.record) {
		return nil, nil
	}
	l, err := Read(recording.Host(), k.dir, k.options)
	if err != nil {
		return nil, err
	}
	now, err := session.Reopen(was.state, k.identity(was.record), changed, l.Root, l.Options.config(&l.Settings), l.plugins()...)
	if errors.Is(err, session.ErrNotStored) || errors.Is(err, session.ErrOutdated) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Reading{&Opened{Session: now.Session, Layout: l}, now.Graph, k, recording, was, now.Change.Files}, used(k.path())
}

// keep writes what is known of the project, unless that changed since it was read. After an edit of few files the next one
// may well follow before anybody asks again, so it waits for a second question about the same.
func (r *Reading) keep(besides func(identity string) []byte, store func(to io.Writer, identity string) error) error {
	record, err := r.recording.Encode()
	if errors.Is(err, hostfs.ErrChanging) {
		return nil
	}
	if err != nil {
		return err
	}
	k := r.keeping
	identity := k.identity(record)
	if r.was != nil && len(r.changed) <= fewChanged {
		again, err := k.askedAgain(identity)
		if err != nil || !again {
			return err
		}
	}
	beside := besides(identity)
	if err := os.MkdirAll(k.Keeper.dir, 0o700); err != nil {
		return err
	}
	if err := k.forget(); err != nil {
		return err
	}
	return files.WriteAs(k.path(), 0o600, func(to io.Writer) error {
		front := keptFront{keptFormat, uint64(len(k.dir)), uint64(len(record)), uint64(len(beside))}
		if _, err := to.Write(memory.BorrowValueBytes(&front)); err != nil {
			return err
		}
		for _, part := range [][]byte{[]byte(k.dir), record, beside} {
			if _, err := to.Write(part); err != nil {
				return err
			}
			if _, err := to.Write(make([]byte, filled(uint64(len(part)))-uint64(len(part)))); err != nil {
				return err
			}
		}
		if err := store(to, identity); err != nil {
			return err
		}
		// Windows lets nothing take the place of a file that is mapped.
		return r.Close()
	})
}

// askedAgain tells whether somebody asked for the same version of the project before, and notes which one it is.
func (k *keeping) askedAgain(identity string) (bool, error) {
	path, sum := k.path()+askedExt, sha256.Sum256([]byte(identity))
	before, err := os.ReadFile(path) //nolint:gosec // The keeper names it itself.
	if unlessGone(err) != nil {
		return false, err
	}
	if bytes.Equal(before, sum[:]) {
		return true, nil
	}
	return false, files.WriteAs(path, 0o600, func(to io.Writer) error {
		_, err := to.Write(sum[:])
		return err
	})
}

// used notes that somebody asked for a kept project, which another process may have removed since.
func used(path string) error {
	is, err := os.Stat(path)
	if err == nil && time.Since(is.ModTime()) >= usedAgain {
		now := time.Now()
		err = os.Chtimes(path, now, now)
	}
	return unlessGone(err)
}

func unlessGone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// forget removes what nobody asked for since long, what is of a project that is gone, what was not written to its end, and
// of the rest the longest unused above keptMost. The directory has nothing but what is kept. Other processes may do the
// same meanwhile.
func (k *Keeper) forget() error {
	entries, err := os.ReadDir(k.dir)
	if err != nil {
		return err
	}
	var all []fs.FileInfo
	for _, entry := range entries {
		is, err := entry.Info()
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		all = append(all, is)
	}
	slices.SortFunc(all, func(x, y fs.FileInfo) int {
		return cmp.Or(y.ModTime().Compare(x.ModTime()), cmp.Compare(x.Name(), y.Name()))
	})
	size := int64(0)
	for _, is := range all {
		path := filepath.Join(k.dir, is.Name())
		old, err := outlived(path, is)
		if err != nil {
			return err
		}
		if size += is.Size(); old || size > keptMost {
			size -= is.Size()
			if err := unlessGone(os.Remove(path)); err != nil {
				return err
			}
		}
	}
	return nil
}

func outlived(path string, is fs.FileInfo) (bool, error) {
	age := time.Since(is.ModTime())
	if files.Unfinished(path) {
		return age > writtenFor, nil
	}
	if age > keptFor {
		return true, nil
	}
	of, err := openKept(path)
	if of == nil {
		return false, err
	}
	_, err = os.Stat(string(of.dir))
	return errors.Is(err, fs.ErrNotExist), of.Close()
}
