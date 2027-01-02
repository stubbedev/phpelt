package workspace

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"iter"
	"slices"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
)

// resting is something that is kept with all that it was read from, and what of that is another now.
type resting struct {
	keeping   *keeping
	kind      string
	host      composer.Host
	recording *composer.Recording
	was       *kept
	changed   []string
	known     bool
}

// resting opens what is kept of a kind. Sound tells whether it is what was asked for.
func (k *keeping) resting(host composer.Host, kind string, sound func(was *kept) (bool, error)) (*resting, error) {
	was, err := openKept(k.path(kind))
	if err != nil {
		return nil, err
	}
	r := &resting{keeping: k, kind: kind, host: host, recording: composer.Record(host), was: was}
	since, known := was.since(host)
	if !known {
		return r, nil
	}
	if r.known, err = sound(was); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	if r.known {
		r.recording.GoOn(since)
		r.changed = since.Changed()
	}
	return r, nil
}

// Host is what something else is to be read from that the next version rests on.
func (r *resting) Host() composer.Host { return r.recording.Host() }

// Asked gives the files that this rests on, and those that were asked for by now, as composer.Recording.Asked does. What it gives is
// good until the use ends.
func (r *resting) Asked() iter.Seq2[string, hostfs.Accesses] { return r.recording.Asked() }

// Changed gives what is another than when this was kept, and tells whether there is one.
func (r *resting) Changed() (paths []string, known bool) { return r.changed, r.known }

// Close ends the use of what was kept.
func (r *resting) Close() error {
	was := r.was
	r.was = nil
	return was.Close()
}

// Derived is something that was made of files and is not to be made again while these are as they were. It is kept beside the
// projects, and goes with the directory that it is of.
type Derived struct{ resting }

// Kinds of what is derived.
const (
	// DerivedIndex is the index of a report.
	DerivedIndex = ".report"
	// DerivedBaseline is which files have the text that a report is of.
	DerivedBaseline = ".baseline"
)

// Derived opens what was kept of a kind for a directory and a name. It is nothing where that is of another build, or not whole.
func (k *Keeper) Derived(host composer.Host, kind, dir, name string) (*Derived, error) {
	looked, err := json.Marshal([]any{k.build, dir, name})
	if err != nil {
		return nil, err
	}
	of := &keeping{Keeper: k, dir: dir, looked: string(looked)}
	rests, err := of.resting(host, kind, func(was *kept) (bool, error) {
		if k.wrote(was) {
			return true, nil
		}
		sum := sha256.Sum256(was.state)
		return slices.Equal(was.beside, sum[:]), nil
	})
	if err != nil {
		return nil, err
	}
	d := &Derived{*rests}
	if d.known {
		err = of.used(kind)
	}
	return d, err
}

// Data gives what is kept, which is good until the use ends.
func (d *Derived) Data() []byte {
	if !d.known {
		return nil
	}
	return d.was.state
}

// Stands tells whether nothing that it rests on is another now than when it was kept.
func (d *Derived) Stands() bool { return d.known && standing(d.host, d.was.record) }

// Version tells what is kept from what was made of the files as they were at another time.
func (d *Derived) Version() string { return string(d.was.recorded()) }

// Keep keeps what store writes, which is asked for it twice, with what was read from Host. It ends the use of what was kept, and
// gives the Version of it.
func (d *Derived) Keep(store func(to io.Writer) error) (version string, err error) {
	record, err := d.recording.Encode()
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	if err := store(sum); err != nil {
		return "", err
	}
	err = d.keeping.write(d.kind, record, about{}, sum.Sum(nil), func(to io.Writer) error { return errors.Join(store(to), d.Close()) })
	return string(sumOfRecord(record)), err
}
