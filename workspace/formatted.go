package workspace

import (
	"encoding/json/v2"
	"errors"
	"io"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"
)

// Formatted is an answer that the formatter gives for a project, with all that it read for it.
type Formatted struct {
	keeping   *keeping
	recording *composer.Recording
	question  any
	was       *kept
	changed   []string
	known     bool
}

// Formatted reads what Formatted.Keep kept for a question, if that is the last that was asked. The answer that it gives is
// to be found with its Host.
func (k *Keeper) Formatted(host composer.Host, dir string, options Options, question, answer any) (*Formatted, error) {
	of, err := k.of(dir, options, keptFormatted)
	if err != nil {
		return nil, err
	}
	was, err := openKept(of.path())
	if err != nil {
		return nil, err
	}
	f := &Formatted{keeping: of, recording: composer.Record(host), question: question, was: was}
	since, known := was.since(host)
	if !known {
		return f, nil
	}
	rests, err := of.answering(was.record, question)
	if err == nil {
		f.known, err = summed(was.beside, rests, answer)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	if f.known {
		f.recording.GoOn(since)
		f.changed = since.Changed()
	}
	return f, nil
}

// Host is what the answer is to be read from.
func (f *Formatted) Host() composer.Host { return f.recording.Host() }

// Changed gives what is another than when the answer was kept, and tells whether there is one.
func (f *Formatted) Changed() (paths []string, known bool) { return f.changed, f.known }

// Keep keeps the answer, unless it is the one that is kept or something changed since it was read. It ends the use.
func (f *Formatted) Keep(answer any) error {
	if f.known && len(f.changed) == 0 {
		return errors.Join(used(f.keeping.path()), f.Close())
	}
	record, err := f.recording.Encode()
	if errors.Is(err, hostfs.ErrChanging) {
		return f.Close()
	}
	if err != nil {
		return errors.Join(err, f.Close())
	}
	rests, err := f.keeping.answering(record, f.question)
	if err != nil {
		return errors.Join(err, f.Close())
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return errors.Join(err, f.Close())
	}
	return f.keeping.write(record, summing(text, rests), func(io.Writer) error { return f.Close() })
}

// Close ends the use of what was kept.
func (f *Formatted) Close() error {
	was := f.was
	f.was = nil
	return was.Close()
}
