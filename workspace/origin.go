package workspace

import (
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
)

const (
	phpExtension = ".php"
	anywhere     = "**/"
)

// origin has what a project was read from beside its code: what was asked for and how, also where there was
// nothing.
type origin struct {
	lock  sync.Mutex
	asked map[string]hostfs.Accesses
}

func (o *origin) traced(fsys fs.FS) fs.FS { return hostfs.Trace(fsys, o.note) }

func (o *origin) note(path string, how hostfs.Access) { o.add(path, how.Alone()) }

func (o *origin) add(path string, how hostfs.Accesses) {
	if filepath.Ext(path) == phpExtension {
		return
	}
	o.lock.Lock()
	defer o.lock.Unlock()
	if was := o.asked[path]; was|how != was {
		o.asked[strings.Clone(path)] = was | how
	}
}

// has tells whether a project may be another when a file is: it asked for the file or for names like
// that, or it listed the directory of it and read others of that kind.
func (o *origin) has(path string) bool {
	o.lock.Lock()
	defer o.lock.Unlock()
	if _, ok := o.asked[path]; ok {
		return true
	}
	listed := o.asked[filepath.Dir(path)].Has(hostfs.List) && filepath.Ext(path) != ""
	for other, how := range o.asked {
		if how.Has(hostfs.Match) && hostfs.Matches(other, path) || listed && how.Has(hostfs.Read) && filepath.Ext(other) == filepath.Ext(path) {
			return true
		}
	}
	return false
}

// Part is what a file is to a project.
type Part uint8

const (
	// Stranger is a file that changes nothing.
	Stranger Part = iota
	// Code is a file that is or may be analysed.
	Code
	// Origin is a file that the project was read from.
	Origin
)

// PartOf tells what a file is to the project, as far as the project was read. It may have been written only now.
func (p *Project) PartOf(path string) Part {
	p.lock.Lock()
	opened := p.opened
	p.lock.Unlock()
	switch {
	case filepath.Ext(path) == phpExtension, opened != nil && opened.Templates().Of(path) != nil:
		return Code
	case filepath.Base(path) == composer.ManifestName, p.origin.has(path):
		return Origin
	}
	return Stranger
}

// Patterns gives globs that match the files below the directory of the project that were read for it, and others of their
// kinds. The dependencies are left out.
func (p *Project) Patterns() []string {
	p.lock.Lock()
	opened := p.opened
	p.lock.Unlock()
	if opened == nil {
		return nil
	}
	kinds := map[string]struct{}{}
	add := func(path string) {
		name := filepath.Base(path)
		if ext := filepath.Ext(name); ext != "" && ext != name {
			name = "*" + ext
		}
		kinds[anywhere+name] = struct{}{}
	}
	for _, path := range opened.Files() {
		if opened.Ours(path) {
			add(path)
		}
	}
	p.origin.lock.Lock()
	defer p.origin.lock.Unlock()
	for path, how := range p.origin.asked {
		if _, below := hostfs.Within(p.Dir, path); below && how.Has(hostfs.Read) && opened.Ours(path) {
			add(path)
		}
	}
	return slices.Sorted(maps.Keys(kinds))
}
