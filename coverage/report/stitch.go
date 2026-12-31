package report

import (
	"fmt"
	"io"
)

// Project is what stitching asks of the code as it is now.
type Project interface {
	// Gone tells whether nothing of a test class is left but what the partial run ran. It is asked for
	// the class of everything in the baseline.
	Gone(class string) bool
	// Runs tells whether there are tests of a class that is Gone, which the partial run then has to have.
	Runs(class string) bool
	// Was checks that a file of the baseline is what the change begins from.
	Was(path string, recorded Digest) error
	// Digest gives that of a source as it is now, by its path in the file system, if it is still there.
	Digest(path string) (d Digest, there bool, err error)
	// Settle checks what only the whole baseline tells, once all of the others were asked.
	Settle() error
}

// Stitch lays a run of some tests over the report of a run of all of them, and writes the report
// that a run of all would give now. It tells how many files changed in between. It is a
// Refusal where something that did not run again had run a file that changed, or where that ran outside
// every test, as nobody knows what the others do then.
//
// Which tests a changed declaration reaches that never ran a line of its file is for the project to tell.
func Stitch(out io.Writer, baseline, partial Input, project Project) (changes int, err error) {
	sources, err := openAll([]Input{baseline, partial})
	if err != nil {
		return 0, err
	}
	before, after := sources[0], sources[1]
	tests, err := stitchTests(before, after, project)
	if err != nil {
		return 0, err
	}
	kept := before.to
	before.to = nil
	united := new(File)
	err = lay(out, sources, tests, func(files []*File, w *writer) error {
		was, is := files[0], files[1]
		changed, err := before.reader.header.Base.compareToNow(was, is, partial.Name, project)
		if err != nil {
			return err
		}
		if changed {
			changes++
		}
		if was != nil && changed {
			if s, ran := before.stillRan(was, kept); ran {
				return Refuse("%s changed, and %s ran it in %s: what did not run again in %s may do something else now", was.path, s, baseline.Name, partial.Name)
			}
		}
		if was == nil || changed {
			if is == nil {
				return nil
			}
			return w.file(is)
		}
		was.renumber(kept)
		switch _, evaluated := EvalHost(was.path); {
		case is == nil && evaluated && !was.hit():
			return nil
		case is == nil:
			return w.file(was)
		}
		if c := united.unite(was, is); c != nil {
			return c.refusal(was.path, baseline.Name, partial.Name)
		}
		return w.file(united)
	})
	if err != nil {
		return changes, err
	}
	return changes, project.Settle()
}

// compareToNow tells whether a file is another one than in the baseline, and checks that the partial
// report is of the code as it is now. What eval ran is named by its code, so it never changes.
func (b Base) compareToNow(was, is *File, partial string, project Project) (changed bool, err error) {
	either := was
	if either == nil {
		either = is
	}
	if _, evaluated := EvalHost(either.path); evaluated {
		return false, nil
	}
	path := b.Disk(either.path)
	now, there, err := project.Digest(path)
	if err == nil && was != nil {
		err = project.Was(path, was.digest)
	}
	switch {
	case err != nil:
		return false, err
	case is != nil && !there:
		return false, fmt.Errorf("%s: %s is not there any more", partial, is.path)
	case is != nil && is.digest != now:
		return false, fmt.Errorf("%s: %s changed since the report was written", partial, is.path)
	}
	return was != nil && (!there || was.digest != now), nil
}

// stillRan gives something that ran a file and for which the partial run does not stand.
func (s *source) stillRan(f *File, kept []uint32) (Subject, bool) {
	tests := s.reader.header.Tests
	for hits := range f.Ran() {
		for _, hit := range hits {
			if subject := tests.At(hit); kept[hit] != dropped || subject.shared() {
				return subject, true
			}
		}
	}
	return Subject{}, false
}

// hit tells whether anything ran the file.
func (f *File) hit() bool {
	for hits := range f.Ran() {
		if len(hits) > 0 {
			return true
		}
	}
	return false
}

// stitchTests gives the table of a stitched report: that of the partial run, and of the baseline's
// what that does not stand for.
func stitchTests(baseline, partial *source, project Project) (all Tests, err error) {
	before, after := baseline.reader.header.Tests.all, partial.reader.header.Tests.all
	reran := map[string]bool{}
	for _, s := range partial.reader.header.Tests.Names() {
		reran[s.Class()] = true
	}
	gone := map[string]bool{}
	for _, s := range before {
		class := s.Class()
		if _, asked := gone[class]; asked || class == "" {
			continue
		}
		if gone[class] = project.Gone(class); gone[class] && !reran[class] && project.Runs(class) {
			return all, Refuse("%s has tests that changed and did not run again in %s", class, partial.name)
		}
	}
	replaced := func(s Subject) bool {
		return gone[s.Class()] || s.shared() || s.Kind != Test && reran[s.Name]
	}
	baseline.to, partial.to = make([]uint32, 0, len(before)), make([]uint32, 0, len(after))
	for len(before) > 0 || len(after) > 0 {
		order := -1
		switch {
		case len(before) == 0:
			order = 1
		case len(after) > 0:
			order = before[0].compare(after[0])
		}
		to := uint32(all.Len())
		leaves := order <= 0 && replaced(before[0])
		if order >= 0 {
			err = all.add(after[0])
			partial.to, after = append(partial.to, to), after[1:]
			to = dropped
		} else if leaves {
			to = dropped
		} else {
			err = all.add(before[0])
		}
		if err != nil {
			return all, err
		}
		if order <= 0 {
			baseline.to, before = append(baseline.to, to), before[1:]
		}
	}
	return all, nil
}
