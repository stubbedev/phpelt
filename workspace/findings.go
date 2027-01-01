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

// lookup is what is known of the findings of a project before that is read.
type lookup struct {
	*keeping
	host composer.Host
	// found are the findings that are kept, and was a state that they go on from, or nil where none is known.
	found, was *kept
	since      *composer.Since
	// left are the kinds of states that were not looked at yet.
	left []string
	// renews is as that of Reading, and current tells that nothing is another than when these were found.
	renews  *version
	current bool
}

// lookup compares the findings that are kept with what there is now. They are those of the project as it is where nothing
// changed since, and else go on from a state that has a version in common with them.
func (k *keeping) lookup(host composer.Host) (*lookup, error) {
	l := &lookup{keeping: k, host: host, left: []string{keptAhead, keptState}}
	var err error
	if l.found, err = k.open(keptFindings); l.found == nil || err != nil {
		return l, err
	}
	if standing(host, l.found.record) {
		l.renews, l.current = &version{Record: l.found.of()}, true
		return l, nil
	}
	if err := l.next(); err != nil {
		return l, errors.Join(err, l.Close())
	}
	return l, nil
}

// next looks for another state that the findings go on from.
func (l *lookup) next() error {
	for l.found != nil && len(l.left) > 0 {
		kind := l.left[0]
		l.left = l.left[1:]
		was, err := l.open(kind)
		if was == nil {
			if err != nil {
				return err
			}
			continue
		}
		since, known := was.since(l.host)
		apart, related := was.about.apart(l.found.about)
		current := known && related && len(since.Changed()) == 0 && len(apart.Files) == 0
		if known && related && (current || was.about.Knows >= knowsAnalysed) {
			l.was, l.since = was, since
			if !l.current {
				l.renews, l.current = &version{l.found.of(), apart.Files, apart.Declares}, current
			}
			return nil
		}
		if err := was.Close(); err != nil {
			return err
		}
	}
	return nil
}

// of gives the version that the findings are of.
func (k *kept) of() recordSum { return k.about.Versions[0].Record }

// read reads the project, which ends the lookup.
func (l *lookup) read() (read *Reading, err error) {
	defer func() { err = errors.Join(err, l.Close()) }()
	if l.was == nil {
		if err := l.next(); err != nil {
			return nil, err
		}
	}
	for l.was != nil {
		was := l.was
		l.was = nil
		read, err := l.goOn(l.host, was, l.since, true)
		if err != nil {
			return nil, err
		}
		if read != nil {
			return l.renewing(read), nil
		}
		if !l.current {
			l.renews = nil
		}
		if err := l.next(); err != nil {
			return nil, err
		}
	}
	if read, err = l.again(l.host); read == nil && err == nil {
		read, err = l.anew(l.host)
	}
	if err != nil || !l.current {
		return read, err
	}
	return l.renewing(read), nil
}

// renewing has a project know what may be another in it than in the findings.
func (l *lookup) renewing(read *Reading) *Reading {
	read.renews = l.renews
	if l.current {
		read.found = l.renews.Record
	} else {
		renews := l.renews.and(read.change)
		read.renews = &renews
	}
	return read
}

// used notes that somebody asked for the findings, and with them for the states beside.
func (l *lookup) used() error { return l.keeping.used(keptFindings, keptState, keptAhead) }

// useless has the lookup go on as if no findings were kept.
func (l *lookup) useless() error {
	err := l.Close()
	l.renews, l.current = nil, false
	return err
}

func (l *lookup) Close() error {
	found, was := l.found, l.was
	l.found, l.was = nil, nil
	return errors.Join(found.Close(), was.Close())
}

// Findings reads what Reading.KeepFindings kept of a project. It gives a reading where that is not all as the project is:
// only what is found in the files that are Changed may be another then, or in all if that is not known.
func (k *Keeper) Findings(host composer.Host, dir string, options Options, found any) (*Reading, error) {
	of, err := k.of(dir, options)
	if err != nil {
		return nil, err
	}
	l, err := of.lookup(host)
	if err != nil {
		return nil, err
	}
	if l.renews != nil {
		whole, err := summed(l.found.beside, of.identity(l.renews.Record), found)
		if err != nil {
			return nil, errors.Join(err, l.Close())
		}
		if !whole {
			if err := l.useless(); err != nil {
				return nil, err
			}
		}
	}
	if l.current {
		return nil, errors.Join(l.used(), l.Close())
	}
	return l.read()
}

// Found gives a project with its code for who knows its findings. It goes on from what is kept, where only code changed
// since, and is else read.
func (k *Keeper) Found(host composer.Host, dir string, options Options) (*Reading, error) {
	of, err := k.of(dir, options)
	if err != nil {
		return nil, err
	}
	l, err := of.lookup(host)
	if err != nil {
		return nil, err
	}
	return l.read()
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

// KeepFindings keeps what was found in all of the project, as JSON has it. It ends the use of the project. The findings go on
// from a state that is kept, and tell what they were read from themselves where that is not the same. Only where it would
// cost more to go on from there than to write a state are they kept with one of their own.
func (r *Reading) KeepFindings(found any) error {
	record, sum, err := r.recorded()
	if err != nil {
		return err
	}
	if r.was != nil && r.renews != nil {
		if wanted, err := r.wanted(keptFindings, sum, r.renews.Files); err != nil || !wanted {
			return err
		}
	}
	text, err := json.Marshal(found)
	if err != nil {
		return err
	}
	k := r.keeping
	from, base, err := r.base(record)
	if err != nil {
		return err
	}
	versions := []version{{Record: sum}}
	if base == nil {
		if from, err = r.keepLess(record, sum, knowsAnalysed); err != nil {
			return err
		}
		record = nil
	} else {
		if base.Record == sum {
			record = nil
		}
		versions = append(versions, *base)
	}
	if err := k.write(keptFindings, record, about{Versions: versions}, summing(text, k.identity(sum)), func(io.Writer) error { return nil }); err != nil {
		return err
	}
	r.found = sum
	if from == keptAhead {
		return nil
	}
	return errors.Join(r.Close(), k.remove(keptAhead))
}

// base gives the version of a state that is kept which the findings of the project are to go on from, with what changed since,
// and the kind of that, or nil where they need another one.
func (r *Reading) base(record []byte) (kind string, base *version, err error) {
	if r.was == nil {
		return "", nil, nil
	}
	if r.was.kind == keptAhead {
		there, err := r.keeping.open(keptState)
		if err != nil {
			return "", nil, err
		}
		if there != nil && there.about.Knows >= knowsAnalysed && standing(r.host, there.record) && standing(r.host, record) {
			return keptState, &version{Record: there.recorded()}, there.Close()
		}
		if err := there.Close(); err != nil {
			return "", nil, err
		}
	}
	if r.knows < knowsAnalysed {
		return "", nil, nil
	}
	if dear, err := r.dear(r.change.Files, 1); dear || err != nil {
		return "", nil, err
	}
	since := version{Record: r.was.recorded()}.and(r.change)
	return r.was.kind, &since, nil
}

// answering is what an answer rests on: a project as it was kept, and the question.
func (k *keeping) answering(record recordSum, question any) (string, error) {
	asked, err := json.Marshal(question)
	return k.identity(record) + string(asked), err
}

// Answer reads what Reading.KeepAnswer kept for a question, and tells whether the project is still the same.
func (k *Keeper) Answer(host composer.Host, dir string, options Options, question, answer any) (known bool, err error) {
	of, err := k.of(dir, options)
	if err != nil {
		return false, err
	}
	l, err := of.lookup(host)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, l.Close()) }()
	if !l.current {
		return false, nil
	}
	if known, err = of.answered(l.renews.Record, question, answer); known && err == nil {
		err = l.used()
	}
	return known, err
}

// Answered reads what KeepAnswer kept for a question about the version that the kept findings are of, and tells whether there
// is that.
func (r *Reading) Answered(question, answer any) (known bool, err error) {
	if r.renews == nil {
		return false, nil
	}
	return r.keeping.answered(r.renews.Record, question, answer)
}

func (k *keeping) answered(record recordSum, question, answer any) (known bool, err error) {
	rests, err := k.answering(record, question)
	if err != nil {
		return false, err
	}
	data, err := os.ReadFile(k.path(keptFindings) + answeredExt)
	if err != nil {
		return false, unlessGone(err)
	}
	return summed(data, rests, answer)
}

// KeepAnswer keeps the last answer to a question about a project, as JSON has it, if its findings are kept as it is.
func (r *Reading) KeepAnswer(question, answer any) error {
	if r.found == "" {
		return nil
	}
	k := r.keeping
	rests, err := k.answering(r.found, question)
	if err != nil {
		return err
	}
	text, err := json.Marshal(answer)
	if err != nil {
		return err
	}
	return files.WriteAs(k.path(keptFindings)+answeredExt, 0o600, func(to io.Writer) error {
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
