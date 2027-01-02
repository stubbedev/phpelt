package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/format/style"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/internal/parallel"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	fromStdin    = "-"
	phpExtension = ".php"
)

func (a *App) formatCmd() *cobra.Command {
	var of chosen
	var tool, as string
	check := false
	tools := []string{style.Pint.String(), style.Mago.String()}
	cmd := &cobra.Command{
		Use:   "format [path]...",
		Short: "Format the code as Pint or mago does",
		Long: `Format the code of a project, or some of its files and directories, as the tool
does that it has a configuration for: pint.json or mago.toml. A project without
one is formatted as Pint does, by PER unless it requires Pint.

With - as the path the code comes from standard input and goes to standard output.`,
		Example: "  phpelt format\n  phpelt format --check src\n  phpelt format - --as src/Cart.php < src/Cart.php",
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
			if !piped {
				return a.format(cmd.Context(), &of, by, in, check)
			}
			l, err := a.read(&of)
			if err != nil {
				return err
			}
			formatter, err := style.Load(l.Styled(), by)
			if err != nil {
				return err
			}
			return a.pipe(formatter, as, check)
		},
	}
	of.project(cmd)
	cmd.Flags().StringVar(&tool, "tool", "", "format as this tool: "+strings.Join(tools, ", ")+" (default: that of the project)")
	cmd.Flags().StringVar(&as, "as", "", "the `path` that code from standard input is of")
	cmd.Flags().BoolVar(&check, "check", false, "tell which files are not formatted and change none")
	complete(cmd, "tool", tools)
	return cmd
}

// unformatted are the files of a scope, and those of them that are not as the formatter writes them.
type unformatted struct {
	Files []string `json:"files"`
	Wrong []string `json:"wrong"`
}

// formatting is what came of the files of a scope: those that are to be written otherwise, and what kept some from being
// formatted.
type formatting struct {
	changed []rewrite
	files   []string
	failed  error
}

// format formats the files of a scope. What a check finds is kept, and only what changed since is looked at again.
func (a *App) format(ctx context.Context, c *chosen, by style.Formatter, in scope, check bool) error {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return err
	}
	f := formatter{App: a, dir: dir, options: c.options, by: by, in: in}
	if keeper == nil {
		now, err := f.all(ctx, a.Host)
		if err != nil {
			return err
		}
		return a.formatted(now, check)
	}
	var were unformatted
	kept, err := keeper.Formatted(a.Host, dir, c.options, []any{by, in}, &were)
	if err != nil {
		return err
	}
	now, err := f.since(ctx, kept, were, check)
	if err != nil {
		return errors.Join(err, kept.Close())
	}
	if check && now.failed == nil {
		wrong := make([]string, len(now.changed))
		for i, one := range now.changed {
			wrong[i] = one.Path
		}
		err = a.keeping(ctx, kept.Keep(unformatted{now.files, wrong}))
	}
	return errors.Join(err, kept.Close(), a.formatted(now, check))
}

func (a *App) formatted(now formatting, check bool) error {
	return errors.Join(now.failed, a.finish(now.changed, len(now.files), check, "formatted", "not formatted"))
}

// formatter formats the files of a scope in a project.
type formatter struct {
	*App
	dir     string
	options workspace.Options
	by      style.Formatter
	in      scope
}

// since formats a scope that was looked at before. Where only files among those changed, it reads these and, unless it is
// for a check, which needs not what they become, the ones that were wrong.
func (f formatter) since(ctx context.Context, kept *workspace.Formatted, were unformatted, check bool) (formatting, error) {
	others, known := kept.Changed()
	all := setOf(were.Files)
	if !known || slices.ContainsFunc(others, func(path string) bool { return !all[path] }) {
		return f.all(ctx, kept.Host())
	}
	wrong, again := setOf(were.Wrong), setOf(others)
	if !check {
		maps.Copy(again, wrong)
	}
	now := formatting{files: were.Files}
	byPath := map[string]rewrite{}
	if len(again) > 0 {
		l, tool, err := f.load(kept.Host())
		if err != nil {
			return now, err
		}
		changed, failed, err := rewritten(ctx, &l, tool, slices.Sorted(maps.Keys(again)))
		if err != nil {
			return now, err
		}
		now.failed = failed
		for _, one := range changed {
			byPath[one.Path] = one
		}
	}
	for _, path := range were.Files {
		if one, is := byPath[path]; is {
			now.changed = append(now.changed, one)
		} else if wrong[path] && !again[path] {
			now.changed = append(now.changed, rewrite{Path: path})
		}
	}
	return now, nil
}

func (f formatter) load(host composer.Host) (workspace.Layout, style.Tool, error) {
	l, err := workspace.Read(host, f.dir, f.options)
	if err != nil {
		return l, style.Tool{}, err
	}
	tool, err := style.Load(l.Styled(), f.by)
	return l, tool, err
}

// all formats all files of the scope.
func (f formatter) all(ctx context.Context, host composer.Host) (now formatting, err error) {
	l, tool, err := f.load(host)
	if err != nil {
		return now, err
	}
	paths, err := tool.Files(l.Styled())
	if err != nil {
		return now, err
	}
	now.files = slices.DeleteFunc(paths, func(path string) bool { return !f.in.has(path) })
	if len(now.files) == 0 {
		return now, errNoFiles(l.Root.Dir)
	}
	now.changed, now.failed, err = rewritten(ctx, &l, tool, now.files)
	return now, err
}

// rewritten gives those of some files that the tool writes otherwise, and why some could not be formatted.
func rewritten(ctx context.Context, l *workspace.Layout, tool style.Tool, paths []string) (changed []rewrite, failed, err error) {
	after := make([]*rewrite, len(paths))
	failures := make([]error, len(paths))
	err = parallel.Each(ctx, len(paths), func(i int) {
		src, err := hostfs.ReadString(l.Root.Host.FS, paths[i])
		if err != nil {
			failures[i] = err
			return
		}
		next, err := tool.Format(paths[i], src)
		if err != nil {
			failures[i] = err
		} else if next != src {
			after[i] = &rewrite{paths[i], next}
		}
	})
	if err != nil {
		return nil, nil, err
	}
	for _, r := range after {
		if r != nil {
			changed = append(changed, *r)
		}
	}
	return changed, errors.Join(failures...), nil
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
