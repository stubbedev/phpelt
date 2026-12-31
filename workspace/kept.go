package workspace

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/internal/files"
)

const (
	keptDir       = "phpelt"
	keptExtension = ".project"
	// keptFor is how long a project is kept that nobody asks for.
	keptFor = 30 * 24 * time.Hour
	// usedAgain is how old the time of the last use may be. It is not written each time.
	usedAgain = 24 * time.Hour
	// wordSize is what the parts of a kept project begin at a multiple of.
	wordSize = 8
)

// Keeper keeps what is known of projects in a directory, so that it need not be found out again while they are as they
// were. Of each project it keeps the last one.
type Keeper struct {
	dir string
	// build tells this program from all others.
	build string
}

// NewKeeper gives one that keeps projects below a directory for caches.
func NewKeeper(cache string) (*Keeper, error) {
	program, err := os.Executable()
	if err != nil {
		return nil, err
	}
	is, err := os.Stat(program)
	if err != nil {
		return nil, err
	}
	build, err := json.Marshal([]any{program, is.Size(), is.ModTime().UnixNano()})
	return &Keeper{filepath.Join(cache, keptDir), string(build)}, err
}

func (k *Keeper) path(dir string) string {
	of := fnv.New128a()
	_, _ = io.WriteString(of, dir)
	return filepath.Join(k.dir, hex.EncodeToString(of.Sum(nil))+keptExtension)
}

// identity is what the answers of a project rest on: this program, how it was looked at, and what it was read from.
func (k *Keeper) identity(dir string, options Options, record []byte) (string, error) {
	looked, err := json.Marshal([]any{k.build, dir, options})
	return string(looked) + string(record), err
}

// Kept is a project that is as it was when it was kept. All that it gives refers to its file, and is good until it is closed.
type Kept struct {
	*Known
	file *memory.ConstFile
}

// Close ends the use of the project.
func (k *Kept) Close() error { return k.file.Close() }

// Find gives a project that is as it was when it was kept, or nil where there is none.
func (k *Keeper) Find(host composer.Host, dir string, options Options) (*Kept, error) {
	path := k.path(dir)
	file, err := memory.OpenConstFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	known, err := k.restore(file.Bytes(), host, dir, options)
	if err != nil || known == nil {
		return nil, errors.Join(err, file.Close())
	}
	return &Kept{known, file}, used(path)
}

func (k *Keeper) restore(data []byte, host composer.Host, dir string, options Options) (*Known, error) {
	record, state, whole := parted(data)
	if !whole {
		return nil, nil
	}
	same := make(chan bool, 1)
	go func() {
		changed, known := composer.Changes(host, record)
		same <- known && len(changed) == 0
	}()
	known, err := k.answering(state, record, host, dir, options)
	if !<-same || errors.Is(err, session.ErrNotStored) {
		return nil, nil
	}
	return known, err
}

func (k *Keeper) answering(state, record []byte, host composer.Host, dir string, options Options) (*Known, error) {
	identity, err := k.identity(dir, options, record)
	if err != nil {
		return nil, err
	}
	l, err := Read(host, dir, options)
	if err != nil {
		return nil, err
	}
	stored, err := session.OpenStored(state, identity, host.FS, l.Autoload, l.Version)
	if err != nil {
		return nil, err
	}
	return &Known{l, stored}, nil
}

// parted gives the parts of a kept project: the length of the record, that, and the state.
func parted(data []byte) (record, state []byte, whole bool) {
	if len(data) < wordSize {
		return nil, nil, false
	}
	length, rest := binary.LittleEndian.Uint64(data), data[wordSize:]
	if length > uint64(len(rest)) || filled(length) > uint64(len(rest)) {
		return nil, nil, false
	}
	return rest[:length], rest[filled(length):], true
}

// filled gives the length of something with what the next part is to begin after.
func filled(length uint64) uint64 { return (length + wordSize - 1) / wordSize * wordSize }

// Reading is a project that is read, with what has to be known to keep it.
type Reading struct {
	*Known
	graph     *session.Graph
	keeper    *Keeper
	recording *composer.Recording
}

// Read reads a project, for Keep.
func (k *Keeper) Read(host composer.Host, dir string, options Options) (*Reading, error) {
	recording := composer.Record(host)
	opened, err := open(recording.Host(), dir, options)
	if err != nil {
		return nil, err
	}
	graph := opened.Graph()
	return &Reading{opened.Known(graph), graph, k, recording}, nil
}

// Keep keeps what is known of the project, unless it changed since it was read.
func (r *Reading) Keep(ctx context.Context) error {
	if err := r.graph.ReadAll(ctx); err != nil {
		return err
	}
	record, err := r.recording.Encode()
	if errors.Is(err, hostfs.ErrChanging) {
		return nil
	}
	if err != nil {
		return err
	}
	identity, err := r.keeper.identity(r.Root.Dir, r.Options, record)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(r.keeper.dir, 0o700); err != nil {
		return err
	}
	if err := r.keeper.forget(); err != nil {
		return err
	}
	return files.WriteAs(r.keeper.path(r.Root.Dir), 0o600, func(to io.Writer) error {
		front := append(binary.LittleEndian.AppendUint64(nil, uint64(len(record))), record...)
		front = append(front, make([]byte, filled(uint64(len(record)))-uint64(len(record)))...)
		if _, err := to.Write(front); err != nil {
			return err
		}
		return r.graph.Store(ctx, to, identity)
	})
}

// used notes that somebody asked for a kept project.
func used(path string) error {
	is, err := os.Stat(path)
	if err != nil || time.Since(is.ModTime()) < usedAgain {
		return err
	}
	now := time.Now()
	return os.Chtimes(path, now, now)
}

// forget removes the projects that nobody asked for since long.
func (k *Keeper) forget() error {
	entries, err := os.ReadDir(k.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if filepath.Ext(entry.Name()) != keptExtension {
			continue
		}
		is, err := entry.Info()
		if err != nil {
			return err
		}
		if time.Since(is.ModTime()) < keptFor {
			continue
		}
		if err := os.Remove(filepath.Join(k.dir, entry.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}
