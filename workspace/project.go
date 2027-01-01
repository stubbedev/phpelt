// Package workspace keeps the projects open that a client works in.
package workspace

import (
	"context"
	"errors"
	"fmt"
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
	// keeper is nil where nothing is kept.
	keeper *Keeper
	hear   Listener
	// origin is what the project was read from so far.
	origin origin

	lock    sync.Mutex
	moved   chan struct{}
	set     map[string]string
	removed map[string]bool
	reopen  bool
	closed  bool
	options Options
	taken   uint64
	applied uint64
	opened  *Opened
	failed  error
	// turns count for each file how often something else may have been found in it.
	turns map[string]uint64
	all   uint64
}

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
		set: map[string]string{}, removed: map[string]bool{}, turns: map[string]uint64{},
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

func (p *Project) Set(path, src string) {
	p.change(func() {
		delete(p.removed, path)
		p.set[path] = src
	})
}

func (p *Project) Remove(path string) {
	p.change(func() {
		delete(p.set, path)
		p.removed[path] = true
	})
}

// Reopen reads the project again, with other options. It answers as it was until that is done.
func (p *Project) Reopen(options Options, sources map[string]string) {
	p.change(func() {
		p.options, p.reopen = options, true
		maps.Copy(p.set, sources)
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
	set     map[string]string
	remove  []string
	reopen  bool
	options Options
	taken   uint64
}

func (p *Project) next(ctx context.Context) (work, bool) {
	for {
		p.lock.Lock()
		if p.closed {
			p.lock.Unlock()
			return work{}, false
		}
		if p.applied < p.taken {
			w := work{p.set, slices.Sorted(maps.Keys(p.removed)), p.reopen, p.options, p.taken}
			p.set, p.removed, p.reopen = map[string]string{}, map[string]bool{}, false
			p.lock.Unlock()
			return w, true
		}
		moved := p.moved
		p.lock.Unlock()
		select {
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
			changed, err = opened.update(w)
			return err
		})
		if err != nil {
			p.hear.Failed(p, err)
		}
	}
	asRead := read != nil && !opened.changed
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

func (o *Opened) update(w work) ([]string, error) {
	sources := make([]plugins.Source, 0, len(w.set))
	for _, path := range slices.Sorted(maps.Keys(w.set)) {
		physical := o.Autoload.Physical(path)
		if was, err := o.Source(physical); err != nil || was != w.set[path] {
			sources = append(sources, plugins.Source{Path: physical, Src: w.set[path]})
		}
	}
	if len(sources)+len(w.remove) == 0 {
		return nil, nil
	}
	for i, path := range w.remove {
		w.remove[i] = o.Autoload.Physical(path)
	}
	change, err := o.Update(sources, w.remove)
	if err != nil {
		return nil, err
	}
	o.note(change)
	return change.Files, nil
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
