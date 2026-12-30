package report

import (
	"bytes"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

type rerun struct {
	replaced []Subject
	changed  []string
}

func (r rerun) Replaces(s Subject) bool  { return slices.Contains(r.replaced, s) }
func (r rerun) Changed(path string) bool { return slices.Contains(r.changed, path) }

func stitched(baseline, partial string, over rerun) (string, error) {
	var out bytes.Buffer
	err := Stitch(&out, input("baseline.json", baseline), input("partial.json", partial), over)
	return out.String(), err
}

func TestStitchIsTheRunOfAll(t *testing.T) {
	eachSeed(t, func(t *testing.T, r *rand.Rand) {
		w := newWorld(t, r)
		again, gone := r.Uint32(), r.Uint32()
		baseline := merged(t, w.run(^again, 0), w.run(again, 1))
		var over rerun
		for i, s := range w.subjects {
			if gone&(1<<i) != 0 {
				over.replaced = append(over.replaced, s)
			}
		}
		got, err := stitched(baseline, w.run(again, 0), over)
		if err != nil {
			t.Fatal(err)
		}
		same(t, got, w.run(^gone|again, 0))
	})
}

func TestStitchTakesChangedFilesFromTheRerun(t *testing.T) {
	const head, tail = `"tests":["T::a","T::b"],"files":{`, "}}\n"
	file := func(digest, hits string) string {
		return `"app/Foo.php":{"sha256":"` + strings.Repeat(digest, 64) + `","lines":{"12":` + hits + `},"functions":{}}`
	}
	document := func(files string) string { return testdata(t, "stitch_head.json") + head + files + tail }
	one := func(files string) string { return swap(t, document(files), `,"T::b"`, "") }
	changed := rerun{changed: []string{"app/Foo.php"}}

	got, err := stitched(document(file("a", "[0]")), one(file("b", "[0]")), changed)
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, document(file("b", "[0]")))
	got, err = stitched(document(file("a", "[0]")), one(""), changed)
	if err != nil {
		t.Fatal(err)
	}
	same(t, got, document(""))

	_, err = stitched(document(file("a", "[0,1]")), one(file("b", "[0]")), changed)
	refusal(t, err, "app/Foo.php", "T::b", "baseline.json", "partial.json")
	_, err = stitched(document(file("a", "[0,1]")), one(file("b", "[0]")), rerun{})
	refusal(t, err, "sha256")
	_, err = stitched(document(""), swap(t, document(""), "8.5.12", "8.5.13"), rerun{})
	refusal(t, err, "generator.php")
}
