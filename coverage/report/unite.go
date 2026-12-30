package report

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
)

// clash is where two reports of one file do not agree, with what each of them says.
type clash struct{ at, left, right string }

func clashing[T comparable](left, right T, show func([]byte, T) []byte, at func() string) *clash {
	if left == right {
		return nil
	}
	return &clash{at(), string(show(nil, left)), string(show(nil, right))}
}

func appendUint(buf []byte, n uint32) []byte { return strconv.AppendUint(buf, uint64(n), 10) }

// unite puts what two reports say of one file into an empty third one, which shares no memory with
// them.
func (f *File) unite(a, b *File) *clash {
	f.reset(a.path)
	f.digest = a.digest
	if a.digest != b.digest {
		return &clash{fieldSHA256, strconv.Quote(a.digest.String()), strconv.Quote(b.digest.String())}
	}
	var failed *clash
	f.lines = unite(f.lines, a.lines, b.lines, func(l, r *Line) int { return cmp.Compare(l.Number, r.Number) }, func(l, r *Line) Line {
		return Line{l.Number, f.both(l.Hits, r.Hits)}
	})
	f.functions = unite(f.functions, a.functions, b.functions, func(l, r *Function) int { return l.Key.compare(r.Key) }, func(l, r *Function) Function {
		fn, c := f.function(l, r)
		failed = cmp.Or(failed, c)
		return fn
	})
	return failed
}

// unite merges two sorted lists. What is in one of them is united with itself, which copies it.
func unite[T any](into, a, b []T, compare func(l, r *T) int, both func(l, r *T) T) []T {
	for len(a) > 0 || len(b) > 0 {
		order := 0
		switch {
		case len(b) == 0:
			order = -1
		case len(a) == 0:
			order = 1
		default:
			order = compare(&a[0], &b[0])
		}
		switch {
		case order < 0:
			into, a = append(into, both(&a[0], &a[0])), a[1:]
		case order > 0:
			into, b = append(into, both(&b[0], &b[0])), b[1:]
		default:
			into, a, b = append(into, both(&a[0], &b[0])), a[1:], b[1:]
		}
	}
	return into
}

func (f *File) both(a, b Hits) Hits {
	from := len(f.hits)
	f.hits = appendBoth(f.hits, a, b)
	return since(f.hits, from)
}

func appendBoth(into []uint32, a, b Hits) []uint32 {
	for len(a) > 0 && len(b) > 0 {
		switch l, r := a[0], b[0]; {
		case l < r:
			into, a = append(into, l), a[1:]
		case l > r:
			into, b = append(into, r), b[1:]
		default:
			into, a, b = append(into, l), a[1:], b[1:]
		}
	}
	return append(append(into, a...), b...)
}

func (f *File) function(a, b *Function) (fn Function, failed *clash) {
	fn.Key, fn.Span = a.Key, a.Span
	failed = clashing(a.Span, b.Span, appendSpan, func() string { return fmt.Sprintf("span of function `%s`", fn.Key) })
	from := len(f.outcomes)
	f.outcomes = unite(f.outcomes, a.Outcomes, b.Outcomes, func(l, r *Outcome) int { return cmp.Compare(l.ID, r.ID) }, func(l, r *Outcome) Outcome {
		if failed == nil {
			failed = l.clash(r, fn.Key)
		}
		o := *l
		o.Hits = f.both(l.Hits, r.Hits)
		return o
	})
	fn.Outcomes = since(f.outcomes, from)
	from = len(f.loops)
	f.loops = unite(f.loops, a.Loops, b.Loops, func(l, r *Loop) int { return cmp.Compare(l.ID, r.ID) }, func(l, r *Loop) Loop {
		if failed == nil {
			failed = l.clash(r, fn.Key)
		}
		united := *l
		united.Zero, united.Second = f.both(l.Zero, r.Zero), f.both(l.Second, r.Second)
		return united
	})
	fn.Loops = since(f.loops, from)
	if failed == nil {
		fn.Paths, failed = unitePaths(a.Paths, b.Paths, fn.Key)
	}
	return fn, failed
}

func (o *Outcome) clash(other *Outcome, in Key) *clash {
	at := func(field string) func() string {
		return func() string { return fmt.Sprintf("%s of outcome %s in function `%s`", field, o.Name(), in) }
	}
	type kind struct{ kind, arm uint32 }
	return cmp.Or(
		clashing(o.Site, other.Site, appendUint, at(fieldSite)),
		clashing(kind{uint32(o.Kind), o.Arm}, kind{uint32(other.Kind), other.Arm}, func(buf []byte, k kind) []byte {
			return appendKind(buf, &Outcome{Kind: Kind(k.kind), Arm: k.arm})
		}, at(fieldKind)),
		clashing(o.Line, other.Line, appendUint, at(fieldLine)),
		clashing(o.Span, other.Span, appendSpan, at(fieldSpan)),
	)
}

func (l *Loop) clash(other *Loop, in Key) *clash {
	at := func(field string) func() string {
		return func() string { return fmt.Sprintf("%s of loop %s%d in function `%s`", field, loopMark, l.ID, in) }
	}
	return cmp.Or(
		clashing(l.Site, other.Site, appendUint, at(fieldSite)),
		clashing(l.Kind.String(), other.Kind.String(), appendText, at(fieldKind)),
		clashing(l.Line, other.Line, appendUint, at(fieldLine)),
		clashing(l.MaySkip, other.MaySkip, strconv.AppendBool, at(fieldZero)),
	)
}

// unitePaths shares the graph and what one of them alone has, which are never written to.
func unitePaths(a, b *Paths, in Key) (*Paths, *clash) {
	switch {
	case a == b:
		return a, nil
	case a == nil:
		return &Paths{b.Graph, b.Taken, b.Gaps | NotRecorded}, nil
	case b == nil:
		return &Paths{a.Graph, a.Taken, a.Gaps | NotRecorded}, nil
	case !a.Graph.equal(b.Graph):
		return nil, &clash{fmt.Sprintf("path graph of function `%s`", in), string(appendGraph(nil, a.Graph)), string(appendGraph(nil, b.Graph))}
	}
	taken := unite(make([]TakenPath, 0, max(len(a.Taken), len(b.Taken))), a.Taken, b.Taken, (*TakenPath).compare, func(l, r *TakenPath) TakenPath {
		return TakenPath{l.Entry, l.Outcomes, appendBoth(nil, l.Hits, r.Hits)}
	})
	return &Paths{a.Graph, slices.Clip(taken), a.Gaps | b.Gaps}, nil
}
