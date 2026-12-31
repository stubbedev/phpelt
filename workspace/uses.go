package workspace

import (
	"context"
	"errors"
	"io"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/session"
)

// Uses is a project of which it is known what uses what. What it gives may refer to a file, and is good until it is closed.
type Uses struct {
	*Known
	was *kept
	// reading is nil for a project that is as it was kept.
	reading *Reading
}

// Uses gives a project to who asks what uses what in it. It is as it was kept where nothing changed since, goes on from that
// where only code did, and is else read.
func (k *Keeper) Uses(host composer.Host, dir string, options Options) (*Uses, error) {
	of, err := k.of(dir, options, keptUses)
	if err != nil {
		return nil, err
	}
	was, err := openKept(of.path())
	if err != nil {
		return nil, err
	}
	changed, known := was.changes(host)
	if known && len(changed) == 0 {
		restored, err := of.restored(host, was)
		if err != nil {
			return nil, errors.Join(err, was.Close())
		}
		if restored != nil {
			return &Uses{Known: restored, was: was}, nil
		}
		known = false
	}
	read, err := of.goOn(host, was, changed, known)
	if err != nil {
		return nil, err
	}
	return &Uses{Known: read.Known(read.graph), reading: read}, nil
}

// restored gives a project in which nothing changed since it was kept, or nil where what was kept is of no use.
func (k *keeping) restored(host composer.Host, was *kept) (*Known, error) {
	l, err := Read(host, k.dir, k.options)
	if err != nil {
		return nil, err
	}
	stored, err := session.OpenStored(was.state, k.identity(was.record), host.FS, l.Autoload, l.Version)
	if errors.Is(err, session.ErrNotStored) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Known{l, stored}, used(k.path())
}

// Keep keeps the project, unless it is kept or changed since it was read. It ends the use of the project.
func (u *Uses) Keep(ctx context.Context) error {
	if u.reading == nil {
		return nil
	}
	if err := u.reading.graph.ReadAll(ctx); err != nil {
		return err
	}
	return u.reading.keep(func(string) []byte { return nil }, func(to io.Writer, identity string) error { return u.reading.graph.Store(ctx, to, identity) })
}

// Close ends the use of the project.
func (u *Uses) Close() error {
	if u.reading != nil {
		return u.reading.Close()
	}
	return u.was.Close()
}
