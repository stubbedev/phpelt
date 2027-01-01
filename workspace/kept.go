package workspace

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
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
	// keptOpened is of a project that was opened, and not asked what uses what or what is found in it.
	keptOpened = ".opened"
	// keptFormatted is of what the formatter found, which has no state.
	keptFormatted = ".formatted"
	// askedExt is of the file beside, which tells for which version of an edited project somebody asked last.
	askedExt = ".asked"
	// answeredExt is of the file beside, which has the last answer that rests on all that is kept.
	answeredExt = ".answer"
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
	keptFormat uint64 = 0x02_74_6c_65_70_68_70
	// wordSize is what the parts of a kept project begin at a multiple of.
	wordSize = 8
)

// Keeper keeps what is known of projects in a directory, so that it need not be found out again for what did not change.
// Of each project it keeps the last of each kind, by what it was looked at with. Any number of processes may use the same
// directory: a file takes the place of another one at once, and who has that open goes on with it.
type Keeper struct {
	dir string
	// build tells this program from all others, and boot this run of the system, or is empty where that is not known.
	build, boot string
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
	if err != nil {
		return nil, err
	}
	boot, err := booted()
	return &Keeper{dir, string(build), boot}, err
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

// recordSum tells the record of what a project was read from from all others. It is empty where there is none.
type recordSum string

func sumOfRecord(record []byte) recordSum {
	sum := sha256.Sum256(record)
	return recordSum(sum[:])
}

// identity is what is known of a project rests on, with what it was read from.
func (k *keeping) identity(record recordSum) string { return k.looked + string(record) }

// keptFront begins the file of a kept project. After it come the directory of that, the run of the system that wrote it,
// the record of what it was read from, what else is kept, and its state, each from the next multiple of wordSize on.
type keptFront struct{ format, dir, boot, record, beside uint64 }

type kept struct {
	file                             *memory.ConstFile
	dir, boot, record, beside, state []byte
	// recorded gives the sum of the record, and damaged checks the state, each once for all that share it.
	recorded func() recordSum
	damaged  func() error
	// users are how many have yet to close it.
	users atomic.Int32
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
	of.users.Store(1)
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
	}{{&of.dir, front.dir}, {&of.boot, front.boot}, {&of.record, front.record}, {&of.beside, front.beside}} {
		if part.size > uint64(len(rest)) || filled(part.size) > uint64(len(rest)) {
			return nil, file.Close()
		}
		*part.to, rest = rest[:part.size], rest[filled(part.size):]
	}
	of.state = rest
	of.recorded = sync.OnceValue(func() recordSum { return sumOfRecord(of.record) })
	of.damaged = sync.OnceValue(func() error { return session.CheckStored(of.state) })
	return of, nil
}

// filled gives the length of something with what the next part is to begin after.
func filled(length uint64) uint64 { return (length + wordSize - 1) / wordSize * wordSize }

// share gives it to one more who is to close it.
func (k *kept) share() *kept {
	if k != nil {
		k.users.Add(1)
	}
	return k
}

func (k *kept) Close() error {
	if k == nil || k.users.Add(-1) > 0 {
		return nil
	}
	return k.file.Close()
}

// stateOf gives the state of a kept project. What this run of the system wrote is all there. After another one a file may
// lack what was not on the disk yet.
func (k *Keeper) stateOf(was *kept) ([]byte, error) {
	if k.boot == "" || string(was.boot) != k.boot {
		if err := was.damaged(); err != nil {
			return nil, err
		}
	}
	return was.state, nil
}

// since compares a kept project with what there is now, or tells that more is another than files.
func (k *kept) since(host composer.Host) (since *composer.Since, known bool) {
	if k == nil {
		return nil, false
	}
	return composer.Compare(host, k.record)
}

// Reading is a project that is read, with what has to be known to keep it. What it gives may refer to the file that it goes
// on from, and is good until it is closed.
type Reading struct {
	*Opened
	keeping   *keeping
	recording *composer.Recording
	was       *kept
	change    session.Change
	// record is that of what is kept where this is the project as it is now.
	record recordSum
}

// Read gives a project with its code. It goes on from what is kept for who asks for uses, where only code changed since,
// and is else read.
func (k *Keeper) Read(host composer.Host, dir string, options Options) (*Reading, error) {
	return k.read(host, dir, options, keptUses)
}

func (k *Keeper) read(host composer.Host, dir string, options Options, kind string) (*Reading, error) {
	of, err := k.of(dir, options, kind)
	if err != nil {
		return nil, err
	}
	if read, err := of.again(host); read != nil || err != nil {
		return read, err
	}
	return of.anew(host)
}

// again goes on from what is kept, or gives nil where that is not possible.
func (k *keeping) again(host composer.Host) (*Reading, error) {
	was, err := openKept(k.path())
	if err != nil {
		return nil, err
	}
	since, known := was.since(host)
	return k.goOn(host, was, since, known)
}

// Lasting gives a project to who goes on with it. It goes on from what is kept of it, of any kind that has no findings, and is
// else read. What it gives is good until the process ends, also when the reading is closed.
func (k *Keeper) Lasting(host composer.Host, dir string, options Options) (*Reading, error) {
	var of *keeping
	for _, kind := range [...]string{keptUses, keptOpened} {
		var err error
		if of, err = k.of(dir, options, kind); err != nil {
			return nil, err
		}
		if read, err := of.again(host); err != nil {
			return nil, err
		} else if read != nil {
			read.was.share()
			return read, nil
		}
	}
	return of.anew(host)
}

// KeepOpened keeps a project that Lasting gave as it was read, unless it is kept.
func (r *Reading) KeepOpened() error {
	if r.record != "" || r.keeping == nil || r.keeping.kind != keptOpened {
		return nil
	}
	return r.keep(nothingBesides, r.Store)
}

// End ends the reading of a project that goes on to be used.
func (r *Reading) End() error {
	r.recording.End()
	return r.Close()
}

// KeepUses keeps the project with what uses what in it, unless it is kept or is one that nobody
// keeps. It ends the use of the project.
func (r *Reading) KeepUses(ctx context.Context) error {
	if r.record != "" || r.keeping == nil {
		return nil
	}
	if err := r.graph.ReadAll(ctx); err != nil {
		return err
	}
	return r.keep(nothingBesides, func(to io.Writer, identity string) error { return r.graph.Store(ctx, to, identity) })
}

// Changed gives what may be another than was kept, and tells whether the project goes on from that. Else it was read anew.
func (r *Reading) Changed() (change session.Change, goesOn bool) { return r.change, r.was != nil }

// Close ends the use of the project.
func (r *Reading) Close() error {
	was := r.was
	r.was = nil
	return was.Close()
}

// Asked gives the files that the project was made of, as hostfs.Recording.Asked does.
func (r *Reading) Asked() iter.Seq2[string, hostfs.Accesses] { return r.recording.Asked() }

// ReadAnew reads all of a project, which nobody keeps.
func ReadAnew(host composer.Host, dir string, options Options) (*Reading, error) {
	recording := composer.Record(host)
	l, err := Read(recording.Host(), dir, options)
	if err != nil {
		return nil, err
	}
	opened, err := l.Open()
	if err != nil {
		return nil, err
	}
	return &Reading{Opened: opened, recording: recording}, nil
}

// anew is ReadAnew for a project that is to be kept.
func (k *keeping) anew(host composer.Host) (*Reading, error) {
	read, err := ReadAnew(host, k.dir, k.options)
	if err != nil {
		return nil, err
	}
	read.keeping = k
	return read, nil
}

// goOn reads the files that changed of a project, or gives nil where it is not known that nothing else did. It closes what
// was kept, unless the reading is to.
func (k *keeping) goOn(host composer.Host, was *kept, since *composer.Since, known bool) (*Reading, error) {
	if known {
		read, err := k.edited(host, was, since)
		if err != nil {
			return nil, errors.Join(err, was.Close())
		}
		if read != nil {
			return read, nil
		}
	}
	return nil, was.Close()
}

// edited gives a project in which some code changed since it was kept, or nil where that is not all.
func (k *keeping) edited(host composer.Host, was *kept, since *composer.Since) (*Reading, error) {
	// What changes from here on is found when the project is kept.
	recording := composer.Record(host)
	recording.GoOn(since)
	changed := since.Changed()
	l, err := Read(recording.Host(), k.dir, k.options)
	if err != nil {
		return nil, err
	}
	state, err := k.stateOf(was)
	if errors.Is(err, session.ErrNotStored) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	now, err := session.Reopen(state, k.identity(was.recorded()), changed, l.Root, l.Options.config(&l.Settings), l.plugins()...)
	if errors.Is(err, session.ErrNotStored) || errors.Is(err, session.ErrOutdated) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	read := &Reading{Opened: &Opened{graphedBy(now.Session, now.Graph), l}, keeping: k, recording: recording, was: was, change: now.Change}
	if len(changed) == 0 {
		read.record = was.recorded()
	}
	return read, used(k.path())
}

// keep writes what is known of the project. What changed after it was read is found changed when the project is opened
// again. After an edit of few files the next one
// may well follow before anybody asks again, so it waits for a second question about the same.
func (r *Reading) keep(besides func(identity string) ([]byte, error), store func(to io.Writer, identity string) error) error {
	record, err := r.recording.Encode()
	if err != nil {
		return err
	}
	k := r.keeping
	sum := sumOfRecord(record)
	identity := k.identity(sum)
	if r.was != nil && len(r.change.Files) <= fewChanged {
		again, err := k.askedAgain(identity)
		if err != nil || !again {
			return err
		}
	}
	beside, err := besides(identity)
	if err != nil {
		return err
	}
	if err := k.write(record, beside, func(to io.Writer) error {
		if err := store(to, identity); err != nil {
			return err
		}
		// Windows lets nothing take the place of a file that is mapped.
		return r.Close()
	}); err != nil {
		return err
	}
	r.record = sum
	return nil
}

func nothingBesides(string) ([]byte, error) { return nil, nil }

// write writes what is kept: what it was read from, what else is known, and the state that store writes.
func (k *keeping) write(record, beside []byte, store func(to io.Writer) error) error {
	if err := os.MkdirAll(k.Keeper.dir, 0o700); err != nil {
		return err
	}
	if err := k.forget(); err != nil {
		return err
	}
	return files.WriteAs(k.path(), 0o600, func(to io.Writer) error {
		front := keptFront{keptFormat, uint64(len(k.dir)), uint64(len(k.boot)), uint64(len(record)), uint64(len(beside))}
		if _, err := to.Write(memory.BorrowValueBytes(&front)); err != nil {
			return err
		}
		for _, part := range [][]byte{[]byte(k.dir), []byte(k.boot), record, beside} {
			if _, err := to.Write(part); err != nil {
				return err
			}
			if _, err := to.Write(make([]byte, filled(uint64(len(part)))-uint64(len(part)))); err != nil {
				return err
			}
		}
		return store(to)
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
