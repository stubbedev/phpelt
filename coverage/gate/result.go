package gate

import (
	"cmp"
	"math/big"
	"slices"
	"strconv"
	"strings"

	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/branches/ruledout"

	"github.com/stubbedev/phpelt/coverage/report"
)

// Report is what was found.
type Report struct {
	// Files are those with a function that was checked.
	Files []File `json:"files"`
	// Unloaded are the files that a test should have run, and none did.
	Unloaded []Unloaded `json:"unloaded"`
	// Unmeasured are the files of which the report cannot tell.
	Unmeasured []Unmeasured `json:"unmeasured"`
	// Unresolved are places that may use what changed, and are not checked.
	Unresolved []Unresolved `json:"unresolved"`
}

// Verdict is what comes of it all.
type Verdict uint8

const (
	Pass Verdict = iota
	// Found is when something is left untested.
	Found
	// Unknown is when nothing was found, but it is not known whether tests run all that changed.
	Unknown
)

var verdicts = [...]string{Pass: "pass", Found: "findings", Unknown: "unknown"}

func (v Verdict) String() string { return verdicts[v] }

func (v Verdict) MarshalText() ([]byte, error) { return []byte(v.String()), nil }

// Verdict tells what comes of the report.
func (r *Report) Verdict() Verdict {
	switch {
	case r.Findings() > 0:
		return Found
	case slices.ContainsFunc(r.Unmeasured, func(u Unmeasured) bool { return u.changed && u.Why.Undecided() }):
		return Unknown
	}
	return Pass
}

// Findings counts what is left untested. A file that nothing loaded is one.
func (r *Report) Findings() int {
	n := len(r.Unloaded)
	for i := range r.Files {
		for j := range r.Files[i].Functions {
			n += r.Files[i].Functions[j].Findings()
		}
	}
	return n
}

// Functions counts those that were checked.
func (r *Report) Functions() (n int) {
	for i := range r.Files {
		n += len(r.Files[i].Functions)
	}
	return n
}

func (r *Report) sort() {
	slices.SortFunc(r.Files, func(x, y File) int { return strings.Compare(x.Path, y.Path) })
	slices.SortStableFunc(r.Unloaded, func(x, y Unloaded) int { return strings.Compare(x.Path, y.Path) })
	slices.SortStableFunc(r.Unmeasured, func(x, y Unmeasured) int { return strings.Compare(x.Path, y.Path) })
}

// Unloaded is a file that no test loaded.
type Unloaded struct {
	Path string `json:"path"`
	// Whole tells that all of it is new or asked for. Else Lines are those that changed, and Gaps the
	// lines before which some were taken out.
	Whole bool     `json:"whole,omitzero"`
	Lines []string `json:"lines,omitzero"`
	Gaps  []uint32 `json:"removedBefore,omitzero"`
	// Uses are the changed members that the file uses.
	Uses []string `json:"uses,omitzero"`
}

// Unmeasured is a file that is not in the report, with the reason.
type Unmeasured struct {
	Path string     `json:"path"`
	Why  report.Why `json:"why"`

	changed bool
}

// File is a file with the functions of it that were checked.
type File struct {
	Path string `json:"path"`
	// Untyped tells that the project does not have the file, so that no type rules anything out.
	Untyped   bool       `json:"untyped,omitzero"`
	Functions []Function `json:"functions"`
}

// Reason is why a function is checked: it changed, or it Uses a member that did.
type Reason struct {
	Uses      string `json:"uses,omitzero"`
	Certainty string `json:"certainty,omitzero"`
}

// Function is what was found in a function.
type Function struct {
	Key  report.Key `json:"-"`
	Name string     `json:"key"`
	Span Span       `json:"span"`
	Why  []Reason   `json:"-"`
	// InReport is false for a function that PHP did not compile, of which only the lines are checked.
	InReport bool `json:"inReport"`

	Uncovered     []uint32  `json:"uncoveredLines"`
	Unseen        []Outcome `json:"unseenOutcomes"`
	NeverZero     []Loop    `json:"loopsNeverZero"`
	NeverTwice    []Loop    `json:"loopsNeverTwice"`
	Markers       []Stray   `json:"strayMarkers"`
	Unreachable   []Line    `json:"unreachableLines"`
	Impossible    []Outcome `json:"impossibleOutcomes"`
	NeverEmpty    []Loop    `json:"loopsNonEmpty"`
	NeverRepeated []Loop    `json:"loopsNeverRepeated"`
	OnlyOutside   []Outside `json:"outsideTests"`
	Ran           []Ran     `json:"lines"`
	Paths         *Through  `json:"paths,omitzero"`
}

// Findings counts what is left untested in the function.
func (f *Function) Findings() int {
	n := len(f.Unseen) + len(f.NeverZero) + len(f.NeverTwice) + len(f.Markers)
	if len(f.Uncovered) > 0 {
		n++
	}
	if f.Paths != nil && f.Paths.Below() {
		n++
	}
	return n
}

// Span is a range of the source, with an end that is not in it.
type Span struct{ report.Span }

// MarshalJSON writes a span as its four numbers, or null where it is not known.
func (s Span) MarshalJSON() ([]byte, error) {
	if !s.Known() {
		return []byte("null"), nil
	}
	buf := []byte{'['}
	for i, n := range [...]uint32{s.StartLine, s.StartColumn, s.EndLine, s.EndColumn} {
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = strconv.AppendUint(buf, uint64(n), 10)
	}
	return append(buf, ']'), nil
}

// Outcome is one that a branch may have.
type Outcome struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Line uint32 `json:"line"`
	Span Span   `json:"span"`
	// Because is why it cannot come about, for one that is Impossible.
	Because *Because `json:"because,omitzero"`
	// Unproven is what would rule it out, but for docblocks, which PHP does not hold anybody to.
	Unproven *Because `json:"unproven,omitzero"`
	// Unlocated tells that the code does not say which branch it is of, so that nothing can rule it out.
	Unlocated bool `json:"unlocated,omitzero"`
}

// Loop is a loop of a function.
type Loop struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Line uint32 `json:"line"`
	// Iterates is the type of what a foreach goes over, where it is known.
	Iterates string   `json:"iterates,omitzero"`
	Because  *Because `json:"because,omitzero"`
	Unproven *Because `json:"unproven,omitzero"`
	// Unlocated tells that the code does not say which loop it is, so that nothing can rule it out.
	Unlocated bool `json:"unlocated,omitzero"`
}

// Line is a line that cannot run.
type Line struct {
	Number  uint32  `json:"line"`
	Because Because `json:"because"`
}

// Outside is an outcome or a loop that ran only outside of every test.
type Outside struct {
	ID   string   `json:"id"`
	What string   `json:"what"`
	Line uint32   `json:"line"`
	In   []string `json:"in"`
}

// Ran is a line with the tests that ran it, and what ran it outside of every test.
type Ran struct {
	Number  uint32   `json:"line"`
	Tests   []string `json:"tests"`
	Outside []string `json:"outside,omitzero"`
}

// Stray is a marker that rules nothing out.
type Stray struct {
	Line    uint32 `json:"line"`
	Problem string `json:"problem"`
}

// By is who says that something cannot come about.
type By uint8

const (
	ByType By = iota
	ByMarker
)

var bys = [...]string{ByType: "type", ByMarker: "marker"}

func (b By) MarshalText() ([]byte, error) { return []byte(bys[b]), nil }

// Because is why something cannot come about. ByType has the Type of what decides and what Is
// known by it, ByMarker the Reason that somebody wrote.
type Because struct {
	By     By     `json:"by"`
	Type   string `json:"type,omitzero"`
	Is     string `json:"is,omitzero"`
	Reason string `json:"reason,omitzero"`

	text string
}

func (b *Because) String() string { return b.text }

func byMarker(m marker) *Because {
	return &Because{By: ByMarker, Reason: m.reason, text: "marked " + m.directive + ": " + m.reason}
}

// facts are what the reasons of phpkit say of the type that decides, by name and in words.
var facts = [...]struct{ name, text string }{
	ruledout.Unreached:     {"unreached", "the code before it never gets there"},
	ruledout.AlwaysTruthy:  {"truthy", "its operand has type %s, which is always truthy"},
	ruledout.AlwaysFalsy:   {"falsy", "its operand has type %s, which is always falsy"},
	ruledout.NeverNull:     {"nonNull", "its operand has type %s, which is never null"},
	ruledout.AlwaysNull:    {"null", "its operand has type %s, which is always null"},
	ruledout.Matched:       {"exhaustive", "every value of its subject's type %s has an arm"},
	ruledout.NeverMatched:  {"neverMatched", "no value that is left of its subject's type %s goes there"},
	ruledout.Iterable:      {"iterable", "it iterates %s"},
	ruledout.NeverEmpty:    {"nonEmpty", "it iterates %s"},
	ruledout.AlwaysEmpty:   {"empty", "it iterates %s, which is always empty"},
	ruledout.NeverRepeated: {"neverRepeated", "its body always leaves it, or it has one item at most"},
}

func (c *Code) byType(of ruledout.Outcome) *Because {
	fact := facts[of.Reason]
	if of.Reason == ruledout.AlwaysTruthy && c.Branches.Outcomes[of.Outcome].Kind == branches.LoopZero {
		fact.text = "its first check always holds"
	}
	b := &Because{By: ByType, Is: fact.name, text: fact.text}
	if strings.Contains(fact.text, "%s") {
		b.Type = c.typeOf(of.By)
		b.text = strings.Replace(fact.text, "%s", b.Type, 1)
	}
	return b
}

// Count is a number that may be larger than 64 bits have room for. JSON has it as a string.
type Count struct{ big.Int }

func (c *Count) MarshalJSON() ([]byte, error) { return []byte(`"` + c.String() + `"`), nil }

// Through is how many of the ways through a function tests took.
type Through struct {
	Taken int `json:"taken"`
	// Feasible is nil where they cannot be counted, for the reason in Unknown.
	Feasible *Count `json:"feasible"`
	Unknown  string `json:"unknown,omitzero"`
	// Exact is false where there are at most so many.
	Exact     bool     `json:"exact"`
	Threshold uint8    `json:"threshold"`
	Limit     uint64   `json:"limit,omitzero"`
	Held      bool     `json:"held"`
	Gaps      []string `json:"gaps"`
	// Untaken are some of those that no test took.
	Untaken [][]Outcome `json:"untaken"`
}

// Below tells whether tests took too few of the ways.
func (t *Through) Below() bool {
	switch {
	case t.Feasible == nil:
		return true
	case !t.Held:
		return false
	}
	taken := big.NewInt(int64(t.Taken) * 100)
	return taken.Cmp(new(big.Int).Mul(&t.Feasible.Int, big.NewInt(int64(t.Threshold)))) < 0
}

// unlisted gives how many ways no test took besides those in Untaken, where there are any.
func (t *Through) unlisted() string {
	if t.Feasible == nil {
		return ""
	}
	more := new(big.Int).Sub(&t.Feasible.Int, big.NewInt(int64(t.Taken+len(t.Untaken))))
	if more.Sign() <= 0 {
		return ""
	}
	return more.String()
}

func (t *Through) percent() string {
	if t.Feasible.Sign() == 0 {
		return "100"
	}
	return new(big.Int).Div(big.NewInt(int64(t.Taken)*100), &t.Feasible.Int).String()
}

func compareStrays(x, y Stray) int { return cmp.Compare(x.Line, y.Line) }
