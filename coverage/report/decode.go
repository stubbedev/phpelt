package report

import (
	"errors"
	"fmt"
	"slices"
)

const (
	fieldSHA256    = "sha256"
	fieldLines     = "lines"
	fieldFunctions = "functions"
	fieldSpan      = "span"
	fieldOutcomes  = "outcomes"
	fieldLoops     = "loops"
	fieldID        = "id"
	fieldSite      = "site"
	fieldKind      = "kind"
	fieldLine      = "line"
	fieldHits      = "hits"
	fieldZero      = "zero"
	fieldSecond    = "second"
	fieldGraph     = "graph"
	fieldTaken     = "taken"
	fieldGaps      = "gaps"
	fieldNodes     = "nodes"
	fieldEntries   = "entries"
	fieldEnds      = "ends"
	fieldNext      = "next"
	fieldEntry     = "entry"

	outcomeMark = "o"
	loopMark    = "l"

	// dropped stands in a table of tests for one that is left out.
	dropped = ^uint32(0)
)

var (
	generatorMembers = members{names: []string{fieldOpcov, fieldPHP, fieldZTS, fieldVM}}
	settingsMembers  = members{names: []string{fieldCollectPaths, fieldExcludePaths, fieldExcludePattern}}
	baseMembers      = members{names: []string{fieldMode, fieldRoot}, optional: 1}
	bucketMembers    = members{names: []string{fieldBucket, fieldClass}, optional: 1}
	fileMembers      = members{names: []string{fieldSHA256, fieldLines, fieldFunctions}}
	functionMembers  = map[Version]members{
		V1: {names: []string{fieldSpan, fieldOutcomes, fieldLoops}},
		V2: {names: []string{fieldSpan, fieldOutcomes, fieldLoops, memberPaths}, optional: 1},
	}
	outcomeMembers = members{names: []string{fieldID, fieldSite, fieldKind, fieldLine, fieldSpan, fieldHits}}
	loopMembers    = members{names: []string{fieldID, fieldSite, fieldKind, fieldLine, fieldZero, fieldSecond}}
	pathsMembers   = members{names: []string{fieldGraph, fieldTaken, fieldGaps}}
	graphMembers   = members{names: []string{fieldNodes, fieldEntries}}
	nodeMembers    = members{names: []string{fieldEnds, fieldNext}}
	takenMembers   = members{names: []string{fieldEntry, fieldOutcomes, fieldHits}}
	modeNames      = []string{modeRelative, modeAbsolute}
)

func (c *cursor) generator() (g Generator, err error) {
	err = c.object(generatorMembers, func(member int) (err error) {
		switch generatorMembers.names[member] {
		case fieldOpcov:
			g.Opcov, err = c.text()
		case fieldPHP:
			g.PHP, err = c.text()
		case fieldZTS:
			g.ThreadSafe, err = c.flag()
		case fieldVM:
			var i int
			i, err = c.word(vmNames)
			g.VM = VM(i)
		}
		return err
	})
	return g, err
}

func (c *cursor) settings() (s Settings, err error) {
	err = c.object(settingsMembers, func(member int) (err error) {
		switch settingsMembers.names[member] {
		case fieldCollectPaths:
			s.CollectPaths, err = c.set()
		case fieldExcludePaths:
			s.ExcludePaths, err = c.set()
		case fieldExcludePattern:
			s.ExcludePattern, err = optional(c, c.text)
		}
		return err
	})
	return s, err
}

func (c *cursor) set() (all []string, err error) {
	err = c.array(func() error {
		text, err := c.text()
		if err != nil {
			return err
		}
		if n := len(all); n > 0 && all[n-1] >= text {
			return fmt.Errorf("%q does not come before %q", all[n-1], text)
		}
		all = append(all, text)
		return nil
	})
	return all, err
}

func (c *cursor) base() (Base, error) {
	mode := 0
	var root *string
	err := c.object(baseMembers, func(member int) (err error) {
		switch baseMembers.names[member] {
		case fieldMode:
			mode, err = c.word(modeNames)
		case fieldRoot:
			root, err = optional(c, c.text)
		}
		return err
	})
	switch relative := modeNames[mode] == modeRelative; {
	case err != nil:
		return Base{}, err
	case relative && root == nil:
		return Base{}, errors.New("relative paths without a root")
	case relative:
		return newBase(*root)
	case root != nil:
		return Base{}, errors.New("absolute paths with a root")
	}
	return Base{}, nil
}

func (c *cursor) subject(version Version) (Subject, error) {
	if version == V1 || c.peek() != '{' {
		name, err := c.text()
		return Subject{Test, name}, err
	}
	var name string
	var class *string
	err := c.object(bucketMembers, func(member int) (err error) {
		switch bucketMembers.names[member] {
		case fieldBucket:
			name, err = c.text()
		case fieldClass:
			class, err = optional(c, c.text)
		}
		return err
	})
	if err != nil {
		return Subject{}, err
	}
	return newBucket(name, class)
}

// decoder reads the entry of a file.
type decoder struct {
	cursor
	into    *File
	version Version
	// tests is how many there are in the table of the report, and to where each goes in the table that
	// hits are wanted for. Nil leaves them as they are.
	tests int
	to    []uint32
}

func (d *decoder) file() error {
	f := d.into
	err := d.object(fileMembers, func(member int) (err error) {
		switch fileMembers.names[member] {
		case fieldSHA256:
			var quoted []byte
			if quoted, err = d.quoted(); err == nil {
				f.digest, err = parseDigest(quoted[1 : len(quoted)-1])
			}
		case fieldLines:
			err = d.lines()
		case fieldFunctions:
			err = d.functions()
		}
		return err
	})
	if err != nil {
		return err
	}
	return f.nameFunctions()
}

func (d *decoder) lines() error {
	f := d.into
	if err := d.open('{'); err != nil {
		return err
	}
	for last := uint32(0); d.more('}'); {
		quoted, err := d.name()
		if err != nil {
			return err
		}
		number, sound := parseNumber(quoted[1 : len(quoted)-1])
		if !sound || number == 0 {
			return fmt.Errorf("%s is no line", quoted)
		}
		if number <= last {
			return fmt.Errorf("line %d does not come before %d", last, number)
		}
		last = number
		hits, err := d.hits(&f.hits)
		if err != nil {
			return fmt.Errorf("line %d: %w", number, err)
		}
		f.lines = append(f.lines, Line{number, hits})
	}
	return nil
}

// hits reads what ran something into memory that many of them share.
func (d *decoder) hits(memory *[]uint32) (Hits, error) {
	from := len(*memory)
	if err := d.open('['); err != nil {
		return nil, err
	}
	for last := int64(-1); d.more(']'); {
		hit, err := d.number()
		switch {
		case err != nil:
			return nil, err
		case int64(hit) <= last:
			return nil, fmt.Errorf("the hit %d does not come before %d", last, hit)
		case int(hit) >= d.tests:
			return nil, fmt.Errorf("a hit of test %d in a table of %d", hit, d.tests)
		}
		last = int64(hit)
		if d.to != nil {
			hit = d.to[hit]
		}
		if hit != dropped {
			*memory = append(*memory, hit)
		}
	}
	return since(*memory, from), nil
}

// since gives what was added to memory, so that adding to it does not write over what follows.
func since[T any](memory []T, from int) []T { return memory[from:len(memory):len(memory)] }

func (d *decoder) functions() error {
	f := d.into
	if err := d.open('{'); err != nil {
		return err
	}
	for d.more('}') {
		quoted, err := d.name()
		if err != nil {
			return err
		}
		if f.text, err = unquote(f.text, quoted); err != nil {
			return err
		}
		f.ends = append(f.ends, len(f.text))
		fn, err := d.function()
		if err != nil {
			return fmt.Errorf("%s: %w", quoted, err)
		}
		f.functions = append(f.functions, fn)
	}
	return nil
}

// nameFunctions gives the functions their keys, whose text they share, and sorts them.
func (f *File) nameFunctions() (err error) {
	all, from := string(f.text), 0
	for i, end := range f.ends {
		fn := &f.functions[i]
		if fn.Key, err = parseKey(all[from:end]); err != nil {
			return err
		}
		if file := fn.Key.file(); file != "" && file != f.path {
			return fmt.Errorf("the function %q is of another file", fn.Key)
		}
		from = end
	}
	order := func(a, b Function) int { return a.Key.compare(b.Key) }
	if !slices.IsSortedFunc(f.functions, order) {
		slices.SortFunc(f.functions, order)
	}
	for i := 1; i < len(f.functions); i++ {
		if f.functions[i-1].Key == f.functions[i].Key {
			return fmt.Errorf("the function %q is there twice", f.functions[i].Key)
		}
	}
	return nil
}

func (d *decoder) function() (fn Function, err error) {
	f, of := d.into, functionMembers[d.version]
	err = d.object(of, func(member int) (err error) {
		switch of.names[member] {
		case fieldSpan:
			fn.Span, err = d.span()
		case fieldOutcomes:
			from := len(f.outcomes)
			err = d.array(func() error {
				o, err := d.outcome()
				if n := len(f.outcomes); err == nil && n > from && f.outcomes[n-1].ID >= o.ID {
					err = fmt.Errorf("%s does not come before %s", f.outcomes[n-1].Name(), o.Name())
				}
				f.outcomes = append(f.outcomes, o)
				return err
			})
			fn.Outcomes = since(f.outcomes, from)
		case fieldLoops:
			from := len(f.loops)
			err = d.array(func() error {
				l, err := d.loop()
				if n := len(f.loops); err == nil && n > from && f.loops[n-1].ID >= l.ID {
					err = fmt.Errorf("loop %d does not come before %d", f.loops[n-1].ID, l.ID)
				}
				f.loops = append(f.loops, l)
				return err
			})
			fn.Loops = since(f.loops, from)
		case memberPaths:
			fn.Paths, err = d.paths()
		}
		return err
	})
	return fn, err
}

func (d *decoder) span() (s Span, err error) {
	if d.null() {
		return s, nil
	}
	parts, n := [...]*uint32{&s.StartLine, &s.StartColumn, &s.EndLine, &s.EndColumn}, 0
	err = d.array(func() (err error) {
		if n < len(parts) {
			*parts[n], err = d.number()
		}
		n++
		return err
	})
	if err == nil && (n != len(parts) || !s.sound()) {
		err = errors.New("not a line and column before another line and column")
	}
	return s, err
}

// id reads the name of an outcome or loop: a letter and a number.
func (d *decoder) id(mark string) (uint32, error) {
	quoted, err := d.quoted()
	if err != nil {
		return 0, err
	}
	return parseID(quoted, mark)
}

func parseID(quoted []byte, mark string) (uint32, error) {
	if n, sound := parseNumber(quoted[min(1+len(mark), len(quoted)-1) : len(quoted)-1]); sound && string(quoted[1:1+len(mark)]) == mark {
		return n, nil
	}
	return 0, fmt.Errorf("%s is not %s and a number", quoted, mark)
}

func (d *decoder) line() (uint32, error) {
	n, err := d.number()
	if err == nil && n == 0 {
		err = errors.New("lines begin at 1")
	}
	return n, err
}

func (d *decoder) outcome() (o Outcome, err error) {
	err = d.object(outcomeMembers, func(member int) (err error) {
		switch outcomeMembers.names[member] {
		case fieldID:
			o.ID, err = d.id(outcomeMark)
		case fieldSite:
			o.Site, err = d.number()
		case fieldKind:
			o.Kind, o.Arm, err = d.kind()
		case fieldLine:
			o.Line, err = d.line()
		case fieldSpan:
			o.Span, err = d.span()
		case fieldHits:
			o.Hits, err = d.hits(&d.into.hits)
		}
		return err
	})
	if err == nil && o.Span.Known() && (o.Line < o.Span.StartLine || o.Line > o.Span.EndLine) {
		err = fmt.Errorf("line %d of %s is not in its span", o.Line, o.Name())
	}
	return o, err
}

func (d *decoder) kind() (Kind, uint32, error) {
	if d.peek() != '{' {
		i, err := d.word(kindNames)
		if err == nil && Kind(i).numbered() {
			err = fmt.Errorf("%s without a number", Kind(i))
		}
		return Kind(i), 0, err
	}
	d.at++
	if !d.more('}') {
		return 0, 0, errors.New("a kind without a name")
	}
	quoted, err := d.name()
	if err != nil {
		return 0, 0, err
	}
	i := position(kindNames, quoted)
	if i < 0 || !Kind(i).numbered() {
		return 0, 0, fmt.Errorf("%s is no kind with a number", quoted)
	}
	arm, err := d.number()
	if err == nil && d.more('}') {
		err = errors.New("a kind with two names")
	}
	return Kind(i), arm, err
}

func (d *decoder) loop() (l Loop, err error) {
	err = d.object(loopMembers, func(member int) (err error) {
		switch loopMembers.names[member] {
		case fieldID:
			l.ID, err = d.id(loopMark)
		case fieldSite:
			l.Site, err = d.number()
		case fieldKind:
			var i int
			i, err = d.word(loopNames)
			l.Kind = LoopKind(i)
		case fieldLine:
			l.Line, err = d.line()
		case fieldZero:
			if l.MaySkip = !d.null(); l.MaySkip {
				l.Zero, err = d.hits(&d.into.hits)
			}
		case fieldSecond:
			l.Second, err = d.hits(&d.into.hits)
		}
		return err
	})
	return l, err
}

// paths reads the paths of a function. They have memory of their own, as few reports have any.
func (d *decoder) paths() (*Paths, error) {
	p := new(Paths)
	err := d.object(pathsMembers, func(member int) (err error) {
		switch pathsMembers.names[member] {
		case fieldGraph:
			p.Graph, err = optional(&d.cursor, d.graph)
		case fieldTaken:
			err = d.array(func() error {
				t, err := d.taken()
				p.Taken = append(p.Taken, t)
				return err
			})
		case fieldGaps:
			err = d.array(func() error {
				i, err := d.word(gapNames)
				gap := Gaps(1) << i
				if err == nil && p.Gaps >= gap {
					err = fmt.Errorf("the gap %s is not in order", gapNames[i])
				}
				p.Gaps |= gap
				return err
			})
		}
		return err
	})
	if err == nil {
		err = p.check()
	}
	p.Taken = slices.DeleteFunc(p.Taken, func(t TakenPath) bool { return len(t.Hits) == 0 })
	return p, err
}

func (d *decoder) graph() (g PathGraph, err error) {
	err = d.object(graphMembers, func(member int) (err error) {
		switch graphMembers.names[member] {
		case fieldNodes:
			err = d.array(func() error {
				node, err := d.node()
				g.Nodes = append(g.Nodes, node)
				return err
			})
		case fieldEntries:
			g.Entries, err = d.numbers(d.number)
		}
		return err
	})
	if err == nil {
		err = g.check()
	}
	return g, err
}

func (d *decoder) numbers(read func() (uint32, error)) (all []uint32, err error) {
	err = d.array(func() error {
		n, err := read()
		all = append(all, n)
		return err
	})
	return all, err
}

func (d *decoder) node() (n PathNode, err error) {
	err = d.object(nodeMembers, func(member int) (err error) {
		switch nodeMembers.names[member] {
		case fieldEnds:
			n.Ends, err = d.flag()
		case fieldNext:
			if err = d.open('{'); err != nil {
				return err
			}
			for d.more('}') {
				quoted, err := d.name()
				if err != nil {
					return err
				}
				var step PathStep
				if step.Outcome, err = parseID(quoted, outcomeMark); err != nil {
					return err
				}
				if step.Node, err = d.number(); err != nil {
					return err
				}
				n.Next = append(n.Next, step)
			}
		}
		return err
	})
	return n, err
}

func (d *decoder) taken() (t TakenPath, err error) {
	named := false
	err = d.object(takenMembers, func(member int) (err error) {
		switch takenMembers.names[member] {
		case fieldEntry:
			t.Entry, err = d.number()
		case fieldOutcomes:
			t.Outcomes, err = d.numbers(func() (uint32, error) { return d.id(outcomeMark) })
		case fieldHits:
			named = !d.empty()
			var own []uint32
			t.Hits, err = d.hits(&own)
		}
		return err
	})
	if err == nil && !named {
		err = fmt.Errorf("nothing took the path %s", &t)
	}
	return t, err
}

// empty tells whether an empty array is next.
func (d *decoder) empty() bool {
	ahead := d.cursor
	return ahead.open('[') == nil && !ahead.more(']')
}
