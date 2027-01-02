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
	// keptState and keptFindings are what the names of the files of what is kept end in: the state of a project, which all go
	// on from, and what was found in it.
	keptState    = ".state"
	keptFindings = ".findings"
	// keptAhead is of a state that is newer than the other one and knows less, which is there until that one is as new.
	keptAhead = ".ahead"
	// keptFormatted is of what the formatter found, which has no state.
	keptFormatted = ".formatted"
	// askedExt is of the file beside, which tells for which version of an edited project somebody asked last.
	askedExt = ".asked"
	// answeredExt is of the file beside, which has the last answer that rests on all that is kept.
	answeredExt = ".answer"
	// writtenWhile is how many bytes of a state are written in the time that it takes to analyse one of the source.
	writtenWhile = 1 << 10
	// askedOnce is how many times as much as it costs to write a state it has to cost to do without, for it to be written
	// before anybody asked a second time.
	askedOnce = 8
	// keptFor is how long a project is kept that nobody asks for, and keptMost how many bytes all may take.
	keptFor  = 30 * 24 * time.Hour
	keptMost = 4 << 30
	// usedAgain is how old the time of the last use may be. It is not written each time.
	usedAgain = time.Hour
	// writtenFor is how long a file may take to be written. An older one was left by a process that was killed.
	writtenFor = time.Hour
	// keptFormat begins each file, and is another one whenever the front is.
	keptFormat uint64 = 0x03_74_6c_65_70_68_70
	// wordSize is what the parts of a kept project begin at a multiple of.
	wordSize = 8
)

// Keeper keeps what is known of projects in a directory, so that it need not be found out again for what did not change.
// Of each project it keeps one state, by what it was looked at with, and beside that what was found, which tells what state
// it goes with. Any number of processes may use the same directory: a file takes the place of another one at once, and who has
// that open goes on with it.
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

// keeping is what is kept of a project, by how that is looked at.
type keeping struct {
	*Keeper
	dir     string
	options Options
	// looked is what all of that rests on beside the files: this program, the project, and the options.
	looked string
}

func (k *Keeper) of(dir string, options Options) (*keeping, error) {
	looked, err := json.Marshal([]any{k.build, dir, options})
	return &keeping{k, dir, options, string(looked)}, err
}

// path gives the file of a kind of what is kept.
func (k *keeping) path(kind string) string {
	of := fnv.New128a()
	_, _ = io.WriteString(of, k.looked)
	return filepath.Join(k.Keeper.dir, hex.EncodeToString(of.Sum(nil))+kind)
}

// recordSum tells the record of what a project was read from from all others. It is empty where there is none.
type recordSum string

func sumOfRecord(record []byte) recordSum {
	sum := sha256.Sum256(record)
	return recordSum(hex.EncodeToString(sum[:]))
}

// identity is what is known of a project rests on, with what it was read from.
func (k *keeping) identity(record recordSum) string { return k.looked + string(record) }

// keptFront begins the file of a kept project. After it come the directory of that, the run of the system that wrote it,
// the record of what it was read from, what the file is about, what else is kept, and its state, each from the next multiple of
// wordSize on.
type keptFront struct{ format, dir, boot, record, about, beside uint64 }

type kept struct {
	kind                                   string
	file                                   files.Mapped
	dir, boot, record, told, beside, state []byte
	// about is what told has, for who opened it as one of a project.
	about about
	// recorded gives the sum of the record, and damaged checks the state, each once for all that share it.
	recorded func() recordSum
	damaged  func() error
	// users are how many have yet to close it.
	users atomic.Int32
}

// openKept opens a file, or gives nil where there is none or it is none of a kept project.
func openKept(path string) (*kept, error) {
	file, err := files.Map(path)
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
	}{{&of.dir, front.dir}, {&of.boot, front.boot}, {&of.record, front.record}, {&of.told, front.about}, {&of.beside, front.beside}} {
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
	if !k.wrote(was) {
		if err := was.damaged(); err != nil {
			return nil, err
		}
	}
	return was.state, nil
}

// wrote tells whether this run of the system wrote what is kept.
func (k *Keeper) wrote(was *kept) bool { return k.boot != "" && string(was.boot) == k.boot }

// since compares a kept project with what there is now, or tells that more is another than files.
func (k *kept) since(host composer.Host) (since *composer.Since, known bool) {
	if k == nil {
		return nil, false
	}
	return composer.Compare(host, k.record)
}

// open opens what is kept of a kind, or gives nil where there is nothing or that is damaged.
func (k *keeping) open(kind string) (*kept, error) {
	was, err := openKept(k.path(kind))
	if was == nil || err != nil {
		return nil, err
	}
	was.kind = kind
	if whole, err := summed(was.told, k.looked, &was.about); err != nil || !whole {
		return nil, errors.Join(err, was.Close())
	}
	return was, nil
}

// Reading is a project that is read, with what has to be known to keep it. What it gives may refer to the file that it goes
// on from, and is good until it is closed.
type Reading struct {
	*Opened
	keeping   *keeping
	host      composer.Host
	recording *composer.Recording
	was       *kept
	// change is what may be another than in the state that it goes on from, and knows what that has.
	change session.Change
	knows  knowing
	// record is that of the state that is kept where this is the project as it is now.
	record recordSum
	// renews is the version that the kept findings are of, with what may be another now, or nil where that is not known.
	renews *version
	// found is the version that the kept findings are of where they are those of the project as it is now.
	found recordSum
}

// Read gives a project with its code. It goes on from what is kept, where only code changed since, and is else read.
func (k *Keeper) Read(host composer.Host, dir string, options Options) (*Reading, error) {
	of, err := k.of(dir, options)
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
	for _, kind := range [...]string{keptState, keptAhead} {
		was, err := k.open(kind)
		if err != nil {
			return nil, err
		}
		since, known := was.since(host)
		if read, err := k.goOn(host, was, since, known); read != nil || err != nil {
			return read, err
		}
	}
	return nil, nil
}

// Lasting is Read for who goes on with the project. What it gives is good until the process ends, also when the reading is
// closed.
func (k *Keeper) Lasting(host composer.Host, dir string, options Options) (*Reading, error) {
	read, err := k.Read(host, dir, options)
	if err != nil {
		return nil, err
	}
	read.was.share()
	return read, nil
}

// KeepOpened keeps a project that Lasting gave as it was read, unless it is kept or goes on from a state that knows more.
func (r *Reading) KeepOpened() error {
	if r.record != "" || r.keeping == nil || r.knows > knowsDeclared {
		return nil
	}
	record, sum, err := r.recorded()
	if err != nil {
		return err
	}
	if r.was != nil {
		if wanted, err := r.wanted(keptState, sum, r.change.Files); err != nil || !wanted {
			return err
		}
	}
	_, err = r.keepLess(record, sum, knowsDeclared)
	return err
}

// End ends the reading of a project that goes on to be used.
func (r *Reading) End() error {
	r.recording.End()
	return r.Close()
}

// KeepUses keeps the project with what uses what in it, unless it is kept or is one that nobody
// keeps. It ends the use of the project. One that is kept without its tests is kept again once somebody asked for these.
func (r *Reading) KeepUses(ctx context.Context) error {
	tests := r.FoundTests()
	if r.record != "" && r.knows == knowsUses && !tests || r.keeping == nil {
		return nil
	}
	if err := r.graph.ReadAll(ctx); err != nil {
		return err
	}
	record, sum, err := r.recorded()
	if err != nil {
		return err
	}
	if r.was != nil && r.knows == knowsUses && !tests {
		if wanted, err := r.wanted(keptState, sum, r.change.Files); err != nil || !wanted {
			return err
		}
	}
	versions, ahead, err := r.versions(record, sum)
	if err != nil {
		return err
	}
	if err := r.keep(keptState, record, sum, about{knowsUses, versions}, func(to io.Writer, identity string) error { return r.graph.Store(ctx, to, identity) }); err != nil || ahead {
		return err
	}
	return r.keeping.remove(keptAhead)
}

// Changed gives what may be another than in the findings that are kept, and tells whether there are any that the project goes
// on from.
func (r *Reading) Changed() (change session.Change, known bool) {
	if r.renews == nil {
		return change, false
	}
	return r.renews.change(), true
}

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
	read.keeping, read.host = k, host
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
	now, err := session.Reopen(state, k.identity(was.recorded()), changed, since.Relisted(), l.Root, l.Options.config(&l.Settings), l.plugins()...)
	if errors.Is(err, session.ErrNotStored) || errors.Is(err, session.ErrOutdated) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	read := &Reading{Opened: &Opened{graphedBy(now.Session, now.Graph), l}, keeping: k, host: host, recording: recording, was: was, change: now.Change, knows: was.about.Knows}
	if len(changed) == 0 {
		read.record = was.recorded()
	}
	return read, k.used(was.kind)
}

// recorded gives the record of what the project was read from. What changed after it was read is found changed when the
// project is opened again.
func (r *Reading) recorded() ([]byte, recordSum, error) {
	record, err := r.recording.Encode()
	return record, sumOfRecord(record), err
}

// wanted tells whether a version is to be kept in place of one that has the same but for what is found in some files. After an
// edit the next one may well follow before anybody asks again, so it waits for a second question about the same, unless these
// files are dear.
func (r *Reading) wanted(kind string, sum recordSum, changed []string) (bool, error) {
	if dear, err := r.dear(changed, askedOnce); dear || err != nil {
		return dear, err
	}
	return r.keeping.askedAgain(kind, r.keeping.identity(sum))
}

// dear tells whether it costs more to analyse some files again than to write so many states as the one that the project goes on
// from.
func (r *Reading) dear(files []string, states int) (bool, error) {
	left := len(r.was.state) * states / writtenWhile
	for _, path := range files {
		src, err := r.Source(path)
		if errors.Is(err, session.ErrNotAnalysed) {
			continue
		}
		if err != nil {
			return false, err
		}
		if left -= len(src); left < 0 {
			return true, nil
		}
	}
	return false, nil
}

// standing tells whether nothing is another than when something was recorded.
func standing(host composer.Host, record []byte) bool {
	since, known := composer.Compare(host, record)
	return known && len(since.Changed()) == 0
}

// keepLess writes a state without what uses what, and tells which kind that is. It is kept beside one that knows more, which
// others go on from.
func (r *Reading) keepLess(record []byte, sum recordSum, knows knowing) (kind string, err error) {
	there, err := r.keeping.open(keptState)
	if err != nil {
		return "", err
	}
	kind = keptState
	if there != nil && there.about.Knows > knows {
		kind = keptAhead
	}
	if err := there.Close(); err != nil {
		return kind, err
	}
	return kind, r.keep(kind, record, sum, about{knows, []version{{Record: sum}}}, r.Store)
}

// remove removes a kind of what is kept, if it is there.
func (k *keeping) remove(kind string) error { return unlessGone(files.Remove(k.path(kind))) }

// keep writes a state of the project, which ends the use of that.
func (r *Reading) keep(kind string, record []byte, sum recordSum, what about, store func(to io.Writer, identity string) error) error {
	k := r.keeping
	if err := k.write(kind, record, what, nil, func(to io.Writer) error {
		if err := store(to, k.identity(sum)); err != nil {
			return err
		}
		return r.Close()
	}); err != nil {
		return err
	}
	r.record, r.knows = sum, what.Knows
	return nil
}

// write writes what is kept of a kind: what it was read from, what it is about, what else is known, and the state that store
// writes.
func (k *keeping) write(kind string, record []byte, what about, beside []byte, store func(to io.Writer) error) error {
	text, err := json.Marshal(what)
	if err != nil {
		return err
	}
	told := summing(text, k.looked)
	if err := os.MkdirAll(k.Keeper.dir, 0o700); err != nil {
		return err
	}
	if err := k.forget(); err != nil {
		return err
	}
	return files.WriteAs(k.path(kind), 0o600, func(to io.Writer) error {
		front := keptFront{keptFormat, uint64(len(k.dir)), uint64(len(k.boot)), uint64(len(record)), uint64(len(told)), uint64(len(beside))}
		if _, err := to.Write(memory.BorrowValueBytes(&front)); err != nil {
			return err
		}
		for _, part := range [][]byte{[]byte(k.dir), []byte(k.boot), record, told, beside} {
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

// askedAgain tells whether somebody asked for the same version of a kind before, and notes which one it is.
func (k *keeping) askedAgain(kind, identity string) (bool, error) {
	path, sum := k.path(kind)+askedExt, sha256.Sum256([]byte(identity))
	before, err := files.Read(path)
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

// used notes that somebody asked for some kinds of what is kept, which another process may have removed since.
func (k *keeping) used(kinds ...string) error {
	for _, kind := range kinds {
		path := k.path(kind)
		is, err := os.Stat(path)
		if err == nil && time.Since(is.ModTime()) >= usedAgain {
			now := time.Now()
			err = os.Chtimes(path, now, now)
		}
		if unlessGone(err) != nil {
			return err
		}
	}
	return nil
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
			if err := unlessGone(files.Remove(path)); err != nil {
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
