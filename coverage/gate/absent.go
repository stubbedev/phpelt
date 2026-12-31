package gate

import (
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/symbols"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Absent is something that a report has of a file and that is not found in the code of it.
type Absent struct {
	Function string
	// Line and Text are of a branch or a loop. They are zero where the function is not in the code.
	Line uint32
	Text string
}

// AbsentFrom gives what of a file of a report is not found in its code. Nothing can tell of a branch
// that is not found whether a test has to take it. What PHP does by itself is in no code,
// and an abstract method has none; both are left out.
func AbsentFrom(code *Code, ran *report.File) ([]Absent, error) {
	e := &evaluation{Code: code, ran: ran}
	units := map[*report.Function]int{}
	for unit := range code.Branches.Units {
		key, err := code.key(ran.Path(), unit)
		if err != nil {
			return nil, err
		}
		if fn := e.functionOf(key, unit); fn != nil {
			units[fn] = unit
		}
	}
	declared := symbols.Build(code.Tree, code.Text, code.Names)
	var absent []Absent
	all := ran.Functions()
	for i := range all {
		fn := &all[i]
		name := fn.Key.String()
		unit, is := units[fn]
		if !is {
			if !declares(declared, fn.Key) {
				absent = append(absent, Absent{Function: name})
			}
			continue
		}
		for at, place := range e.located(unit, fn.Outcomes) {
			o := &fn.Outcomes[at]
			if _, decides := kinds[o.Kind]; decides && place == compiled.None {
				shown := e.shown(o)
				absent = append(absent, Absent{name, o.Line, shown.named()})
			}
		}
		for at, place := range e.loops(unit, fn.Loops) {
			if place == compiled.None {
				shown := shownLoop(&fn.Loops[at])
				absent = append(absent, Absent{name, shown.Line, shown.placeless()})
			}
		}
	}
	return absent, nil
}

// declares tells whether a class of a file has a method or a hook, which may be without code.
func declares(in *symbols.Table, key report.Key) bool {
	class, found := in.Class(key.Class().String())
	if !found {
		return false
	}
	name, kind := key.Member(), symbols.Method
	if property, is := key.Hooked(); is {
		name, kind = property, symbols.Property
	}
	for member := range class.Members() {
		if member.Kind() == kind && member.Name() == name {
			return true
		}
	}
	return false
}
