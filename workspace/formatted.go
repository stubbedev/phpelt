package workspace

import (
	"encoding/json/v2"
	"errors"
	"io"

	"github.com/stubbedev/phpkit/composer"
)

// Formatted is an answer that the formatter gives for a project, with all that it read for it.
type Formatted struct {
	resting
	question any
}

// Formatted reads what Formatted.Keep kept for a question, if that is the last that was asked. The answer that it gives is
// to be found with its Host.
func (k *Keeper) Formatted(host composer.Host, dir string, options Options, question, answer any) (*Formatted, error) {
	of, err := k.of(dir, options)
	if err != nil {
		return nil, err
	}
	rests, err := of.resting(host, keptFormatted, func(was *kept) (bool, error) {
		rests, err := of.answering(was.recorded(), question)
		if err != nil {
			return false, err
		}
		return summed(was.beside, rests, answer)
	})
	if err != nil {
		return nil, err
	}
	return &Formatted{*rests, question}, nil
}

// Keep keeps the answer, unless it is the one that is kept. It ends the use.
func (f *Formatted) Keep(answer any) error {
	if f.known && len(f.changed) == 0 {
		return errors.Join(f.keeping.used(keptFormatted), f.Close())
	}
	record, err := f.recording.Encode()
	if err != nil {
		return errors.Join(err, f.Close())
	}
	rests, err := f.keeping.answering(sumOfRecord(record), f.question)
	if err != nil {
		return errors.Join(err, f.Close())
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return errors.Join(err, f.Close())
	}
	return f.keeping.write(keptFormatted, record, about{}, summing(text, rests), func(io.Writer) error { return f.Close() })
}
