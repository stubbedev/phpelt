package convert

import (
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"

	"github.com/stubbedev/phpelt/coverage/report"
)

// scored is what php-code-coverage counts of a class, a method or a function.
type scored struct {
	lines, branches, paths tally
	complexity             int
}

func (s *scored) include(other *scored) {
	s.lines.add(other.lines)
	s.branches.add(other.branches)
	s.paths.add(other.paths)
	s.complexity += other.complexity
}

func (s *scored) coveredLines() float64 {
	if s.lines.total == 0 {
		return 100
	}
	return s.lines.hundred()
}

// coverage gives how much of a hundred is covered: of the branches if any is, and else of the lines.
func (s *scored) coverage() float64 {
	if s.branches.covered > 0 {
		return s.branches.hundred()
	}
	return s.coveredLines()
}

func (s *scored) tested() bool {
	if s.branches.covered > 0 {
		return s.branches.whole()
	}
	return s.lines.whole()
}

func (s *scored) crap() string {
	if s.paths.covered > 0 {
		return crapOf(s.complexity, s.paths.hundred())
	}
	return crapOf(s.complexity, s.coveredLines())
}

// numberOf reads what crap gives.
func numberOf(crap string) float64 {
	number, _ := strconv.ParseFloat(crap, 64)
	return number
}

// callable is a method or a function with its branches among those of the outline.
type callable struct {
	*codecoverage.Callable
	scored
	from, to int
}

type unit struct {
	*codecoverage.Unit
	scored
	methods []callable
}

// choice is a branch of a callable, by its line.
type choice struct {
	line  uint32
	taken bool
}

// summed is what php-code-coverage sums up of a file, a directory or a project.
type summed struct {
	loc, comments                       int
	lines, branches, paths              tally
	classes, traits, methods, functions tally
	// files is how many there are, and unbranched those of them without a branch in the report.
	files, unbranched int
}

func (s *summed) add(other *summed) {
	s.loc += other.loc
	s.comments += other.comments
	s.lines.add(other.lines)
	s.branches.add(other.branches)
	s.paths.add(other.paths)
	s.classes.add(other.classes)
	s.traits.add(other.traits)
	s.methods.add(other.methods)
	s.functions.add(other.functions)
	s.files += other.files
	s.unbranched += other.unbranched
}

// units gives classes and traits together.
func (s *summed) units() tally {
	all := s.classes
	all.add(s.traits)
	return all
}

// outline is a file by its classes, methods and functions.
type outline struct {
	summed
	declared  codecoverage.Units
	units     []unit
	functions []callable
	// callables are the methods of all units and then the functions.
	callables []callable
	choices   []choice
	// tests has for each line how many ran it, and none where the line cannot run.
	tests []int
	// owners has for each line the place of its callable, counted from one.
	owners []int
}

// outlined finds what php-code-coverage counts of a file by the code in it.
func (c *conversion) outlined(f *report.File, p *found, o *outline) error {
	o.lay(p.code.Declared())
	o.summed = summed{files: 1, loc: p.statements.is.Lines, comments: p.statements.is.Comments}
	branched := false
	err := c.eachBranched(f, p, func(fn *report.Function, _ int) error {
		branched = true
		on := o.find(fn.Key)
		if on == nil {
			on = &callable{}
		}
		on.from = len(o.choices)
		for i := range p.ways {
			if w := &p.ways[i]; !w.left {
				o.choices = append(o.choices, choice{w.line, len(w.hits) > 0})
				on.branches.count(len(w.hits) > 0)
			}
		}
		on.to = len(o.choices)
		if !c.Paths {
			return nil
		}
		list, err := c.paths(p, fn)
		for _, listed := range list {
			on.paths.count(len(listed.Hits) > 0)
		}
		return err
	})
	if err != nil {
		return err
	}
	if !branched {
		o.unbranched = 1
	}
	o.count(p.counted, len(p.statements.group))
	o.sum()
	return nil
}

func (o *outline) lay(declared codecoverage.Units) {
	o.declared, o.units, o.callables, o.choices = declared, o.units[:0], o.callables[:0], o.choices[:0]
	add := func(list []codecoverage.Callable) {
		for i := range list {
			o.callables = append(o.callables, callable{Callable: &list[i], complexity: list[i].Complexity})
		}
	}
	for i := range declared.Classes {
		add(declared.Classes[i].Methods)
	}
	add(declared.Functions)
	left := o.callables
	for i := range declared.Classes {
		of := &declared.Classes[i]
		size := len(of.Methods)
		o.units, left = append(o.units, unit{Unit: of, methods: left[:size:size]}), left[size:]
	}
	o.functions = left
}

func (o *outline) find(key report.Key) *callable {
	in, name := o.functions, ""
	switch key.Kind() {
	case report.FunctionKey:
		name = report.Bytes(key.String())
	case report.MethodKey:
		class := report.Bytes(key.Class().String())
		i := slices.IndexFunc(o.units, func(u unit) bool { return u.Name == class })
		if i < 0 {
			return nil
		}
		in, name = o.units[i].methods, report.Bytes(key.Member())
	case report.MainKey, report.HookKey, report.ClosureKey:
		return nil
	}
	if i := slices.IndexFunc(in, func(c callable) bool { return c.Name == name }); i >= 0 {
		return &in[i]
	}
	return nil
}

// count gives the lines to the callables that they are in, of which the last one declared has a line
// that several are on.
func (o *outline) count(lines []counted, size int) {
	o.tests, o.owners = resized(o.tests, size), resized(o.owners, size)
	for i := range o.tests {
		o.tests[i] = none
	}
	for i := range o.callables {
		for line := o.callables[i].Start; line <= o.callables[i].End; line++ {
			o.owners[line] = i + 1
		}
	}
	for i := range lines {
		l := &lines[i]
		if l.dead {
			continue
		}
		o.tests[l.number] = len(l.hits)
		if int(l.number) > o.loc {
			continue
		}
		o.lines.count(len(l.hits) > 0)
		if owner := o.owners[l.number]; owner > 0 {
			o.callables[owner-1].lines.count(len(l.hits) > 0)
		}
	}
}

func (o *outline) sum() {
	for i := range o.units {
		u := &o.units[i]
		counted := false
		for j := range u.methods {
			m := &u.methods[j]
			u.include(&m.scored)
			if m.lines.total > 0 {
				counted = true
				o.methods.count(m.tested())
			}
		}
		o.branches.add(u.branches)
		o.paths.add(u.paths)
		if !counted {
			continue
		}
		kinds := &o.classes
		if u.Kind == codecoverage.TraitUnit {
			kinds = &o.traits
		}
		kinds.count(u.tested())
	}
	for i := range o.functions {
		fn := &o.functions[i]
		o.branches.add(fn.branches)
		o.paths.add(fn.paths)
		o.summed.functions.count(fn.tested())
	}
}

// account is a file with what a format sums up of it.
type account[T any] struct {
	outline
	kept T
}

// filed is what a format keeps of a file, and where the text of it is.
type filed[T any] struct {
	disk string
	at   span
	kept T
}

// accounts makes the text of each file by its outline, and gives the files in the order of their
// paths. What is kept of a file must not be part of the outline, which is written over.
func accounts[T any](c *conversion, from *report.Reader, render func(p *sheet[account[T]]) error) ([]filed[T], spool, error) {
	var files []filed[T]
	aside := spool{Scratch: c.Scratch}
	err := sheets(c, from, func(f *report.File, p *sheet[account[T]]) error {
		if err := c.outlined(f, &p.found, &p.of.outline); err != nil {
			return err
		}
		return render(p)
	}, func(p *sheet[account[T]]) error {
		at, err := aside.put(p.text)
		files = append(files, filed[T]{p.disk, at, p.of.kept})
		return err
	})
	slices.SortFunc(files, func(a, b filed[T]) int { return strings.Compare(a.disk, b.disk) })
	return files, aside, err
}
