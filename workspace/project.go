// Package workspace keeps the projects open that a client works in.
package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/plugins"
	"github.com/stubbedev/phpkit/plugins/all"
	"github.com/stubbedev/phpkit/project"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/settings"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/document"
	"github.com/stubbedev/phpelt/internal/panics"
)

// ErrClosed is given to who asks a project that is no longer worked in.
var ErrClosed = errors.New("the project is closed")

// Project is a folder that is analysed together. Changes are taken at once and applied beside, in
// their order: who asks waits for those that were there before.
type Project struct {
	Dir  string
	host composer.Host
	// disk is the file system of the host, where that of host notes what the project was read from.
	disk fs.FS
	// keeper is nil where nothing is kept.
	keeper *Keeper
	hear   Listener
	// origin is what the project was read from so far.
	origin origin

	lock  sync.Mutex
	moved chan struct{}
	edits map[string]edit
	// open are the files that are worked in, as they are where that is, and not as on disk.
	open map[string]string
	// saved are the files that are others on the disk, which plugins read there.
	saved map[string]bool
	// began and last are when the first and the last of the edits on disk were told that are not applied.
	began, last time.Time
	reopen      bool
	closed      bool
	options     Options
	taken       uint64
	applied     uint64
	opened      *Opened
	failed      error
	// turns count for each file how often something else may have been found in it.
	turns map[string]uint64
	all   uint64
}

// edit is what a file is to be now: what was written, or what it is on disk, if it is there.
type edit struct {
	src  string
	kind editKind
}

type editKind uint8

const (
	written editKind = iota
	onDisk
	gone
)

// Files change on disk together, as when another branch is checked out, but are told of one after the other. They are
// taken in at once when nothing more was told for a while, and at the latest after a longer one.
const (
	quiet  = 75 * time.Millisecond
	latest = time.Second
)

// Opened is a project that is analysed.
type Opened struct {
	*graphed
	Layout
}

// Layout is what a project says of itself: where its code is and how to look at it.
type Layout struct {
	Root     project.Root
	Autoload *composer.Autoload
	Options  Options
	Version  token.Version
	// Settings are those that the project has for PHPStan or Psalm, and Unread what is wrong with them.
	Settings settings.Settings
	Unread   error
}

// Unfollowed tells what of the project's own settings is not followed, each thing once.
func (l *Layout) Unfollowed() (told []string) {
	if l.Unread != nil {
		told = append(told, l.Unread.Error())
	}
	if l.Settings.OwnRules && !l.Settings.HasLevel {
		told = append(told, l.Settings.Path+": has no level, only rules that the project wrote itself, which cannot be run here: choose a level to have those of PHPStan")
	}
	for _, unread := range l.Settings.Unread {
		if !slices.Contains(told, unread) {
			told = append(told, unread)
		}
	}
	return told
}

// Listener is told what happens to projects. It must not block.
type Listener interface {
	Opening(p *Project)
	// Opened has what was read and how long that took, or the error.
	Opened(p *Project, now *Opened, took time.Duration, err error)
	// Changed has the analysed files in which something else than before may be found.
	// All is set after the project was read anew.
	Changed(p *Project, files []string, all bool)
	Failed(p *Project, err error)
}

func newProject(host composer.Host, keeper *Keeper, dir string, options Options, hear Listener) *Project {
	p := &Project{
		Dir: dir, host: host, keeper: keeper, hear: hear, options: options, moved: make(chan struct{}), reopen: true, taken: 1,
		disk: host.FS, edits: map[string]edit{}, open: map[string]string{}, saved: map[string]bool{}, turns: map[string]uint64{},
		origin: origin{asked: map[string]hostfs.Accesses{}},
	}
	p.host.FS = p.origin.traced(host.FS)
	return p
}

// change notes something to be done. The lock is held.
func (p *Project) change(note func()) {
	p.lock.Lock()
	defer p.lock.Unlock()
	note()
	p.taken++
	p.wake()
}

func (p *Project) wake() {
	close(p.moved)
	p.moved = make(chan struct{})
}

// Set has a file be what is written where it is worked in, until Read or Remove.
func (p *Project) Set(path, src string) {
	p.change(func() { p.write(path, src) })
}

func (p *Project) write(path, src string) {
	p.edits[path] = edit{src: src, kind: written}
	p.open[path] = src
}

func (p *Project) Remove(path string) {
	p.change(func() {
		p.edits[path] = edit{kind: gone}
		delete(p.open, path)
	})
}

// Read has the project take a file as it is on disk. It is read with others that change soon after.
func (p *Project) Read(path string) {
	p.change(func() {
		p.edits[path] = edit{kind: onDisk}
		delete(p.open, path)
		p.save(path)
	})
}

// Saved tells that a file that is worked in is another on the disk.
func (p *Project) Saved(path string) {
	p.change(func() { p.save(path) })
}

func (p *Project) save(path string) {
	p.saved[path] = true
	if p.last = time.Now(); p.began.IsZero() {
		p.began = p.last
	}
}

// Reopen reads the project again, with other options. It answers as it was until that is done.
func (p *Project) Reopen(options Options, sources map[string]string) {
	p.change(func() {
		p.options, p.reopen = options, true
		for path, src := range sources {
			p.write(path, src)
		}
	})
}

func (p *Project) close() { p.change(func() { p.closed = true }) }

// Taken numbers the changes so far, for At.
func (p *Project) Taken() uint64 {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.taken
}

// Applied numbers the changes that are in what At gives now.
func (p *Project) Applied() uint64 {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.applied
}

// At gives the project with at least the changes up to a number, and that of those it has.
func (p *Project) At(ctx context.Context, taken uint64) (*Opened, uint64, error) {
	for {
		p.lock.Lock()
		opened, failed, closed, applied, moved := p.opened, p.failed, p.closed, p.applied, p.moved
		p.lock.Unlock()
		switch {
		case closed:
			return nil, 0, fmt.Errorf("%s: %w", p.Dir, ErrClosed)
		case applied >= taken && opened != nil:
			return opened, applied, nil
		case applied >= taken && failed != nil:
			return nil, 0, failed
		}
		select {
		case <-moved:
		case <-ctx.Done():
			return nil, 0, context.Cause(ctx)
		}
	}
}

// Turn numbers what is found in a file: it is the same as long as nothing else can be found.
func (p *Project) Turn(path string) uint64 {
	p.lock.Lock()
	defer p.lock.Unlock()
	return p.all + p.turns[path]
}

type work struct {
	edits map[string]edit
	// open are the files that are worked in.
	open map[string]string
	// saved are the files that are others on the disk, sorted.
	saved   []string
	reopen  bool
	options Options
	taken   uint64
}

// waits tells how long to wait for more changes: not at all if something else is to be done than to read files.
func (p *Project) waits() time.Duration {
	if p.reopen || p.began.IsZero() {
		return 0
	}
	for _, e := range p.edits {
		if e.kind == written {
			return 0
		}
	}
	return min(time.Until(p.last.Add(quiet)), time.Until(p.began.Add(latest)))
}

func (p *Project) next(ctx context.Context) (work, bool) {
	for {
		p.lock.Lock()
		if p.closed {
			p.lock.Unlock()
			return work{}, false
		}
		var ready <-chan time.Time
		if p.applied < p.taken {
			waits := p.waits()
			if waits <= 0 {
				w := work{p.edits, maps.Clone(p.open), slices.Sorted(maps.Keys(p.saved)), p.reopen, p.options, p.taken}
				p.edits, p.saved, p.reopen, p.began = map[string]edit{}, map[string]bool{}, false, time.Time{}
				p.lock.Unlock()
				return w, true
			}
			ready = time.After(waits)
		}
		moved := p.moved
		p.lock.Unlock()
		select {
		case <-ready:
		case <-moved:
		case <-ctx.Done():
			return work{}, false
		}
	}
}

// run applies what is noted until the project is closed.
func (p *Project) run(ctx context.Context) {
	for {
		w, ok := p.next(ctx)
		if !ok {
			return
		}
		p.apply(w)
	}
}

func (p *Project) apply(w work) {
	p.lock.Lock()
	opened, failed := p.opened, p.failed
	p.lock.Unlock()
	if !w.reopen && opened != nil && len(w.saved) > 0 {
		if err := panics.Caught(func() error { return opened.outdate(&w) }); err != nil {
			p.hear.Failed(p, err)
		}
	}
	var read *Reading
	if w.reopen {
		p.hear.Opening(p)
		began := time.Now()
		err := panics.Caught(func() (err error) {
			read, err = p.read(w.options)
			return err
		})
		if err == nil {
			opened, failed = read.Opened, nil
			p.hear.Opened(p, opened, time.Since(began), nil)
		} else {
			failed = err
			p.hear.Opened(p, nil, time.Since(began), err)
		}
	}
	var changed []string
	if opened != nil {
		err := panics.Caught(func() (err error) {
			changed, err = opened.update(p.disk, w)
			return err
		})
		if err != nil {
			p.hear.Failed(p, err)
		}
	}
	asRead := read != nil && opened.since == nil
	p.lock.Lock()
	p.opened, p.failed, p.applied = opened, failed, w.taken
	if w.reopen {
		p.all++
	}
	for _, path := range changed {
		p.turns[path]++
	}
	p.wake()
	p.lock.Unlock()
	if w.reopen && opened != nil {
		changed = opened.Files()
	}
	p.hear.Changed(p, changed, w.reopen && opened != nil)
	if read == nil {
		return
	}
	if err := panics.Caught(func() (err error) {
		if asRead {
			err = read.KeepOpened()
		}
		return errors.Join(err, read.End())
	}); err != nil {
		p.hear.Failed(p, err)
	}
}

func (p *Project) read(options Options) (*Reading, error) {
	if p.keeper == nil {
		return ReadAnew(p.host, p.Dir, options)
	}
	read, err := p.keeper.Lasting(p.host, p.Dir, options)
	if err != nil {
		return nil, err
	}
	if _, goesOn := read.Changed(); goesOn {
		for path, how := range read.Asked() {
			p.origin.add(path, how)
		}
	}
	return read, nil
}

// outdate has the project be read again where the plugins make something else of the files that are others on the disk, with what is
// written where files are worked in.
func (o *Opened) outdate(w *work) error {
	outdated, err := o.Outdated(w.saved)
	if err != nil || !outdated {
		return err
	}
	w.reopen = true
	for path, src := range w.open {
		w.edits[path] = edit{src: src, kind: written}
	}
	return nil
}

// update takes in the edits. What could not be read is left as it was, and told.
func (o *Opened) update(disk fs.FS, w work) ([]string, error) {
	var sources []plugins.Source
	var remove []string
	var unread error
	for _, path := range slices.Sorted(maps.Keys(w.edits)) {
		e, physical := w.edits[path], o.Autoload.Physical(path)
		if e.kind == onDisk {
			var src string
			err := panics.Caught(func() (err error) {
				src, err = hostfs.ReadString(disk, path)
				return err
			})
			switch {
			case errors.Is(err, fs.ErrNotExist):
				e.kind = gone
			case err != nil:
				unread = errors.Join(unread, err)
				continue
			default:
				e.src = src
			}
		}
		if e.kind == gone {
			remove = append(remove, physical)
		} else if was, err := o.Source(physical); err != nil || was != e.src {
			sources = append(sources, plugins.Source{Path: physical, Src: e.src})
		}
	}
	open := make([]string, 0, len(w.open))
	for _, path := range slices.Sorted(maps.Keys(w.open)) {
		open = append(open, o.Autoload.Physical(path))
	}
	o.Attend(open...)
	if len(sources)+len(remove) == 0 {
		return nil, unread
	}
	change, err := o.Update(sources, remove)
	if err != nil {
		return nil, errors.Join(unread, err)
	}
	o.note(change)
	return change.Files, unread
}

// Read reads the configuration of the project in a directory, and none of its code.
func Read(host composer.Host, dir string, options Options) (Layout, error) {
	root := project.Root{Host: host, Dir: dir}
	autoload, err := root.Autoload()
	if err != nil {
		return Layout{}, err
	}
	set, unread := options.settings(host, dir)
	if root.Version, err = options.version(host, autoload.Layout(), &set); err != nil {
		return Layout{}, err
	}
	return Layout{Root: root, Autoload: autoload, Options: options, Version: root.Version, Settings: set, Unread: unread}, nil
}

// Open reads the code of the project for the analyzer.
func (l Layout) Open() (*Opened, error) {
	s, err := session.Open(l.Root, l.Options.config(&l.Settings), l.plugins()...)
	if err != nil {
		return nil, err
	}
	return &Opened{graphedBy(s, s.Graph()), l}, nil
}

func (l *Layout) plugins() plugins.Set { return append(all.Plugins(), l.Settings.Plugin()) }

// Languages gives the templates of the project, as Templates does once its code is read.
func (l *Layout) Languages() (plugins.Templates, error) {
	read, err := plugins.Read(l.Root)
	if err != nil {
		return nil, err
	}
	found, err := all.Plugins().Discover(read)
	if err != nil {
		return nil, err
	}
	var languages plugins.Templates
	for _, facts := range found {
		languages = append(languages, facts.Templates...)
	}
	return languages, nil
}

// Issues gives those of what the analyzer finds in a file that the project wants to know of.
func (o *Opened) Issues(path string, found []analyzer.Issue) []analyzer.Issue {
	return o.Settings.Filter(path, found)
}

// Ours tells whether a file is of the project itself, and neither of a dependency nor declared by PHP.
func (l *Layout) Ours(path string) bool {
	return !document.Virtual(path) && !l.Autoload.Vendored(path)
}

// Styled is the project as what formats it has it.
func (l *Layout) Styled() style.Project {
	return style.Project{FS: l.Root.Host.FS, Autoload: l.Autoload, Version: l.Version}
}

// Under tells whether a path is a directory or below it.
func Under(dir, path string) bool {
	_, below := hostfs.Within(dir, path)
	return below || filepath.Clean(dir) == filepath.Clean(path)
}
