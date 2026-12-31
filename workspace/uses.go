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
	if was != nil {
		known, err := of.unchanged(host, was)
		if err != nil {
			return nil, errors.Join(err, was.Close())
		}
		if known != nil {
			return &Uses{Known: known, was: was}, nil
		}
	}
	read, err := of.goOn(host, was)
	if err != nil {
		return nil, err
	}
	return &Uses{Known: read.Known(read.graph), reading: read}, nil
}

// unchanged gives a project that is as it was kept, or nil.
func (k *keeping) unchanged(host composer.Host, was *kept) (known *Known, err error) {
	changed, same, err := k.changes(host, was, func(identity string) error {
		l, err := Read(host, k.dir, k.options)
		if err != nil {
			return err
		}
		stored, err := session.OpenStored(was.state, identity, host.FS, l.Autoload, l.Version)
		if errors.Is(err, session.ErrNotStored) {
			return nil
		}
		known = &Known{l, stored}
		return err
	})
	if !same || len(changed) > 0 {
		return nil, nil
	}
	if err != nil || known == nil {
		return nil, err
	}
	return known, used(k.path())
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
