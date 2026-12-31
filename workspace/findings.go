package workspace

import (
	"crypto/sha256"
	"encoding/json/v2"
	"io"

	"github.com/stubbedev/phpkit/composer"
)

// FindFindings reads what KeepFindings kept of a project that is as it was then, and tells whether there was that.
func (k *Keeper) FindFindings(host composer.Host, dir string, options Options, found any) (bool, error) {
	file, err := k.find(host, dir, keptFindings, options, func(part []byte, identity string) (bool, error) {
		if len(part) < sha256.Size || sumOf(part[sha256.Size:], identity) != [sha256.Size]byte(part) {
			return false, nil
		}
		return true, json.Unmarshal(part[sha256.Size:], found)
	})
	if file == nil {
		return false, err
	}
	return true, file.Close()
}

// KeepFindings keeps what was found in all of the project, as JSON has it, unless it changed since it was read.
func (r *Reading) KeepFindings(found any) error {
	text, err := json.Marshal(found)
	if err != nil {
		return err
	}
	return r.keeper.keep(r.recording, r.Root.Dir, keptFindings, r.Options, func(to io.Writer, identity string) error {
		sum := sumOf(text, identity)
		if _, err := to.Write(sum[:]); err != nil {
			return err
		}
		_, err := to.Write(text)
		return err
	})
}

// sumOf is of what is kept and what it rests on.
func sumOf(text []byte, identity string) (sum [sha256.Size]byte) {
	of := sha256.New()
	of.Write([]byte(identity)) //nolint:errcheck,gosec // a hash takes everything
	of.Write(text)             //nolint:errcheck,gosec // a hash takes everything
	of.Sum(sum[:0])
	return sum
}
