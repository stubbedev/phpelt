package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/markdown"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/review"
	"github.com/stubbedev/phpelt/workspace"
)

// formatFiles lists the lines of each piece of code, as other commands take them.
const formatFiles = "files"

func (a *App) usesCmd() *cobra.Command {
	var of chosen
	var changed changed
	var paths []string
	depth, format := uint(1), ""
	formats := []string{formatText, formatJSON, formatMarkdown, formatFiles}
	cmd := &cobra.Command{
		Use:   "uses [member | file[:line]]...",
		Short: "Find what uses some code, or what changed",
		Long: `Find what uses members of a project: a Class::method, Class::$property,
Class::CONSTANT, class, function or constant by its full name, all code of a file, or
the code at file:line. Without one, find what uses the members that changed.

A use may be written, implied by PHP, or made by a framework, as a route that runs its
action. It is certain where the types show it, possible where one of several may run,
and by name where only the name is the same. What uses code by its name only is not
followed further. Uses of which it is not known what they are of are listed apart,
with the reason.

` + changedText,
		Example: "  phpelt uses 'App\\Cart::total'\n  phpelt uses src/Cart.php:42 --depth 0\n  phpelt uses --base main --format markdown\n  git diff -U0 | phpelt uses --diff -",
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := known(format, formats); err != nil {
				return err
			}
			if len(args) > 0 && changed.given() {
				return fmt.Errorf("a change and members are not looked for together: leave out %s", strings.Join(args, " "))
			}
			show := func(found *review.Uses, dir string) error {
				has, err := a.inProject(dir, paths)
				if err != nil {
					return err
				}
				found.Within(has)
				return files.Buffered(a.Stdout, func(out io.Writer) error {
					switch format {
					case formatJSON:
						return asJSON(out, found)
					case formatMarkdown:
						usesMarkdown(out, found)
					case formatFiles:
						usesFiles(out, found)
					default:
						a.usesText(out, found)
					}
					return nil
				})
			}
			if len(args) > 0 {
				return a.usesOf(cmd.Context(), &of, args, int(depth), show)
			}
			found, dir, err := a.usesOfChange(cmd.Context(), &of, &changed, int(depth))
			if err != nil {
				return err
			}
			return show(found, dir)
		},
	}
	of.project(cmd)
	changed.flags(cmd)
	cmd.Flags().UintVar(&depth, flagDepth, depth, "how many uses to follow one after the other, or 0 for any `number`")
	cmd.Flags().StringArrayVar(&paths, flagPath, nil, "list only uses in this `file` or directory, which may be given again")
	formatFlag(cmd, &format, formats)
	return cmd
}

// usesOf shows what uses members while their project is open, as what is found refers to it.
func (a *App) usesOf(ctx context.Context, of *chosen, names []string, depth int, show func(found *review.Uses, dir string) error) error {
	return a.known(ctx, of, func(project *workspace.Known) error {
		codes, err := review.Find(project, a.Dir, names)
		if err != nil {
			return err
		}
		asked, err := review.Named(project, codes)
		if err != nil {
			return err
		}
		found, err := review.Of(ctx, project, asked, depth)
		if err != nil {
			return err
		}
		return show(found, project.Root.Dir)
	})
}

func (a *App) usesOfChange(ctx context.Context, of *chosen, changed *changed, depth int) (*review.Uses, string, error) {
	s, err := a.sides(ctx, of, changed)
	if err != nil {
		return nil, "", err
	}
	found, err := review.OfChange(ctx, s.Before, s.After, s.Change, depth)
	return found, s.dir, err
}

func lines(at review.Lines) string {
	return fmt.Sprintf("%s:%d-%d", at.Path, at.First, at.Last)
}

func (a *App) usesText(out io.Writer, found *review.Uses) {
	a.asked(out, found.Asked)
	a.users(out, "used by", found.Users)
	a.users(out, "gone, and used before by", found.Former)
	if len(found.Outside) > 0 {
		a.heading(out, "run without the code of the project")
	}
	for _, by := range found.Outside {
		fmt.Fprintf(out, "  %s: %s\n", a.out.Paint(by.Path+":"+strconv.Itoa(by.Line), ui.Bold), a.way(by.Way))
	}
	if len(found.Open) > 0 {
		a.heading(out, "may be used by, as it is not known what is used there")
	}
	for _, open := range found.Open {
		fmt.Fprintf(out, "  %s %s may use %s: %s\n", a.out.Paint(open.Path+":"+strconv.Itoa(open.Line), ui.Bold), open.In, open.Of, open.Why)
	}
	a.unknown(out, found.Unknown)
	fmt.Fprintf(out, "%s used by %s, and %s not known, in %s\n", counted(len(found.Asked), "member"), counted(len(found.Users), "other"),
		counted(len(found.Open), "use"), counted(found.Files, "file"))
}

func (a *App) users(out io.Writer, title string, users []review.User) {
	if len(users) > 0 {
		a.heading(out, title)
	}
	for _, user := range users {
		fmt.Fprintf(out, "  %s %s %s\n", a.out.Paint(lines(user.Lines), ui.Bold), user.Code, a.out.Paint(userNote(user), ui.Gray))
		for _, way := range user.Uses {
			fmt.Fprintf(out, "    line %d: %s\n", way.Line, a.way(way))
		}
	}
}

func userNote(user review.User) string {
	note := "depth " + strconv.Itoa(user.Depth) + ", " + user.Certainty
	if user.Further {
		note += ", not followed"
	}
	return "[" + note + "]"
}

func (a *App) way(way review.Way) string {
	text := way.Of + ", " + way.By
	if way.On != "" {
		text += " " + way.On
	}
	return text + ", " + way.Certainty + others(way)
}

func others(way review.Way) string {
	if way.More == 0 {
		return ""
	}
	return ", or any of " + counted(way.More, "other")
}

func (a *App) asked(out io.Writer, asked []review.Asked) {
	if len(asked) > 0 {
		a.heading(out, "uses of")
	}
	for _, of := range asked {
		note := ""
		if of.How != review.Unchanged {
			note = " " + a.out.Paint("["+of.How.String()+"]", ui.Gray)
		}
		fmt.Fprintf(out, "  %s %s%s\n", a.out.Paint(lines(of.Lines), ui.Bold), of.Code, note)
		for _, by := range of.Takes {
			fmt.Fprintf(out, "    %s it: %s\n", by.How, by.Code)
		}
	}
}

func (a *App) unknown(out io.Writer, files []review.Unknown) {
	if len(files) > 0 {
		a.heading(out, "changed, and not known what that does")
	}
	for _, file := range files {
		fmt.Fprintf(out, "  %s: %s\n", a.out.Paint(file.Path, ui.Bold), file.Why)
	}
}

func usesFiles(out io.Writer, found *review.Uses) {
	for _, user := range found.Users {
		fmt.Fprintf(out, "%s\n", lines(user.Lines))
	}
}

func usesMarkdown(out io.Writer, found *review.Uses) {
	doc := markdown.To(out)
	doc.Heading(2, "Uses")
	doc.Text("%s used by %s, and %s not known.", counted(len(found.Asked), "member"), counted(len(found.Users), "other"), counted(len(found.Open), "use"))
	var rows [][]string
	for _, of := range found.Asked {
		rows = append(rows, []string{markdown.Code(of.String()), of.How.String(), markdown.Code(lines(of.Lines))})
	}
	doc.Table("Used", []string{"Member", "Change", "Lines"}, rows)
	columns := []string{"Member", "Lines", "Depth", "Certainty", "Uses"}
	doc.Table("Used by", columns, userRows(found.Users))
	doc.Table("Gone, and used before by", columns, userRows(found.Former))
	var items []string
	for _, by := range found.Outside {
		items = append(items, fmt.Sprintf("%s: %s, %s", markdown.Code(by.Path+":"+strconv.Itoa(by.Line)), markdown.Code(by.Of), strings.TrimSpace(by.By+" "+by.On)+others(by.Way)))
	}
	doc.List("Run without the code of the project", items)
	doc.List("Not known what is used", openItems(found.Open))
	doc.List("Changed, and not known what that does", unknownItems(found.Unknown))
}

func userRows(users []review.User) (rows [][]string) {
	for _, user := range users {
		var uses []string
		for _, way := range user.Uses {
			uses = append(uses, fmt.Sprintf("line %d: %s, %s", way.Line, markdown.Code(way.Of), strings.TrimSpace(way.By+" "+way.On)+others(way)))
		}
		rows = append(rows, []string{markdown.Code(user.String()), markdown.Code(lines(user.Lines)), strconv.Itoa(user.Depth), user.Certainty, strings.Join(uses, "<br>")})
	}
	return rows
}

func openItems(all []review.Open) (items []string) {
	for _, open := range all {
		items = append(items, fmt.Sprintf("%s in %s may use %s: %s", markdown.Code(open.Path+":"+strconv.Itoa(open.Line)), markdown.Code(open.In.String()), markdown.Code(open.Of.String()), open.Why))
	}
	return items
}

func unknownItems(files []review.Unknown) (items []string) {
	for _, file := range files {
		items = append(items, markdown.Code(file.Path)+": "+file.Why)
	}
	return items
}
