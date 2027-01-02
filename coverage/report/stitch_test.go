package report

import (
	"bytes"
	"errors"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type code struct {
	gone, runs []string
	now, was   map[string]Digest
}

func (c code) Gone(class string) bool { return slices.Contains(c.gone, class) }

func (c code) Runs(class string) bool { return slices.Contains(c.runs, class) }

func (c code) Was(path string, recorded Digest) error {
	if was, known := c.was[path]; known && was != recorded {
		return errors.New(path + " was another one")
	}
	return nil
}

func (c code) Digest(path string) (Digest, bool, error) {
	d, there := c.now[path]
	return d, there, nil
}

func (code) Settle() error { return nil }

func stitched(baseline, partial string, now code) (string, error) {
	var out bytes.Buffer
	_, err := Stitch(&out, input("baseline.json", baseline), input("partial.json", partial), now)
	return out.String(), err
}

func TestStitchIsTheRunOfAll(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		w := newWorld(t, r)
		again := r.Uint32()
		baseline := merged(t, w.run(^again, 0), w.run(again, 1))
		now := code{now: map[string]Digest{}}
		for _, f := range w.files {
			now.now[(Base{"/srv/app"}).Disk(f.path)] = f.digest
		}
		if chance(r) {
			now.gone = []string{`T\C1`}
		}
		reran := func(class string) bool {
			return slices.ContainsFunc(w.subjects, func(s Subject) bool {
				return s.Kind == Test && s.Class() == class && again&(1<<slices.Index(w.subjects, s)) != 0
			})
		}
		all := again
		for i, s := range w.subjects {
			replaced := s.Kind == Bootstrap || s.Kind == BetweenTests || slices.Contains(now.gone, s.Class()) || s.Kind != Test && reran(s.Class())
			if !replaced {
				all |= 1 << i
			}
		}
		got, err := stitched(baseline, w.run(again, 0), now)
		if err != nil {
			t.Fatal(err)
		}
		same(t, got, w.run(all, 0))
	})
}

func digest(digit string) (d Digest) {
	d, _ = parseDigest([]byte(strings.Repeat(digit, 64)))
	return d
}

func TestStitchOfChangedFiles(t *testing.T) {
	const evaluated = "app/Foo.php(3) : eval()'d code #1"
	file := func(path, digit, hits string) string {
		return `"` + path + `":{"sha256":"` + strings.Repeat(digit, 64) + `","lines":{"12":` + hits + `},"functions":{}}`
	}
	document := func(tests string, files ...string) string {
		return testdata(t, "stitch_head.json") + `"tests":[` + tests + `],"files":{` + strings.Join(files, ",") + "}}\n"
	}
	foo := func(digit, hits string) string { return file("app/Foo.php", digit, hits) }
	const a, both, bootstrap = `"T::a"`, `"T::a","T::b"`, `{"bucket":"bootstrap"}`
	now := map[string]Digest{filepath.FromSlash("/srv/app/app/Foo.php"): digest("b")}
	for _, tc := range []struct {
		name, baseline, partial string
		now                     map[string]Digest
		want                    string
		// refused and wrong are parts of the error.
		refused, wrong []string
	}{
		{name: "a changed file", baseline: document(both, foo("a", "[0]")), partial: document(a, foo("b", "[0]")), now: now, want: document(both, foo("b", "[0]"))},
		{name: "a changed file that nothing ran again", baseline: document(both, foo("a", "[0]")), partial: document(a), now: now, want: document(both)},
		{name: "a file that is gone", baseline: document(both, foo("a", "[0]")), partial: document(a), want: document(both)},
		{name: "a new file", baseline: document(both), partial: document(a, foo("b", "[0]")), now: now, want: document(both, foo("b", "[0]"))},
		{name: "a file as it was", baseline: document(both, foo("b", "[0,1]")), partial: document(a), now: now, want: document(both, foo("b", "[1]"))},
		{name: "evaluated code that nothing runs any more", baseline: document(both, file(evaluated, "a", "[0]")), partial: document(a), want: document(both)},
		{name: "evaluated code that a test still ran", baseline: document(both, file(evaluated, "a", "[0,1]")), partial: document(a), want: document(both, file(evaluated, "a", "[1]"))},
		{name: "a test that did not run again", baseline: document(both, foo("a", "[0,1]")), partial: document(a, foo("b", "[0]")), now: now, refused: []string{"app/Foo.php", "T::b", "baseline.json", "partial.json"}},
		{name: "a bootstrap that ran it", baseline: document(both+","+bootstrap, foo("a", "[2]")), partial: document(a+","+bootstrap, foo("b", "[1]")), now: now, refused: []string{"app/Foo.php", "bootstrap ran it"}},
		{name: "another PHP", baseline: document(both), partial: strings.Replace(document(a), "8.5.12", "8.5.13", 1), refused: []string{"generator.php"}},
		{name: "a partial run of older code", baseline: document(both), partial: document(a, foo("a", "[0]")), now: now, wrong: []string{"partial.json", "app/Foo.php changed"}},
		{name: "a partial run of code that is gone", baseline: document(both), partial: document(a, foo("a", "[0]")), wrong: []string{"partial.json", "app/Foo.php is not there"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := stitched(tc.baseline, tc.partial, code{now: tc.now})
			if tc.refused != nil {
				refusal(t, err, tc.refused...)
				return
			}
			for _, part := range tc.wrong {
				if _, refused := errors.AsType[*Refusal](err); err == nil || refused || !strings.Contains(err.Error(), part) {
					t.Errorf("no %q in %v", part, err)
				}
			}
			if tc.wrong == nil {
				if err != nil {
					t.Fatal(err)
				}
				same(t, got, tc.want)
			}
		})
	}
}
