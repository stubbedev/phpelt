package cli

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/fixes"
	"github.com/stubbedev/phpkit/refactor"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/internal/ui"
)

var fixFormats = []string{formatFiles, formatText, formatJSON}

// suggestion is one fix or simplification, with lines and columns from 1 and columns in bytes.
type suggestion struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"endLine"`
	EndColumn int    `json:"endColumn"`
	Rule      string `json:"rule"`
	Message   string `json:"message"`
	Edits     []hunk `json:"edits"`
}

// hunk are the whole lines from Line to EndLine and what they become.
type hunk struct {
	Line    int    `json:"line"`
	EndLine int    `json:"endLine"`
	Before  string `json:"before"`
	After   string `json:"after"`
}

// suggestions gives each fix and simplification of a file by itself.
func (f fixing) suggestions(path string, seen session.Inspection, simpler []refactor.Refactoring) (all []suggestion) {
	lines := ast.NewLines(seen.Src)
	add := func(rule, message string, at ast.Span, edits ast.TextEdits) {
		one := suggestion{Path: path, Rule: rule, Message: message, Edits: hunks(seen.Src, lines, edits)}
		one.Line, one.Column = place(lines, at.Start)
		one.EndLine, one.EndColumn = place(lines, at.End)
		all = append(all, one)
	}
	for _, issue := range seen.Issues() {
		if !f.wants(path, issue) {
			continue
		}
		if edits := fixes.All(f.Session, path, seen, func(one analyzer.Issue) bool { return one == issue }); len(edits) > 0 {
			add(issue.Code.String(), issue.Message(), issue.Focus(), edits)
		}
	}
	for _, r := range simpler {
		add(r.Rule.String(), r.Title, r.Span, r.Edits[path])
	}
	slices.SortStableFunc(all, func(x, y suggestion) int {
		if x.Line != y.Line {
			return x.Line - y.Line
		}
		return x.Column - y.Column
	})
	return all
}

func place(lines ast.Lines, offset uint32) (line, column int) {
	line, column = lines.Position(offset)
	return line + 1, column + 1
}

// hunks gives the lines that some edits change, those together that have a line in common.
func hunks(src string, lines ast.Lines, edits ast.TextEdits) (all []hunk) {
	sorted, err := edits.Sorted()
	if err != nil {
		return nil
	}
	for len(sorted) > 0 {
		first, end := wholeLines(lines, sorted[0].Span)
		n := 1
		for ; n < len(sorted); n++ {
			from, to := wholeLines(lines, sorted[n].Span)
			if from >= end {
				break
			}
			end = max(end, to)
		}
		whole := ast.Span{Start: lines[first], End: uint32(len(src))}
		if end < len(lines) {
			whole.End = lines[end]
		}
		var after strings.Builder
		at := whole.Start
		for _, edit := range sorted[:n] {
			after.WriteString(src[at:edit.Span.Start])
			after.WriteString(edit.Text)
			at = edit.Span.End
		}
		after.WriteString(src[at:whole.End])
		// It outlasts the project.
		all = append(all, hunk{Line: first + 1, EndLine: end, Before: strings.Clone(whole.Text(src)), After: after.String()})
		sorted = sorted[n:]
	}
	return all
}

// wholeLines gives the first line that a place has text of or stands in, and the one after the last.
func wholeLines(lines ast.Lines, at ast.Span) (first, end int) {
	first, _ = lines.Position(at.Start)
	last, column := lines.Position(at.End)
	if column > 0 || last == first {
		last++
	}
	return first, last
}

// suggest tells of each fix and simplification without making them.
func (a *App) suggest(found fixable, format string) error {
	all := []suggestion{}
	for _, one := range found.Offered {
		for _, each := range one.Each {
			each.Path = a.shown(each.Path)
			all = append(all, each)
		}
	}
	var err error
	if format == formatJSON {
		err = asJSON(a.Stdout, all)
	} else {
		_, err = io.WriteString(a.Stdout, a.suggestText(all))
	}
	if err != nil {
		return err
	}
	color := ui.Green
	if len(all) > 0 {
		color = ui.Red
	}
	fmt.Fprintf(a.Stderr, "%s in %s\n", a.err.Paint(counted(len(all), "suggestion"), color), counted(found.Files, "file"))
	if len(all) > 0 {
		return errFound
	}
	return nil
}

func (a *App) suggestText(all []suggestion) string {
	var out strings.Builder
	side := func(text, sign string, color ui.Attr) {
		for line := range strings.Lines(text) {
			out.WriteString("  " + a.out.Paint(sign+strings.TrimRight(line, "\r\n"), color) + "\n")
		}
	}
	for _, one := range all {
		fmt.Fprintf(&out, "%s:%d:%d: %s %s\n", a.out.Paint(one.Path, ui.Bold), one.Line, one.Column, one.Message, a.out.Paint("["+one.Rule+"]", ui.Gray))
		for _, h := range one.Edits {
			side(h.Before, "-", ui.Red)
			side(h.After, "+", ui.Green)
		}
	}
	return out.String()
}
