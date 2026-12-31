// Package markdown writes what a command found as Markdown, for a comment on a review.
package markdown

import (
	"fmt"
	"io"
	"net/url"
	"strings"
)

// Shown is how much of a list is written. A comment has to be read by people, and fit a forge.
const Shown = 50

// Document is one that is being written.
type Document struct{ out io.Writer }

// To begins a document.
func To(out io.Writer) Document { return Document{out} }

// Heading writes a heading, which level 1 is the topmost of.
func (d Document) Heading(level int, text string) {
	fmt.Fprintf(d.out, "%s %s\n\n", strings.Repeat("#", level), text)
}

// Text writes a paragraph.
func (d Document) Text(format string, args ...any) { fmt.Fprintf(d.out, format+"\n\n", args...) }

const sections = 3

// List writes items under a heading, or nothing where there are none.
func (d Document) List(title string, items []string) {
	if len(items) == 0 {
		return
	}
	d.Heading(sections, fmt.Sprintf("%s (%d)", title, len(items)))
	for _, item := range items[:min(len(items), Shown)] {
		fmt.Fprintf(d.out, "- %s\n", item)
	}
	if more := len(items) - Shown; more > 0 {
		fmt.Fprintf(d.out, "- and %d more\n", more)
	}
	fmt.Fprintln(d.out)
}

// Table writes rows under a heading, or nothing where there are none.
func (d Document) Table(title string, columns []string, rows [][]string) {
	if len(rows) == 0 {
		return
	}
	d.Heading(sections, fmt.Sprintf("%s (%d)", title, len(rows)))
	d.row(columns)
	fmt.Fprintf(d.out, "|%s\n", strings.Repeat(" --- |", len(columns)))
	for _, row := range rows[:min(len(rows), Shown)] {
		d.row(row)
	}
	if more := len(rows) - Shown; more > 0 {
		fmt.Fprintf(d.out, "\nand %d more\n", more)
	}
	fmt.Fprintln(d.out)
}

func (d Document) row(cells []string) {
	for _, cell := range cells {
		fmt.Fprintf(d.out, "| %s ", strings.ReplaceAll(cell, "|", `\|`))
	}
	fmt.Fprintln(d.out, "|")
}

// Code writes text as code, whatever is in it.
func Code(text string) string {
	fence, longest, run := "`", 0, 0
	for _, c := range text {
		if c != '`' {
			run = 0
			continue
		}
		run++
		longest = max(longest, run)
	}
	text = strings.Join(strings.Fields(text), " ")
	if longest > 0 {
		fence = strings.Repeat("`", longest+1)
		text = " " + text + " "
	}
	return fence + text + fence
}

// Segment writes a part of a path so that it can be in the address of a link.
func Segment(text string) string {
	return strings.NewReplacer("(", "%28", ")", "%29").Replace(url.PathEscape(text))
}
