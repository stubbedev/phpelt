package workspace

import (
	"context"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"sync"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
)

// Workspace has the projects of the folders that a client works in.
type Workspace struct {
	ctx  context.Context
	host composer.Host
	hear Listener

	lock     sync.Mutex
	folders  []string
	projects map[string]*Project
	options  Options
	// roots have for each directory that was asked for the one of its project.
	roots   map[string]string
	running sync.WaitGroup
}

// New gives a workspace whose projects are read until the context is done.
func New(ctx context.Context, host composer.Host, options Options, hear Listener) *Workspace {
	return &Workspace{ctx: ctx, host: host, hear: hear, options: options, projects: map[string]*Project{}, roots: map[string]string{}}
}

// Wait waits for the projects to have ended after the context is done.
func (w *Workspace) Wait() { w.running.Wait() }

// Change adds folders to work in and takes others away, with the projects that are then in none.
func (w *Workspace) Change(added, removed []string) {
	w.lock.Lock()
	defer w.lock.Unlock()
	clear(w.roots)
	w.folders = slices.DeleteFunc(append(w.folders, added...), func(dir string) bool { return slices.Contains(removed, dir) })
	maps.DeleteFunc(w.projects, func(dir string, p *Project) bool {
		outside := dir != "" && !slices.ContainsFunc(w.folders, func(folder string) bool { return under(folder, dir) })
		if outside {
			p.close()
		}
		return outside
	})
	for _, dir := range w.folders {
		w.open(dir)
	}
}

// Forget has the workspace look anew for where projects begin.
func (w *Workspace) Forget() {
	w.lock.Lock()
	defer w.lock.Unlock()
	clear(w.roots)
}

// open gives the project of a directory. The lock is held.
func (w *Workspace) open(dir string) *Project {
	if p, ok := w.projects[dir]; ok {
		return p
	}
	host := w.host
	at := dir
	if dir == "" {
		host.FS, at = noFiles{}, string(filepath.Separator)
	}
	p := newProject(host, at, w.options, w.hear)
	w.projects[dir] = p
	w.running.Go(func() { p.run(w.ctx) })
	return p
}

// Of gives the project that a file belongs to: that of the outermost composer.json above it in the
// folder it is in, or of the folder itself. A file in no folder and without a composer.json shares
// a project with others of that kind, which has no files on disk.
func (w *Workspace) Of(path string) *Project {
	w.lock.Lock()
	defer w.lock.Unlock()
	dir := filepath.Dir(path)
	root, ok := w.roots[dir]
	if !ok {
		root = w.root(dir)
		w.roots[dir] = root
	}
	return w.open(root)
}

func (w *Workspace) root(of string) string {
	if !filepath.IsAbs(of) {
		return ""
	}
	folder := ""
	for _, dir := range w.folders {
		if under(dir, of) && len(dir) > len(folder) {
			folder = dir
		}
	}
	found := folder
	for dir, last := of, ""; dir != last && (folder == "" || under(folder, dir)); dir, last = filepath.Dir(dir), dir {
		if _, err := hostfs.ReadFile(w.host.FS, filepath.Join(dir, composer.ManifestName)); err == nil {
			found = dir
		}
	}
	return found
}

// Projects gives those that are open, by their directory.
func (w *Workspace) Projects() []*Project {
	w.lock.Lock()
	defer w.lock.Unlock()
	out := make([]*Project, 0, len(w.projects))
	for _, dir := range slices.Sorted(maps.Keys(w.projects)) {
		out = append(out, w.projects[dir])
	}
	return out
}

// Options are for the projects that are opened from now on.
func (w *Workspace) Options(options Options) {
	w.lock.Lock()
	defer w.lock.Unlock()
	w.options = options
}

// noFiles is a file system without any.
type noFiles struct{}

func (noFiles) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}
