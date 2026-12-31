package gate

import (
	"slices"

	"github.com/stubbedev/phpkit/branches"

	"github.com/stubbedev/phpelt/coverage/touched"
)

// selected gives for each unit why it is checked, which is nothing for one that is not.
func (c *Code) selected(of *Wanted) [][]Reason {
	why := make([][]Reason, len(c.Branches.Units))
	add := func(unit int, reason Reason) {
		if !slices.Contains(why[unit], reason) {
			why[unit] = append(why[unit], reason)
		}
	}
	changed := Reason{}
	switch of.Extent {
	case touched.Whole, touched.Opaque:
		for i := range why {
			add(i, changed)
		}
	case touched.Parts:
		for _, lines := range of.Lines {
			for line := lines.First; line <= min(lines.Last, uint32(len(c.lines))); line++ {
				if unit := c.owner(line); c.declares(unit, line) {
					add(unit, changed)
				}
			}
		}
		for _, before := range of.Gaps {
			if unit := c.gap(before); c.declares(unit, before-1) {
				add(unit, changed)
			}
		}
	}
	for _, user := range of.Users {
		for i, member := range c.members {
			if member == user.Code {
				add(i, Reason{Uses: user.Of, Certainty: user.Certainty.String()})
			}
		}
	}
	for i, unit := range c.Branches.Units {
		if unit.Kind == branches.UnitClosure || unit.Kind == branches.UnitArrowFunction {
			for _, reason := range why[unit.Parent] {
				add(i, reason)
			}
		}
	}
	return why
}

// declares tells whether a line of a unit is not only of its attributes. What was taken out before
// the line on which the declaration starts was above it, as an attribute is.
func (c *Code) declares(unit int, line uint32) bool {
	return unit == 0 || line >= c.line(c.called[unit].Declared.Start)
}

// gap gives the innermost unit that has both sides of the place before a line.
func (c *Code) gap(before uint32) int {
	for i := len(c.Branches.Units) - 1; i > 0; i-- {
		if span := c.Branches.Units[i].Span; c.line(span.Start) < before && before <= c.ends(span) {
			return i
		}
	}
	return 0
}
