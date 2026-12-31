package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/fixes"

	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/workspace"
)

// fixRounds bounds how often a file is fixed again for what its fixes uncover.
const fixRounds = 20

func (a *App) fixCmd() *cobra.Command {
	var of chosen
	var rules []string
	check := false
	names := make([]string, 0, len(fixes.Codes()))
	for _, code := range fixes.Codes() {
		names = append(names, code.String())
	}
	slices.Sort(names)
	cmd := &cobra.Command{
		Use:   "fix [path]...",
		Short: "Fix what has one safe fix",
		Long: `Fix the issues that analyze reports and that have one safe fix, in the whole
project or in some of its files and directories.`,
		Example: "  phpelt fix\n  phpelt fix src --rule useless-cast --rule unused-label\n  phpelt fix --check",
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, rule := range rules {
				if !slices.Contains(names, rule) {
					return fmt.Errorf("no rule %q has fixes", rule)
				}
			}
			in, err := a.scope(args)
			if err != nil {
				return err
			}
			project, err := a.open(&of)
			if err != nil {
				return err
			}
			paths := wanted(project, in)
			if len(paths) == 0 {
				return errNoFiles(project.Root.Dir)
			}
			changed, err := fixing{project, rules}.all(cmd.Context(), paths)
			if err != nil {
				return err
			}
			return a.finish(changed, len(paths), check, "fixed", "with fixes")
		},
	}
	of.project(cmd)
	of.rules(cmd)
	cmd.Flags().StringArrayVarP(&rules, "rule", "r", nil, "fix the issues of this `rule` only; can be repeated")
	cmd.Flags().BoolVar(&check, "check", false, "tell which files have fixes and change none")
	complete(cmd, "rule", names)
	return cmd
}

// fixing fixes the files of a project for some rules, or for all if it has none.
type fixing struct {
	*workspace.Opened
	rules []string
}

// all gives the files that have fixes, with them made. It looks for them in all files at once and
// makes them one file after the other, as each may change what is found in the next.
func (f fixing) all(ctx context.Context, paths []string) (changed []rewrite, err error) {
	has := make([]bool, len(paths))
	failed := make([]error, len(paths))
	err = each(ctx, len(paths), func(i int) {
		_, edits, err := f.edits(paths[i])
		has[i], failed[i] = len(edits) > 0, err
	})
	if err = errors.Join(append(failed, err)...); err != nil {
		return nil, err
	}
	for i, path := range paths {
		if !has[i] {
			continue
		}
		before, err := f.Source(path)
		if err != nil {
			return nil, err
		}
		after, err := f.fixed(ctx, path)
		if err != nil {
			return nil, err
		}
		if after != before {
			changed = append(changed, rewrite{path, after})
		}
	}
	return changed, nil
}

func (f fixing) edits(path string) (src string, edits ast.TextEdits, err error) {
	seen, err := f.Inspect(path)
	if err != nil {
		return "", nil, err
	}
	return seen.Src, fixes.All(f.Session, path, seen, func(issue analyzer.Issue) bool {
		return (len(f.rules) == 0 || slices.Contains(f.rules, issue.Code.String())) && len(f.Issues(path, []analyzer.Issue{issue})) > 0
	}), nil
}

// fixed gives a file with its fixes and those that they uncover, which the project then has.
func (f fixing) fixed(ctx context.Context, path string) (string, error) {
	for range fixRounds {
		src, edits, err := f.edits(path)
		if err != nil || len(edits) == 0 {
			return src, err
		}
		after, err := edits.Apply(src)
		if err != nil {
			return "", fmt.Errorf("fixing %s: %w", path, err)
		}
		if _, err := f.Set(path, after); err != nil {
			return "", err
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}
	}
	return f.Source(path)
}

// rewrite is a file with its new text.
type rewrite struct{ path, src string }

// finish writes the files that changed and tells of them, or only tells of them for a check.
func (a *App) finish(changed []rewrite, of int, check bool, done, could string) error {
	for _, r := range changed {
		if !check {
			err := files.Write(r.path, func(out io.Writer) error {
				_, err := io.WriteString(out, r.src)
				return err
			})
			if err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(a.Stdout, a.shown(r.path)); err != nil {
			return err
		}
	}
	word, color := done, ui.Green
	if check {
		word = could
		if len(changed) > 0 {
			color = ui.Red
		}
	}
	fmt.Fprintf(a.Stderr, "%s %s\n", a.err.Paint(fmt.Sprintf("%d of %s", len(changed), counted(of, "file")), color), word)
	if check && len(changed) > 0 {
		return errFound
	}
	return nil
}
