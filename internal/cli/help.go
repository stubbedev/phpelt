package cli

import (
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/internal/ui"
)

const (
	boolFlagValues = "[=true|false]"
	flagColumnGap  = 3
)

var (
	helpHeading = regexp.MustCompile(`^[A-Z][A-Za-z ]*:$`)
	flagSpecEnd = regexp.MustCompile(`\S {2,}`)
)

func helpCommands(c *cobra.Command) []*cobra.Command {
	var out []*cobra.Command
	for _, sub := range c.Commands() {
		if sub.IsAvailableCommand() || sub.Name() == "help" {
			out = append(out, sub)
		}
	}
	return out
}

func (a *App) installHelp(root *cobra.Command) {
	root.SetHelpFunc(func(c *cobra.Command, _ []string) {
		if _, err := io.WriteString(c.OutOrStdout(), help(a.out, c)); err != nil {
			a.fail(err)
		}
	})
	root.SetUsageFunc(func(c *cobra.Command) error {
		_, err := io.WriteString(c.OutOrStderr(), usage(a.err, c))
		return err
	})
}

func help(st ui.Style, c *cobra.Command) string {
	var w strings.Builder
	text := c.Long
	if text == "" {
		text = c.Short
	}
	for line := range strings.SplitSeq(text, "\n") {
		if helpHeading.MatchString(line) {
			line = heading(st, line)
		}
		w.WriteString(line + "\n")
	}
	w.WriteString("\n")
	w.WriteString(usage(st, c))
	return w.String()
}

func heading(st ui.Style, s string) string { return st.Paint(s, ui.Bold, ui.Yellow) }

func usage(st ui.Style, c *cobra.Command) string {
	var w strings.Builder
	w.WriteString(heading(st, "Usage:"))
	if c.Runnable() {
		w.WriteString("\n  " + c.UseLine())
	}
	if c.HasAvailableSubCommands() {
		w.WriteString("\n  " + c.CommandPath() + " [command]")
	}
	if len(c.Aliases) > 0 {
		w.WriteString("\n\n" + heading(st, "Aliases:") + "\n  " + c.NameAndAliases())
	}
	if c.HasExample() {
		w.WriteString("\n\n" + heading(st, "Examples:") + "\n" + c.Example)
	}
	if c.HasAvailableSubCommands() {
		commandSections(&w, st, c)
	}
	if c.HasAvailableLocalFlags() {
		w.WriteString("\n\n" + heading(st, "Flags:") + "\n" + flagUsages(st, c.LocalFlags().FlagUsages()))
	}
	if c.HasAvailableInheritedFlags() {
		w.WriteString("\n\n" + heading(st, "Global Flags:") + "\n" + flagUsages(st, c.InheritedFlags().FlagUsages()))
	}
	if c.HasAvailableSubCommands() {
		hint := fmt.Sprintf("%q", c.CommandPath()+" [command] --help")
		w.WriteString("\n\nUse " + st.Paint(hint, ui.Cyan) + " for more information about a command.")
	}
	w.WriteString("\n")
	return w.String()
}

func commandSections(w *strings.Builder, st ui.Style, c *cobra.Command) {
	commands := helpCommands(c)
	section := func(title string, member func(*cobra.Command) bool) {
		var lines []string
		for _, sub := range commands {
			if member(sub) {
				name := st.Paint(sub.Name()+strings.Repeat(" ", max(sub.NamePadding()-len(sub.Name()), 0)), ui.Bold, ui.Green)
				lines = append(lines, "  "+name+" "+sub.Short)
			}
		}
		if len(lines) > 0 {
			w.WriteString("\n\n" + heading(st, title) + "\n" + strings.Join(lines, "\n"))
		}
	}
	if len(c.Groups()) == 0 {
		section("Available Commands:", func(*cobra.Command) bool { return true })
		return
	}
	for _, g := range c.Groups() {
		section(g.Title, func(sub *cobra.Command) bool { return sub.GroupID == g.ID })
	}
	section("Additional Commands:", func(sub *cobra.Command) bool { return sub.GroupID == "" })
}

func flagUsages(st ui.Style, usages string) string {
	type row struct{ spec, desc string }
	var rows []row
	width := 0
	for line := range strings.SplitSeq(strings.TrimRight(usages, " \t\n"), "\n") {
		trimmed := strings.TrimLeft(line, " ")
		if !strings.HasPrefix(trimmed, "-") {
			rows = append(rows, row{desc: strings.TrimSpace(line)})
			continue
		}
		spec, desc := line, ""
		if loc := flagSpecEnd.FindStringIndex(line); loc != nil {
			spec, desc = line[:loc[0]+1], strings.TrimLeft(line[loc[0]+1:], " ")
		}
		spec = strings.Replace(spec, boolFlagValues, "", 1)
		width = max(width, len(spec))
		rows = append(rows, row{spec: spec, desc: desc})
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		if r.spec == "" {
			lines[i] = strings.Repeat(" ", width+flagColumnGap) + r.desc
			continue
		}
		indent := len(r.spec) - len(strings.TrimLeft(r.spec, " "))
		lines[i] = strings.TrimRight(r.spec[:indent]+st.Paint(r.spec[indent:], ui.Bold, ui.Red)+strings.Repeat(" ", width-len(r.spec)+flagColumnGap)+r.desc, " ")
	}
	return strings.Join(lines, "\n")
}
