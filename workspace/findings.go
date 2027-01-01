package workspace

import (
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/internal/files"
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
		if known, err = was.found(of.identity(was.recorded()), found); err != nil {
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

// Found gives a project with its code for who knows its findings. It goes on from what Reading.KeepFindings kept, where
// only code changed since, and is else read.
func (k *Keeper) Found(host composer.Host, dir string, options Options) (*Reading, error) {
	return k.read(host, dir, options, keptFindings)
}

// found reads findings, and tells whether they are what was kept.
func (k *kept) found(identity string, found any) (bool, error) {
	return summed(k.beside, identity, found)
}

// summing gives a text after the sum of it and of the identity that it rests on.
func summing(text []byte, identity string) []byte {
	sum := sumOf(text, identity)
	return append(sum[:], text...)
}

// summed reads what summing gave, and tells whether it is whole and rests on the identity.
func summed(data []byte, identity string, to any) (bool, error) {
	if len(data) < sha256.Size || sumOf(data[sha256.Size:], identity) != [sha256.Size]byte(data) {
		return false, nil
	}
	return true, json.Unmarshal(data[sha256.Size:], to)
}

// KeepFindings keeps what was found in all of the project, as JSON has it. It ends the
// use of the project.
func (r *Reading) KeepFindings(found any) error {
	return r.keep(func(identity string) ([]byte, error) {
		text, err := json.Marshal(found)
		if err != nil {
			return nil, err
		}
		return summing(text, identity), nil
	}, r.Store)
}

// answering is what an answer rests on: a project as it was kept, and the question.
func (k *keeping) answering(record recordSum, question any) (string, error) {
	asked, err := json.Marshal(question)
	return k.identity(record) + string(asked), err
}

// Answer reads what Reading.KeepAnswer kept for a question, and tells whether the project is still the same.
func (k *Keeper) Answer(host composer.Host, dir string, options Options, question, answer any) (known bool, err error) {
	of, err := k.of(dir, options, keptFindings)
	if err != nil {
		return false, err
	}
	was, err := openKept(of.path())
	if was == nil || err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, was.Close()) }()
	since, same := was.since(host)
	if !same || len(since.Changed()) > 0 {
		return false, nil
	}
	if known, err = of.answered(was.recorded(), question, answer); known && err == nil {
		err = used(of.path())
	}
	return known, err
}

// Answered reads what KeepAnswer kept for a question about the project that this one goes on from, and tells whether there
// is that.
func (r *Reading) Answered(question, answer any) (known bool, err error) {
	if r.was == nil {
		return false, nil
	}
	return r.keeping.answered(r.was.recorded(), question, answer)
}

func (k *keeping) answered(record recordSum, question, answer any) (known bool, err error) {
	rests, err := k.answering(record, question)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(k.path() + answeredExt)
	if err != nil {
		return false, unlessGone(err)
	}
	return summed(data, rests, answer)
}

// KeepAnswer keeps the last answer to a question about a project, as JSON has it, if the project is as it is kept.
func (r *Reading) KeepAnswer(question, answer any) error {
	if r.record == "" {
		return nil
	}
	k := r.keeping
	rests, err := k.answering(r.record, question)
	if err != nil {
		return err
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return files.WriteAs(k.path()+answeredExt, 0o600, func(to io.Writer) error {
		_, err := to.Write(summing(text, rests))
		return err
	})
}

// sumOf is of what is kept and what it rests on.
func sumOf(text []byte, identity string) (sum [sha256.Size]byte) {
	of := sha256.New()
	of.Write([]byte(identity))
	of.Write(text)
	of.Sum(sum[:0])
	return sum
}
