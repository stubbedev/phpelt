package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/internal/ui"
)

// Reference gives the page of the documentation that has the help of every command.
func Reference() string {
	var page strings.Builder
	page.WriteString("# All commands\n\nThis page is the help of the commands, as `--help` writes it. The tests write it: `just reference`.\n")
	var write func(c *cobra.Command)
	write = func(c *cobra.Command) {
		c.InitDefaultHelpFlag()
		page.WriteString("\n## " + c.CommandPath() + "\n\n```text\n" + strings.TrimSpace(help(ui.Style{}, c)) + "\n```\n")
		for _, sub := range c.Commands() {
			write(sub)
		}
	}
	write(New(Machine{}).root())
	return page.String()
}
