package workspace

import (
	"errors"
	"slices"

	"github.com/stubbedev/phpkit/session"
)

// knowing is how much a state knows of a project. Each has all that those before it have.
type knowing uint8

const (
	// knowsDeclared is of a project that was opened, and not asked what is found in it or what uses what.
	knowsDeclared knowing = iota
	// knowsAnalysed is of one of which it is known what each file rests on that something can be found in, so that it is known
	// in which files something else may be found after a change.
	knowsAnalysed
	// knowsUses is of one that has what uses what too, for which all files were analysed.
	knowsUses
)

// about tells what a file of a project that is kept has.
type about struct {
	// Knows is what the state has, if the file has one.
	Knows knowing `json:"knows,omitempty"`
	// Versions begins with the one that it is of. After it may come the one that it was made from.
	Versions []version `json:"versions"`
}

// version is one of a project, by the record of what it was read from, with what may be another in what goes on from it.
type version struct {
	Record recordSum `json:"record"`
	// Files and Declares are those of session.Change.
	Files    []string `json:"files,omitempty"`
	Declares bool     `json:"declares,omitempty"`
}

func (v version) change() session.Change {
	return session.Change{Files: v.Files, Declares: v.Declares}
}

// and gives the version with what changed after that.
func (v version) and(later session.Change) version {
	all := v.change().And(later)
	return version{v.Record, all.Files, all.Declares}
}

// versionOf gives the version of some that a record is of.
func versionOf(versions []version, record recordSum) (version, bool) {
	at := slices.IndexFunc(versions, func(v version) bool { return v.Record == record })
	if at < 0 {
		return version{}, false
	}
	return versions[at], true
}

// apart gives in which files something else may be found in one of two kept files than in the other, by a version that both go
// on from, and tells whether there is one.
func (a about) apart(other about) (change session.Change, known bool) {
	for _, one := range a.Versions {
		if same, both := versionOf(other.Versions, one.Record); both {
			return one.and(same.change()).change(), true
		}
	}
	return change, false
}

// versions gives those of the state that the project is kept as. What was found in a version before stands but for what
// changed since, so that one is told of where the kept findings go on from it. Ahead tells that they still need the state
// beside, which is of a version nearer to theirs.
func (r *Reading) versions(record []byte, sum recordSum) (all []version, ahead bool, err error) {
	all = []version{{Record: sum}}
	l, err := r.keeping.lookup(r.host)
	if err != nil || l.found == nil {
		return all, false, errors.Join(err, l.Close())
	}
	switch {
	case l.current && standing(r.host, record):
		all = append(all, version{Record: l.found.of()})
	case l.was != nil && l.was.kind == keptAhead:
		ahead = true
	case r.was != nil && r.knows >= knowsAnalysed:
		for _, before := range r.was.about.Versions {
			if _, both := versionOf(l.found.about.Versions, before.Record); both {
				all = append(all, before.and(r.change))
				break
			}
		}
	}
	return all, ahead, l.Close()
}
