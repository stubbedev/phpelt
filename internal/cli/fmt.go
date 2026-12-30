package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/style"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	fromStdin    = "-"
	phpExtension = ".php"
	nodeModules  = "node_modules"
	hidden       = "."
)

func (a *App) fmtCmd() *cobra.Command {
	var of chosen
	var tool, as string
	check := false
	tools := []string{string(style.Pint), string(style.Mago)}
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
			if err := style.Formatter(tool).Check(); err != nil {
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
			by, err := style.Load(&l, style.Formatter(tool))
			if err != nil {
				return err
			}
			if piped {
				return a.pipe(by, as, check)
			}
			return a.format(cmd.Context(), &l, by, in, check)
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
	paths, err := formattable(l, by, in)
	if err != nil {
		return err
	}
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

// formattable gives the files of the project itself that the tool formats.
func formattable(l *workspace.Layout, by style.Tool, in scope) (paths []string, err error) {
	dir := l.Root.Dir
	err = hostfs.Walk(l.Root.Host.FS, dir, func(path string, isDir bool) bool {
		file, inside := hostfs.Within(dir, path)
		base := filepath.Base(path)
		switch {
		case !inside:
			return true
		case isDir:
			return !strings.HasPrefix(base, hidden) && base != nodeModules && l.Ours(filepath.Join(path, phpExtension))
		case strings.HasSuffix(base, phpExtension) && in.has(path) && l.Ours(path) && by.Has(filepath.ToSlash(file)):
			paths = append(paths, strings.Clone(path))
		}
		return true
	})
	return paths, err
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
