package report

import (
	"bytes"
	"fmt"
	"math/rand/v2"
	"slices"
	"strconv"
	"testing"
)

// world is the code and the tests that runs are made of: what a test does in it is always the same.
type world struct {
	subjects []Subject
	files    []File
	seed     uint64
}

const (
	seeds     = 200
	everybody = ^uint32(0)
)

func eachSeed(t *testing.T, test func(t *testing.T, r *rand.Rand)) {
	for seed := range uint64(seeds) {
		t.Run(strconv.FormatUint(seed, 10), func(t *testing.T) { test(t, rand.New(rand.NewPCG(seed, 7))) })
	}
}

func chance(r *rand.Rand) bool { return r.IntN(2) == 0 }

func newWorld(tb testing.TB, r *rand.Rand) *world {
	w := &world{seed: r.Uint64()}
	for i := range r.IntN(8) {
		w.subjects = append(w.subjects, Subject{Test, fmt.Sprintf("T\\C%d::t\"%d", i/3, i)})
	}
	for _, s := range []Subject{{Kind: Bootstrap}, {Providers, `T\C0`}, {ClassSetup, `T\C1`}, {ClassSetup, `T\C2`}, {Kind: BetweenTests}} {
		if chance(r) {
			w.subjects = append(w.subjects, s)
		}
	}
	paths := []string{"a.php", "app/b%25.php", "app/f%E9.php", "app/é{[.php", "src/x.php(3) : eval()'d code #0123456789abcdef", "z\"\\.php"}
	for _, path := range paths {
		if !chance(r) {
			continue
		}
		f := File{path: path}
		for i := range f.digest {
			f.digest[i] = byte(r.Uint32())
		}
		for n := uint32(1); n < 20; n += 1 + uint32(r.IntN(5)) {
			f.lines = append(f.lines, Line{Number: n})
		}
		for _, name := range []string{"{main}@" + path, "helper", `App\B::run`, `App\B::$v::get`, `App\B::$v0::set`, "class@anonymous@" + path + ":3-9#1::run", "{closure}@" + path + ":3-4", "{closure}@" + path + ":3-4#1"} {
			if chance(r) {
				f.functions = append(f.functions, randomFunction(tb, r, name))
			}
		}
		slices.SortFunc(f.functions, func(a, b Function) int { return a.Key.compare(b.Key) })
		w.files = append(w.files, f)
	}
	return w
}

func randomFunction(tb testing.TB, r *rand.Rand, name string) Function {
	key, err := parseKey(name)
	if err != nil {
		tb.Fatal(err)
	}
	fn := Function{Key: key}
	if chance(r) {
		fn.Span = Span{3, 1, 9, 2}
	}
	for id := uint32(r.IntN(3)); id < 9; id += 1 + uint32(r.IntN(4)) {
		o := Outcome{ID: id, Site: id * 2, Line: 3 + id, Kind: Kind(r.IntN(len(kindNames)))}
		if o.Kind.numbered() {
			o.Arm = uint32(r.IntN(4))
		}
		if chance(r) {
			o.Span = Span{o.Line, 4, o.Line, 9}
		}
		fn.Outcomes = append(fn.Outcomes, o)
	}
	for id := range uint32(r.IntN(3)) {
		fn.Loops = append(fn.Loops, Loop{ID: id, Site: id + 30, Line: id + 4, Kind: LoopKind(r.IntN(len(loopNames))), MaySkip: chance(r)})
	}
	if chance(r) {
		graph := PathGraph{Entries: []uint32{0}, Nodes: []PathNode{{Next: []PathStep{{0, 1}, {1, 1}}}, {Next: []PathStep{{2, 2}, {3, 2}}}, {Ends: true}}}
		fn.Paths = &Paths{Graph: &graph, Gaps: Gaps(r.IntN(256))}
		for i := range uint32(4) {
			fn.Paths.Taken = append(fn.Paths.Taken, TakenPath{Outcomes: []uint32{i / 2, 2 + i%2}})
		}
	}
	return fn
}

// run gives the report of a run of some subjects, by their bits. A subject does the same in each run
// of a salt.
func (w *world) run(subjects uint32, salt uint64) string {
	h := Header{
		Generator: Generator{Opcov: "1.0.0", PHP: "8.5.12", ThreadSafe: true, VM: VMHybrid},
		Settings:  Settings{CollectPaths: []string{"app", "src"}},
		Base:      Base{"/srv/app"},
	}
	var ran []int
	for i, s := range w.subjects {
		if subjects&(1<<i) != 0 {
			ran = append(ran, i)
			h.Tests.all = append(h.Tests.all, s)
		}
	}
	place := uint64(0)
	hits := func() (all Hits) {
		place++
		for at, i := range ran {
			if rand.New(rand.NewPCG(w.seed^salt, place<<8|uint64(i))).IntN(3) == 0 {
				all = append(all, uint32(at))
			}
		}
		return all
	}
	var out bytes.Buffer
	to := &writer{out: &out}
	_ = to.begin(&h)
	for _, f := range w.files {
		f.lines, f.functions = slices.Clone(f.lines), slices.Clone(f.functions)
		for i := range f.lines {
			f.lines[i].Hits = hits()
		}
		for i := range f.functions {
			fn := &f.functions[i]
			fn.Outcomes, fn.Loops = slices.Clone(fn.Outcomes), slices.Clone(fn.Loops)
			for j := range fn.Outcomes {
				fn.Outcomes[j].Hits = hits()
			}
			for j := range fn.Loops {
				if fn.Loops[j].MaySkip {
					fn.Loops[j].Zero = hits()
				}
				fn.Loops[j].Second = hits()
			}
			if fn.Paths != nil {
				paths := Paths{Graph: fn.Paths.Graph, Gaps: fn.Paths.Gaps}
				for _, t := range fn.Paths.Taken {
					if t.Hits = hits(); len(t.Hits) > 0 {
						paths.Taken = append(paths.Taken, t)
					}
				}
				fn.Paths = &paths
			}
		}
		_ = to.file(&f)
	}
	_ = to.end()
	return out.String()
}
