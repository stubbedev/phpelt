package report

import (
	"fmt"
	"io"
)

// Rerun is what a partial run did over: the tests that ran again, and the files that are no longer
// what the baseline ran.
type Rerun interface {
	// Replaces tells whether what the baseline has of a subject is left out. Every subject of the
	// partial report is, without being asked for.
	Replaces(s Subject) bool
	// Changed tells whether a file is another one than in the baseline, by its path in the report.
	Changed(path string) bool
}

// Stitch lays a run of some tests over the report of a run of all of them, and writes the report
// that a run of all would give now. It is a Refusal where a test that did not run again had run a
// file that changed, as nobody knows what it would do now.
func Stitch(out io.Writer, baseline, partial Input, rerun Rerun) error {
	sources, err := openAll([]Input{baseline, partial})
	if err != nil {
		return err
	}
	tests, err := stitchTests(sources[0], sources[1], rerun)
	if err != nil {
		return err
	}
	united := new(File)
	return lay(out, sources, tests, func(files []*File, w *writer) error {
		before, after := files[0], files[1]
		switch {
		case before == nil:
			return w.file(after)
		case rerun.Changed(before.path):
			for hits := range before.Ran() {
				if len(hits) > 0 {
					return &Refusal{fmt.Sprintf("%s changed, and %s ran it in %s but did not run again in %s", before.path, tests.At(hits[0]), baseline.Name, partial.Name)}
				}
			}
			if after == nil {
				return nil
			}
			return w.file(after)
		case after == nil:
			return w.file(before)
		}
		if c := united.unite(before, after); c != nil {
			return c.refusal(before.path, baseline.Name, partial.Name)
		}
		return w.file(united)
	})
}

// stitchTests gives the table of a stitched report: that of the partial run, and what is left of the
// baseline's.
func stitchTests(baseline, partial *source, rerun Rerun) (all Tests, err error) {
	before, after := baseline.reader.header.Tests.all, partial.reader.header.Tests.all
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
		if order >= 0 {
			err = all.add(after[0])
			partial.to, after = append(partial.to, to), after[1:]
			to = dropped
		} else if rerun.Replaces(before[0]) {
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
