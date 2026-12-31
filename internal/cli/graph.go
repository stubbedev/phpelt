package cli

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/markdown"
	"github.com/stubbedev/phpelt/review"
)

const flagLinks = "link-template"

func (a *App) graphCmd() *cobra.Command {
	var of chosen
	var changed changed
	var path, format, links string
	depth := uint(2)
	formats := []string{formatMarkdown, formatJSON}
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Draw what a change reaches, before and after it, for a review",
		Long: `Draw a change for its review: the members that it is of, what leads to them on both sides,
and which uses it adds, takes away or leads somewhere else. What deserves a look comes
first: uses of what declares something else now, uses that lead elsewhere though nobody
changed them, routes to what is gone, and what no test ran.

` + changedText,
		Example: "  phpelt graph --base main\n  phpelt graph --base main --report build/coverage.json --format json\n" +
			"  phpelt graph --base origin/main --head HEAD --link-template 'https://example.com/blob/{commit}/{path}#L{first}-L{last}'",
		Args:    cobra.NoArgs,
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := known(format, formats); err != nil {
				return err
			}
			if links != "" && changed.of.Head == "" {
				return errors.New("a link leads to a commit: name that of the change with --head")
			}
			s, err := a.sides(cmd.Context(), &of, &changed)
			if err != nil {
				return err
			}
			before, err := s.Before()
			if err != nil {
				return err
			}
			after, err := s.After()
			if err != nil {
				return err
			}
			found, err := review.Draw(cmd.Context(), before, after, s.Change, int(depth))
			if err != nil {
				return err
			}
			if path != "" {
				if err := a.opened(path, func(from io.Reader) error { return impact.Test(found, from, s.dir, s.Change) }); err != nil {
					return err
				}
			}
			return files.Buffered(a.Stdout, func(out io.Writer) error {
				if format == formatJSON {
					return asJSON(out, found)
				}
				drawn{found, links}.markdown(out)
				return nil
			})
		},
	}
	of.project(cmd)
	changed.flags(cmd)
	cmd.Flags().UintVar(&depth, flagDepth, depth, "how many uses to follow one after the other, or 0 for any `number`")
	cmd.Flags().StringVar(&path, flagReport, "", "the `report` of a run of the tests before the change, to tell what they ran of it")
	cmd.Flags().StringVar(&links, flagLinks, "", "with --head, link members to this `URL`, in which {commit}, {path}, {first} and {last} are filled in")
	formatFlag(cmd, &format, formats)
	return cmd
}

// drawn is a graph with the template of its links, if there is one.
type drawn struct {
	*review.Graph
	links string
}

// where gives the lines of a node as they are now, or were where it is gone, with their link.
func (d drawn) where(n review.Node) string {
	at, commit := n.After, d.Head
	if at == nil {
		at, commit = n.Before, d.Base
	}
	if at == nil {
		return ""
	}
	text := markdown.Code(lines(*at))
	if d.links == "" {
		return text
	}
	segments := strings.Split(at.Path, "/")
	for i, segment := range segments {
		segments[i] = markdown.Segment(segment)
	}
	return "[" + text + "](" + strings.NewReplacer("{commit}", commit, "{path}", strings.Join(segments, "/"), "{first}", strconv.Itoa(at.First), "{last}", strconv.Itoa(at.Last)).Replace(d.links) + ")"
}

func (d drawn) markdown(out io.Writer) {
	doc := markdown.To(out)
	doc.Heading(2, "Change")
	of := map[review.How]int{}
	for _, n := range d.Nodes {
		of[n.How]++
	}
	var parts []string
	for _, how := range []review.How{review.Added, review.Removed, review.Redeclared, review.Rewritten, review.Moved} {
		if of[how] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", of[how], how))
		}
	}
	if len(parts) == 0 {
		parts = []string{"no member changed"}
	}
	doc.Text("%s. %s of other code can lead to that.", strings.Join(parts, ", "), counted(of[review.Unchanged], "member"))
	d.risks(doc)
	d.members(doc)
	var entries []string
	for _, n := range d.Nodes {
		for _, by := range n.Entries {
			entries = append(entries, fmt.Sprintf("%s as %s", markdown.Code(n.Name), ran(by.Way)))
		}
	}
	slices.Sort(entries)
	doc.List("What a framework runs of it", slices.Compact(entries))
	var users []string
	for _, n := range d.Nodes {
		if n.How == review.Unchanged {
			user := fmt.Sprintf("%s %s, depth %d, %s", markdown.Code(n.String()), d.where(n), n.Depth, n.Certainty)
			if n.Ran != nil {
				user += ", " + tested(*n.Ran)
			}
			users = append(users, user)
		}
	}
	doc.List("Code that leads to it", users)
	doc.List("Changed, and not known what that does", unknownItems(d.Unknown))
}

func tested(of review.Ran) string {
	if of.Unloaded {
		return "which no test loaded"
	}
	return fmt.Sprintf("of which %s ran %d of %s", counted(len(of.Tests), "test"), of.Covered, counted(of.Total, "line"))
}

func ran(way review.Way) string {
	if way.On == "" {
		return way.By
	}
	return way.By + " " + markdown.Code(way.On)
}

func (d drawn) risks(doc markdown.Document) {
	edges := func(title string, all []review.Edge) {
		var items []string
		for _, e := range all {
			at := e.After
			if len(at) == 0 {
				at = e.Before
			}
			on := make([]string, len(at))
			for i, line := range at {
				on[i] = strconv.Itoa(line)
			}
			word := "line"
			if len(at) != 1 {
				word = "lines"
			}
			items = append(items, fmt.Sprintf("%s uses %s, %s, on %s %s", markdown.Code(e.From.String()), markdown.Code(e.To.String()), e.Certainty, word, strings.Join(on, ", ")))
		}
		doc.List(title, items)
	}
	edges("Not changed, though what they use declares something else, has another name or is gone", d.Risks.Untouched)
	edges("Not changed, and lead here now", d.Risks.Lands)
	edges("Not changed, and lead here no more", d.Risks.Leaves)
	var items []string
	for _, by := range d.Risks.Broken {
		items = append(items, fmt.Sprintf("%s at %s runs %s", ran(by.Way), markdown.Code(by.Path+":"+strconv.Itoa(by.Line)), markdown.Code(by.Of)))
	}
	slices.Sort(items)
	doc.List("Run by a framework, and gone", slices.Compact(items))
	edges("Used by name only", d.Risks.ByName)
	doc.List("Not known what is used", openItems(d.Risks.Open))
	items = nil
	for _, code := range d.Risks.Untested {
		items = append(items, markdown.Code(code.String()))
	}
	doc.List("No test ran it before", items)
}

func (d drawn) members(doc markdown.Document) {
	columns := []string{"Member", "Change", "Lines", "Used by", "Of which certain", "Entries"}
	if d.Risks.Untested != nil {
		columns = append(columns, "Lines tested", "Tests")
	}
	var changed []review.Node
	for _, n := range d.Nodes {
		if n.Reach != nil {
			changed = append(changed, n)
		}
	}
	slices.SortStableFunc(changed, func(x, y review.Node) int { return x.Reach.Compare(*y.Reach) })
	var rows [][]string
	for _, n := range changed {
		row := []string{markdown.Code(n.String()), n.How.String(), d.where(n), strconv.Itoa(n.Reach.Users), strconv.Itoa(n.Reach.Certain), strconv.Itoa(n.Reach.Entries)}
		if d.Risks.Untested != nil {
			covered, tests := "", ""
			switch {
			case n.Ran == nil:
			case n.Ran.Unloaded:
				covered, tests = "never loaded", "0"
			default:
				covered, tests = fmt.Sprintf("%d of %d", n.Ran.Covered, n.Ran.Total), strconv.Itoa(len(n.Ran.Tests))
			}
			row = append(row, covered, tests)
		}
		rows = append(rows, row)
	}
	doc.Table("What changed, the most used first", columns, rows)
}
