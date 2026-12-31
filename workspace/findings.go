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
	since, known := was.since(host)
	if known {
		if known, err = was.found(of.identity(was.record), found); err != nil {
			return nil, errors.Join(err, was.Close())
		}
	}
	if known && len(since.Changed()) == 0 {
		return nil, errors.Join(used(of.path()), was.Close())
	}
	read, err := of.goOn(host, was, since, known)
	if read != nil || err != nil {
		return read, err
	}
	return of.anew(host)
}

// found reads findings, and tells whether they are what was kept.
func (k *kept) found(identity string, found any) (bool, error) {
	if len(k.beside) < sha256.Size || sumOf(k.beside[sha256.Size:], identity) != [sha256.Size]byte(k.beside) {
		return false, nil
	}
	return true, json.Unmarshal(k.beside[sha256.Size:], found)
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
