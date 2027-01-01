package workspace

import (
	"context"
	"errors"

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

// Uses gives a project to who asks what uses what in it. It is as it was kept where nothing changed since and that
// was known, goes on from that where only code did, and is else read.
func (k *Keeper) Uses(host composer.Host, dir string, options Options) (*Uses, error) {
	of, err := k.of(dir, options)
	if err != nil {
		return nil, err
	}
	was, err := of.open(keptState)
	if err != nil {
		return nil, err
	}
	since, known := was.since(host)
	if known && len(since.Changed()) == 0 && was.about.Knows == knowsUses {
		restored, err := of.restored(host, was)
		if err != nil {
			return nil, errors.Join(err, was.Close())
		}
		if restored != nil {
			return &Uses{Known: restored, was: was}, nil
		}
		known = false
	}
	read, err := of.goOn(host, was, since, known)
	if err == nil && read == nil {
		read, err = of.anew(host)
	}
	if err != nil {
		return nil, err
	}
	return &Uses{Known: read.Known(), reading: read}, nil
}

// restored gives a project in which nothing changed since it was kept, or nil where what was kept is of no use.
func (k *keeping) restored(host composer.Host, was *kept) (*Known, error) {
	l, err := Read(host, k.dir, k.options)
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
	stored, err := session.OpenStored(state, k.identity(was.recorded()), host.FS, l.Autoload, l.Version)
	if errors.Is(err, session.ErrNotStored) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &Known{l, stored}, k.used(keptState)
}

// Keep keeps the project, unless it is kept. It ends the use of the project.
func (u *Uses) Keep(ctx context.Context) error {
	if u.reading == nil {
		return nil
	}
	return u.reading.KeepUses(ctx)
}

// Close ends the use of the project.
func (u *Uses) Close() error {
	if u.reading != nil {
		return u.reading.Close()
	}
	return u.was.Close()
}
