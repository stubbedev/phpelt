package gate

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Format is how a report is written.
type Format uint8

const (
	Text Format = iota
	JSON
	Markdown
)

var formats = [...]string{Text: "text", JSON: "json", Markdown: "markdown"}

func (f Format) String() string { return formats[f] }

// Formats gives the names of the formats.
func Formats() []string { return slices.Clone(formats[:]) }

// ErrFormat is given for a format that there is not.
var ErrFormat = errors.New("no such format")

// ParseFormat reads the name of a format.
func ParseFormat(name string) (Format, error) {
	if i := slices.Index(formats[:], name); i >= 0 {
		return Format(i), nil
	}
	return 0, fmt.Errorf("%w: %q", ErrFormat, name)
}

// Write writes the report, with its paths as shown gives them.
func (r *Report) Write(out io.Writer, format Format, shown func(path string) string) error {
	var err error
	switch format {
	case Text:
		_, err = io.WriteString(out, r.text(shown))
	case Markdown:
		_, err = io.WriteString(out, r.markdown(shown))
	case JSON:
		if err = json.MarshalWrite(out, r.written(shown), json.Deterministic(true)); err == nil {
			_, err = io.WriteString(out, "\n")
		}
	}
	return err
}

type writtenFunction struct {
	*Function `json:",inline"`
	Changed   bool     `json:"changed"`
	Uses      []Reason `json:"uses"`
}

type writtenFile struct {
	Path      string            `json:"path"`
	Untyped   bool              `json:"untyped,omitzero"`
	Functions []writtenFunction `json:"functions"`
}

type writtenReport struct {
	Verdict    Verdict       `json:"verdict"`
	Findings   int           `json:"findings"`
	Files      []writtenFile `json:"files"`
	Unloaded   []Unloaded    `json:"unloaded"`
	Unmeasured []Unmeasured  `json:"unmeasured"`
	Unresolved []Unresolved  `json:"unresolved"`
}

func (r *Report) written(shown func(string) string) writtenReport {
	all := writtenReport{Verdict: r.Verdict(), Findings: r.Findings(), Files: []writtenFile{}, Unloaded: slices.Clone(r.Unloaded), Unmeasured: slices.Clone(r.Unmeasured), Unresolved: append([]Unresolved{}, r.Unresolved...)}
	for i := range all.Unloaded {
		all.Unloaded[i].Path = shown(all.Unloaded[i].Path)
	}
	for i := range all.Unmeasured {
		all.Unmeasured[i].Path = shown(all.Unmeasured[i].Path)
	}
	for i := range r.Files {
		file := writtenFile{Path: shown(r.Files[i].Path), Untyped: r.Files[i].Untyped, Functions: []writtenFunction{}}
		for j := range r.Files[i].Functions {
			f := &r.Files[i].Functions[j]
			file.Functions = append(file.Functions, writtenFunction{Function: f, Changed: f.changed(), Uses: f.uses()})
		}
		all.Files = append(all.Files, file)
	}
	return all
}

func (f *Function) changed() bool { return slices.Contains(f.Why, Reason{}) }

func (f *Function) uses() []Reason {
	uses := []Reason{}
	for _, why := range f.Why {
		if why.Uses != "" {
			uses = append(uses, why)
		}
	}
	return uses
}

// reason says why a function that did not change itself is checked.
func (f *Function) reason() string {
	if f.changed() {
		return ""
	}
	var parts []string
	for _, use := range f.uses() {
		parts = append(parts, use.Uses)
	}
	return ", uses " + strings.Join(parts, ", ")
}

// message is a line about a function, and whether it is a finding.
type message struct {
	text  string
	finds bool
}

func finding(format string, args ...any) message { return message{fmt.Sprintf(format, args...), true} }

func note(format string, args ...any) message { return message{fmt.Sprintf(format, args...), false} }

// doubt says what is known of something that nothing rules out.
func doubt(unproven *Because, unlocated bool) string {
	switch {
	case unproven != nil:
		return "; only a docblock says that " + unproven.String()
	case unlocated:
		return "; its place in the code is not found, so nothing can rule it out"
	}
	return ""
}

// messages tells what there is to say of a function: the findings, then the rest.
func (f *Function) messages() (all []message) {
	if !f.InReport {
		all = append(all, note("not in the report: only its lines are checked"))
	}
	if len(f.Uncovered) > 0 {
		all = append(all, finding("uncovered lines: %s", ranges(f.Uncovered)))
	}
	for i := range f.Unseen {
		o := &f.Unseen[i]
		all = append(all, finding("%s", o.unseen(" at "+o.place())))
	}
	for i := range f.NeverZero {
		l := &f.NeverZero[i]
		all = append(all, finding("%s", l.neverZero(l.named())))
	}
	for i := range f.NeverTwice {
		l := &f.NeverTwice[i]
		all = append(all, finding("%s", l.neverTwice(l.named())))
	}
	for _, m := range f.Markers {
		all = append(all, finding("marker on line %d: %s", m.Line, m.Problem))
	}
	all = append(all, f.Paths.messages()...)
	for i := range f.Impossible {
		o := &f.Impossible[i]
		all = append(all, note("%s at %s cannot be taken: %s", o.named(), o.place(), o.Because))
	}
	for _, l := range f.NeverEmpty {
		all = append(all, note("%s cannot run zero times: %s", l.named(), l.Because))
	}
	for _, l := range f.NeverRepeated {
		all = append(all, note("%s cannot run two or more times: %s", l.named(), l.Because))
	}
	for _, l := range f.Unreachable {
		all = append(all, note("line %d cannot run: %s", l.Number, &l.Because))
	}
	for _, o := range f.OnlyOutside {
		all = append(all, note("%s %s at line %d only outside tests: %s", o.ID, o.What, o.Line, strings.Join(o.In, ", ")))
	}
	return all
}

func (o *Outcome) unseen(at string) string {
	return "unseen " + o.named() + at + doubt(o.Unproven, o.Unlocated)
}

func (l *Loop) neverZero(named string) string {
	iterates := ""
	if l.Iterates != "" && l.Unproven == nil {
		iterates = "; it iterates " + l.Iterates
	}
	return named + " never ran zero times" + iterates + doubt(l.Unproven, l.Unlocated)
}

func (l *Loop) neverTwice(named string) string {
	return named + " never ran two or more times" + doubt(l.Unproven, l.Unlocated)
}

func (l *Loop) named() string { return fmt.Sprintf("loop %s (%s, line %d)", l.ID, l.Kind, l.Line) }

func (o *Outcome) place() string {
	if !o.Span.Known() {
		return fmt.Sprintf("line %d", o.Line)
	}
	return fmt.Sprintf("%d:%d-%d:%d", o.Span.StartLine, o.Span.StartColumn, o.Span.EndLine, o.Span.EndColumn)
}

func (t *Through) messages() (all []message) {
	if t == nil {
		return nil
	}
	tell := note
	if t.Below() {
		tell = finding
	}
	if t.Feasible == nil {
		all = append(all, tell("paths: not counted: %s", t.Unknown))
	} else {
		most, held := "", fmt.Sprintf("at least %d%%", t.Threshold)
		if !t.Exact {
			most = "at most "
		}
		switch {
		case !t.Held:
			held = fmt.Sprintf("not held to %d%%: over the limit of %d", t.Threshold, t.Limit)
		case t.Below():
			held = fmt.Sprintf("below %d%%", t.Threshold)
		}
		all = append(all, tell("paths: %d of %s%s feasible taken (%s%%), %s", t.Taken, most, t.Feasible, t.percent(), held))
	}
	if len(t.Gaps) > 0 {
		all = append(all, note("paths are recorded incompletely: %s", strings.Join(t.Gaps, ", ")))
	}
	for _, way := range t.Untaken {
		all = append(all, note("untaken path: %s", told(way)))
	}
	if more := t.unlisted(); more != "" {
		all = append(all, note("and %s more untaken paths", more))
	}
	return all
}

func told(way []Outcome) string {
	if len(way) == 0 {
		return "no decision"
	}
	parts := make([]string, len(way))
	for i := range way {
		parts[i] = strings.TrimSpace(way[i].ID+" "+way[i].Kind) + " at " + way[i].place()
	}
	return strings.Join(parts, " -> ")
}

// ranges writes line numbers, with a range for those that follow each other.
func ranges(lines []uint32) string {
	var out []string
	for _, run := range runs(lines) {
		out = append(out, run.String())
	}
	return strings.Join(out, ", ")
}

func (u *Unloaded) told() string {
	text := "never loaded by any test"
	var parts []string
	if len(u.Lines) > 0 {
		parts = append(parts, "changed lines "+strings.Join(u.Lines, ", "))
	}
	if len(u.Gaps) > 0 {
		parts = append(parts, "lines removed before "+ranges(u.Gaps))
	}
	if len(u.Uses) > 0 {
		parts = append(parts, "uses "+strings.Join(u.Uses, ", "))
	}
	if len(parts) > 0 {
		text += ": " + strings.Join(parts, "; ")
	}
	return text
}

func (f *Function) lines() string {
	return fmt.Sprintf("lines %d-%d", f.Span.StartLine, max(f.Span.StartLine, f.Span.EndLine))
}

func (r *Report) text(shown func(string) string) string {
	var out strings.Builder
	for i := range r.Files {
		file := &r.Files[i]
		out.WriteString(shown(file.Path) + "\n")
		if file.Untyped {
			out.WriteString("  not among the files of the project: no type rules anything out\n")
		}
		for j := range file.Functions {
			f := &file.Functions[j]
			fmt.Fprintf(&out, "  %s (%s%s)\n", f.Name, f.lines(), f.reason())
			for _, m := range f.messages() {
				out.WriteString("    " + m.text + "\n")
			}
		}
	}
	for i := range r.Unloaded {
		fmt.Fprintf(&out, "%s\n  %s\n", shown(r.Unloaded[i].Path), r.Unloaded[i].told())
	}
	for _, u := range r.Unmeasured {
		fmt.Fprintf(&out, "not in the report: %s (%s)\n", shown(u.Path), u.Why)
	}
	for _, u := range r.Unresolved {
		out.WriteString("not checked: " + u.told() + "\n")
	}
	return out.String()
}

func (u Unresolved) told() string {
	return counted(u.Places, "place") + " that may use " + u.Of + ", of which only a name tells"
}

var markdownText = strings.NewReplacer("\\", "\\\\", "`", "\\`", "*", "\\*", "_", "\\_", "<", "&lt;", ">", "&gt;", "[", "\\[", "]", "\\]", "|", "\\|", "\n", " ")

// code writes text as code, with as many backticks around it as it needs.
func code(text string) string {
	fence := "`"
	for strings.Contains(text, fence) {
		fence += "`"
	}
	if len(fence) > 1 {
		return fence + " " + text + " " + fence
	}
	return fence + text + fence
}

// markdown writes the findings as a comment on a change, with what cannot come about folded away.
func (r *Report) markdown(shown func(string) string) string {
	var out strings.Builder
	out.WriteString("### Coverage of the change\n\n" + r.Summary() + "\n")
	var notes strings.Builder
	for i := range r.Files {
		file := &r.Files[i]
		var found strings.Builder
		for j := range file.Functions {
			f := &file.Functions[j]
			var finds, rest []string
			for _, m := range f.messages() {
				if m.finds {
					finds = append(finds, m.text)
				} else {
					rest = append(rest, m.text)
				}
			}
			head := fmt.Sprintf("- %s (%s%s)\n", code(f.Name), f.lines(), markdownText.Replace(f.reason()))
			list(&found, head, finds)
			list(&notes, "- "+code(shown(file.Path))+": "+head[2:], rest)
		}
		if found.Len() > 0 {
			out.WriteString("\n#### " + code(shown(file.Path)) + "\n\n" + found.String())
		}
	}
	if len(r.Unloaded) > 0 {
		out.WriteString("\n#### Files that no test loads\n\n")
		for i := range r.Unloaded {
			fmt.Fprintf(&out, "- %s: %s\n", code(shown(r.Unloaded[i].Path)), markdownText.Replace(r.Unloaded[i].told()))
		}
	}
	for _, u := range r.Unmeasured {
		fmt.Fprintf(&notes, "- %s is not in the report: %s\n", code(shown(u.Path)), markdownText.Replace(u.Why.String()))
	}
	for _, u := range r.Unresolved {
		notes.WriteString("- " + markdownText.Replace(u.told()) + "\n")
	}
	if notes.Len() > 0 {
		out.WriteString("\n<details><summary>Not counted</summary>\n\n" + notes.String() + "\n</details>\n")
	}
	return out.String()
}

func list(out *strings.Builder, head string, items []string) {
	if len(items) == 0 {
		return
	}
	out.WriteString(head)
	for _, item := range items {
		out.WriteString("  - " + markdownText.Replace(item) + "\n")
	}
}

// Summary says in a line what came of it.
func (r *Report) Summary() string {
	checked := counted(r.Functions(), "function") + " checked"
	switch r.Verdict() {
	case Found:
		text := counted(r.Findings(), "finding") + ", " + checked
		if n := len(r.Unloaded); n > 0 {
			text += ", " + counted(n, "file") + " that no test loads"
		}
		return text
	case Unknown:
		return "nothing found, but not all that changed can be told of, " + checked
	case Pass:
	}
	return "nothing found, " + checked
}

func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}
