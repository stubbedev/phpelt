package workspace

import (
	"crypto/sha256"
	"encoding/json/v2"
	"errors"

	"github.com/stubbedev/phpkit/composer"
)

// Findings reads what Reading.KeepFindings kept of a project. It gives a reading where that is not all as the project is:
// only what is found in the files that are Changed may be another then, or in all if it does not go on.
func (k *Keeper) Findings(host composer.Host, dir string, options Options, found any) (*Reading, error) {
	of, err := k.of(dir, options, keptFindings)
	if err != nil {
		return nil, err
	}
	was, err := openKept(of.path())
	if err != nil {
		return nil, err
	}
	if was == nil {
		return of.anew(host)
	}
	whole := false
	changed, known, err := of.changes(host, was, func(identity string) error {
		if len(was.beside) < sha256.Size || sumOf(was.beside[sha256.Size:], identity) != [sha256.Size]byte(was.beside) {
			return nil
		}
		whole = true
		return json.Unmarshal(was.beside[sha256.Size:], found)
	})
	switch {
	case err != nil:
		return nil, errors.Join(err, was.Close())
	case !whole || !known:
		if err := was.Close(); err != nil {
			return nil, err
		}
		return of.anew(host)
	case len(changed) > 0:
		return of.goOn(host, was)
	}
	return nil, errors.Join(used(of.path()), was.Close())
}

// KeepFindings keeps what was found in all of the project, as JSON has it, unless it changed since it was read. It ends the
// use of the project.
func (r *Reading) KeepFindings(found any) error {
	text, err := json.Marshal(found)
	if err != nil {
		return err
	}
	return r.keep(func(identity string) []byte {
		sum := sumOf(text, identity)
		return append(sum[:], text...)
	}, r.Store)
}

// sumOf is of what is kept and what it rests on.
func sumOf(text []byte, identity string) (sum [sha256.Size]byte) {
	of := sha256.New()
	of.Write([]byte(identity))
	of.Write(text)
	of.Sum(sum[:0])
	return sum
}
