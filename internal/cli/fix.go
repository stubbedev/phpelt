package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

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
			found, err := a.fixes(cmd.Context(), &of, in, rules, rulesOr(rules, names), check)
			if err != nil {
				return err
			}
			return a.finish(found.Changed, found.Files, check, "fixed", "with fixes")
		},
	}
	of.project(cmd)
	of.rules(cmd)
	cmd.Flags().StringArrayVarP(&rules, "rule", "r", nil, "fix the issues of this `rule` only; can be repeated")
	cmd.Flags().BoolVar(&check, "check", false, "tell which files have fixes and change none")
	complete(cmd, "rule", names)
	return cmd
}

func rulesOr(rules, all []string) []string {
	if len(rules) == 0 {
		return all
	}
	return rules
}

// withRules gives the files in which some rules found something, in the order of the findings. They outlast these.
func withRules(found []finding, rules []string) (paths []string) {
	of, seen := setOf(rules), map[string]bool{}
	for _, one := range found {
		if of[one.Code] && !seen[one.Path] {
			path := strings.Clone(one.Path)
			seen[path], paths = true, append(paths, path)
		}
	}
	return paths
}

// fixable are the files of a scope that have fixes, with them made, and how many files it has.
type fixable struct {
	Files   int       `json:"files"`
	Changed []rewrite `json:"changed"`
}

// fixes gives the files of a scope that have fixes. A check is kept for the next one, or for who then makes them.
func (a *App) fixes(ctx context.Context, c *chosen, in scope, rules, codes []string, check bool) (found fixable, err error) {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return found, err
	}
	question := []any{in, rules}
	if keeper != nil {
		known, err := keeper.Answer(a.Host, dir, c.options, question, &found)
		if err != nil {
			return found, err
		}
		if known {
			l, err := workspace.Read(a.Host, dir, c.options)
			a.unfollowed(&l)
			return found, err
		}
	}
	var may []string
	if err := a.analyzed(ctx, c, in, func(all *findings, dir string) error {
		var of []finding
		if of, found.Files = all.in(in); found.Files == 0 {
			return errNoFiles(dir)
		}
		may = withRules(of, codes)
		return nil
	}); err != nil || len(may) == 0 {
		return found, err
	}
	if keeper == nil {
		l, err := workspace.Read(a.Host, dir, c.options)
		if err != nil {
			return found, err
		}
		project, err := l.Open()
		if err != nil {
			return found, err
		}
		found.Changed, err = fixing{project, rules}.all(ctx, may)
		return found, err
	}
	project, err := keeper.Found(a.Host, dir, c.options)
	if err != nil {
		return found, err
	}
	if found.Changed, err = (fixing{project.Opened, rules}).all(ctx, may); err == nil && check {
		err = a.keeping(ctx, project.KeepAnswer(question, found))
	}
	return found, errors.Join(err, project.Close())
}

// fixing fixes the files of a project for some rules, or for all if it has none.
type fixing struct {
	*workspace.Opened
	rules []string
}

// offered are the edits that fix a version of a file. Before is what it was without any.
type offered struct {
	path, before, src string
	edits             ast.TextEdits
}

// all gives the files that have fixes, with them made. It looks for them in all files at once and makes them one file after
// the other. What it found in a file is looked for again where a fix of one before may have changed it. Then it does the
// same for what the fixes uncover.
func (f fixing) all(ctx context.Context, paths []string) (changed []rewrite, err error) {
	all := make([]*offered, len(paths))
	for i, path := range paths {
		all[i] = &offered{path: path}
	}
	if err := f.look(ctx, all); err != nil {
		return nil, err
	}
	for _, one := range all {
		one.before = one.src
	}
	left := all
	for range fixRounds {
		if left, err = f.fix(ctx, left); err != nil {
			return nil, err
		}
		if len(left) == 0 {
			break
		}
		if err := f.look(ctx, left); err != nil {
			return nil, err
		}
	}
	for _, one := range all {
		if one.src != one.before {
			changed = append(changed, rewrite{one.path, one.src})
		}
	}
	return changed, nil
}

// look finds the edits of some files as the project has them.
func (f fixing) look(ctx context.Context, files []*offered) error {
	failed := make([]error, len(files))
	err := each(ctx, len(files), func(i int) { failed[i] = f.offer(files[i]) })
	return errors.Join(append(failed, err)...)
}

// fix gives the project some files with their edits made, and returns those that had any.
func (f fixing) fix(ctx context.Context, files []*offered) (fixed []*offered, err error) {
	others := map[string]bool{}
	for _, one := range files {
		if len(one.edits) > 0 && others[one.path] {
			if err := f.offer(one); err != nil {
				return nil, err
			}
		}
		if len(one.edits) == 0 {
			continue
		}
		after, err := one.edits.Apply(one.src)
		if err != nil {
			return nil, fmt.Errorf("fixing %s: %w", one.path, err)
		}
		change, err := f.Set(one.path, after)
		if err != nil {
			return nil, err
		}
		for _, other := range change.Files {
			others[other] = true
		}
		one.src, fixed = after, append(fixed, one)
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	return fixed, nil
}

func (f fixing) offer(one *offered) error {
	seen, err := f.Inspect(one.path)
	if err != nil {
		return err
	}
	one.src = seen.Src
	one.edits = fixes.All(f.Session, one.path, seen, func(issue analyzer.Issue) bool {
		return (len(f.rules) == 0 || slices.Contains(f.rules, issue.Code.String())) && len(f.Issues(one.path, []analyzer.Issue{issue})) > 0
	})
	return nil
}

// rewrite is a file with its new text.
type rewrite struct {
	Path string `json:"path"`
	Src  string `json:"src"`
}

// finish writes the files that changed and tells of them, or only tells of them for a check.
func (a *App) finish(changed []rewrite, of int, check bool, done, could string) error {
	for _, r := range changed {
		if !check {
			err := files.Write(r.Path, func(out io.Writer) error {
				_, err := io.WriteString(out, r.Src)
				return err
			})
			if err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(a.Stdout, a.shown(r.Path)); err != nil {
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
