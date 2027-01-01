package workspace

import (
	"context"
	"errors"
	"io/fs"
	"sync"

	"github.com/stubbedev/phpkit/composer"
)

// Versions are those of a project, of which that on disk is kept. All others go on from it, so that only what is another
// in them is read. Any number of goroutines may read them at once.
type Versions struct {
	keeping *keeping
	host    composer.Host
	// disk reads the version on disk and keeps it, unless what is kept knows what uses what and this one goes on from it.
	disk func() error

	lock sync.Mutex
	// was is what all go on from, once one was read.
	was    *kept
	opened bool
	failed error
}

// Versions gives those of the project in a directory.
func (k *Keeper) Versions(ctx context.Context, host composer.Host, dir string, options Options) (*Versions, error) {
	of, err := k.of(dir, options)
	if err != nil {
		return nil, err
	}
	return &Versions{keeping: of, host: host, disk: sync.OnceValue(func() error {
		read, err := k.Read(host, dir, options)
		if err != nil {
			return err
		}
		if read.knows == knowsUses {
			return read.Close()
		}
		return errors.Join(read.KeepUses(ctx), read.Close())
	})}, nil
}

// Read gives the version that has some files in place of those on disk.
func (v *Versions) Read(files fs.FS) (*Reading, error) {
	host := v.host
	host.FS = files
	if read, err := v.again(host); read != nil || err != nil {
		return read, err
	}
	if err := errors.Join(v.release(), v.disk()); err != nil {
		v.lock.Lock()
		v.failed = err
		v.lock.Unlock()
		return v.keeping.anew(host)
	}
	if read, err := v.again(host); read != nil || err != nil {
		return read, err
	}
	return v.keeping.anew(host)
}

// again goes on from what is kept, which all versions share, or gives nil where that is not possible or does not know what
// uses what, which each would find out by itself.
func (v *Versions) again(host composer.Host) (*Reading, error) {
	was, err := v.shared()
	if err != nil {
		return nil, err
	}
	if was == nil || was.about.Knows < knowsUses {
		return nil, was.Close()
	}
	since, known := was.since(host)
	return v.keeping.goOn(host, was, since, known)
}

func (v *Versions) shared() (*kept, error) {
	v.lock.Lock()
	defer v.lock.Unlock()
	if !v.opened {
		was, err := v.keeping.open(keptState)
		if err != nil {
			return nil, err
		}
		v.was, v.opened = was, true
	}
	return v.was.share(), nil
}

// release has the next version look for what is kept again.
func (v *Versions) release() error {
	v.lock.Lock()
	defer v.lock.Unlock()
	was := v.was
	v.was, v.opened = nil, false
	return was.Close()
}

// Close ends the reading of versions. Those that were read are closed by themselves.
func (v *Versions) Close() error { return v.release() }

// Keep keeps the version on disk, if it was read and is not kept. It ends the use of that, and the others have to be closed
// before. The error is that for which the version was not kept.
func (v *Versions) Keep(ctx context.Context, disk *Reading) error {
	v.lock.Lock()
	failed := v.failed
	v.lock.Unlock()
	if err := errors.Join(failed, v.release()); err != nil || disk == nil {
		return err
	}
	return disk.KeepUses(ctx)
}
