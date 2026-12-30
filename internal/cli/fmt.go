package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/workspace"
)

const (
	fromStdin    = "-"
	phpExtension = ".php"
)

func (a *App) fmtCmd() *cobra.Command {
	var of chosen
	var tool, as string
	check := false
	tools := []string{style.Pint.String(), style.Mago.String()}
	cmd := &cobra.Command{
		Use:   "fmt [path]...",
		Short: "Format the code as Pint or mago does",
		Long: `Format the code of a project, or some of its files and directories, as the tool
does that it has a configuration for: pint.json or mago.toml. A project without
one is formatted as Pint does, by PER unless it requires Pint.

With - as the path the code comes from standard input and goes to standard output.`,
		Example: "  phpelt fmt\n  phpelt fmt --check src\n  phpelt fmt - --as src/Cart.php < src/Cart.php",
		Aliases: []string{"format"},
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, args []string) error {
			var by style.Formatter
			if err := by.UnmarshalText([]byte(tool)); err != nil {
				return err
			}
			piped := len(args) == 1 && args[0] == fromStdin
			if as != "" && !piped {
				return fmt.Errorf("--as is for code from standard input, given as %s", fromStdin)
			}
			var in scope
			if !piped {
				var err error
				if in, err = a.scope(args); err != nil {
					return err
				}
			}
			l, err := a.read(&of)
			if err != nil {
				return err
			}
			formatter, err := style.Load(l.Styled(), by)
			if err != nil {
				return err
			}
			if piped {
				return a.pipe(formatter, as, check)
			}
			return a.format(cmd.Context(), &l, formatter, in, check)
		},
	}
	of.project(cmd)
	cmd.Flags().StringVar(&tool, "tool", "", "format as this tool: "+strings.Join(tools, ", ")+" (default: that of the project)")
	cmd.Flags().StringVar(&as, "as", "", "the `path` that code from standard input is of")
	cmd.Flags().BoolVar(&check, "check", false, "tell which files are not formatted and change none")
	complete(cmd, "tool", tools)
	return cmd
}

func (a *App) format(ctx context.Context, l *workspace.Layout, by style.Tool, in scope, check bool) error {
	paths, err := by.Files(l.Styled())
	if err != nil {
		return err
	}
	paths = slices.DeleteFunc(paths, func(path string) bool { return !in.has(path) })
	if len(paths) == 0 {
		return errNoFiles(l.Root.Dir)
	}
	after := make([]*rewrite, len(paths))
	failed := make([]error, len(paths))
	err = each(ctx, len(paths), func(i int) {
		src, err := hostfs.ReadString(l.Root.Host.FS, paths[i])
		if err != nil {
			failed[i] = err
			return
		}
		next, err := by.Format(paths[i], src)
		if err != nil {
			failed[i] = err
		} else if next != src {
			after[i] = &rewrite{paths[i], next}
		}
	})
	if err != nil {
		return err
	}
	var changed []rewrite
	for _, r := range after {
		if r != nil {
			changed = append(changed, *r)
		}
	}
	return errors.Join(errors.Join(failed...), a.finish(changed, len(paths), check, "formatted", "not formatted"))
}

func (a *App) pipe(by style.Tool, as string, check bool) error {
	src, err := io.ReadAll(a.Stdin)
	if err != nil {
		return err
	}
	if as == "" {
		as = "stdin" + phpExtension
	}
	after, err := by.Format(a.absolute(as), string(src))
	if err != nil {
		return err
	}
	if !check {
		_, err = io.WriteString(a.Stdout, after)
		return err
	}
	if after != string(src) {
		return errFound
	}
	return nil
}
