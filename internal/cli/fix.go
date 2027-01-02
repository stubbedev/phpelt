package cli

import (
	"cmp"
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
	"github.com/stubbedev/phpkit/refactor"

	"github.com/stubbedev/phpelt/internal/files"
	"github.com/stubbedev/phpelt/internal/parallel"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/workspace"
)

// fixRounds bounds how often a file is fixed again for what its fixes uncover.
const fixRounds = 20

const (
	flagRule     = "rule"
	flagSimplify = "simplify"
)

// repairs are what fix changes: the issues of some rules, or of all if it has none, and the code
// that some refactorings make simpler.
type repairs struct {
	codes    []string
	simplify refactor.RuleSet
	// listed tells that somebody wants to see each of them.
	listed bool
}

// repairable gives the rules that have fixes and those that make code simpler, by their names.
func repairable() (codes, simpler []string) {
	for _, code := range fixes.Codes() {
		codes = append(codes, code.String())
	}
	slices.Sort(codes)
	return codes, ruleNames(refactor.Simplify.Rules())
}

func ruleNames(of refactor.RuleSet) (names []string) {
	for _, rule := range refactor.Rules() {
		if of.Has(rule) {
			names = append(names, rule.String())
		}
	}
	slices.Sort(names)
	return names
}

// repairsOf takes the rules that somebody names, or all that have fixes, and the simplifications if they are asked for.
func repairsOf(named []string, simplify, listed bool) (repairs, error) {
	codes, simpler := repairable()
	r := repairs{codes: codes, listed: listed}
	if simplify {
		r.simplify = refactor.Simplify.Rules()
	}
	if len(named) == 0 {
		return r, nil
	}
	r.codes, r.simplify = nil, 0
	for _, name := range named {
		rule, is := refactor.RuleOf(name)
		switch {
		case slices.Contains(codes, name):
			r.codes = append(r.codes, name)
		case is && slices.Contains(simpler, name):
			r.simplify = r.simplify.With(rule)
		default:
			return r, fmt.Errorf("no rule %q has fixes", name)
		}
	}
	return r, nil
}

// question is what an answer is kept for.
func (r repairs) question(in scope) any {
	return []any{in, r.codes, ruleNames(r.simplify), r.listed}
}

func (a *App) fixCmd() *cobra.Command {
	var of chosen
	var rules []string
	var format string
	check, simplify := false, false
	codes, simpler := repairable()
	cmd := &cobra.Command{
		Use:   "fix [path]...",
		Short: "Fix what has one safe fix",
		Long: `Fix the issues that analyze reports and that have one safe fix, in the whole
project or in some of its files and directories.

With --simplify also write code simpler that is right as it is, where that does
not change what it does. These are suggestions: analyze does not report them.
Their rules are ` + strings.Join(simpler, ", ") + `.`,
		Example: "  phpelt fix\n  phpelt fix src --rule useless-cast --rule unused-label\n  phpelt fix --check\n  phpelt fix --simplify\n  phpelt fix --simplify --check --format text",
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := known(format, fixFormats); err != nil {
				return err
			}
			if format != formatFiles && !check {
				return errors.New("--format is for --check")
			}
			wanted, err := repairsOf(rules, simplify, format != formatFiles)
			if err != nil {
				return err
			}
			in, err := a.scope(args)
			if err != nil {
				return err
			}
			found, err := a.fixes(cmd.Context(), &of, in, wanted)
			if err != nil {
				return err
			}
			if wanted.listed {
				return a.suggest(found, format)
			}
			changed, err := a.fixed(cmd.Context(), &of, wanted, found.Offered, check)
			if err != nil {
				return err
			}
			return a.finish(changed, found.Files, check, "fixed", "with fixes")
		},
	}
	of.project(cmd)
	of.rules(cmd)
	cmd.Flags().StringArrayVarP(&rules, flagRule, "r", nil, "fix the issues of this `rule` only, or simplify by it only; can be repeated")
	cmd.Flags().BoolVar(&simplify, flagSimplify, false, "write code simpler as well that is right as it is")
	cmd.Flags().BoolVar(&check, "check", false, "tell which files have fixes and change none")
	formatFlag(cmd, &format, fixFormats)
	complete(cmd, flagRule, slices.Concat(codes, simpler))
	return cmd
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

// fixable are the files of a scope that have fixes, and how many files it has.
type fixable struct {
	Files   int     `json:"files"`
	Offered []offer `json:"offered"`
}

// offer are the edits that fix a file as it is on disk.
type offer struct {
	Path  string        `json:"path"`
	Edits ast.TextEdits `json:"edits"`
	// Each are the fixes and simplifications by themselves, if somebody wants to see them.
	Each []suggestion `json:"each,omitempty"`
}

// fixes gives the files of a scope that have fixes, which are kept for who asks the same next.
func (a *App) fixes(ctx context.Context, c *chosen, in scope, wanted repairs) (found fixable, err error) {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return found, err
	}
	question := wanted.question(in)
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
	var project *workspace.Reading
	offers := func() (err error) {
		found.Offered, err = a.offers(ctx, project, wanted, may, question)
		return err
	}
	if err := a.analyzed(ctx, c, in, func(all *findings, read *workspace.Reading) error {
		var of []finding
		if of, found.Files = all.in(in); found.Files == 0 {
			return a.noFiles(c)
		}
		may, project = wanted.files(of, all, in), read
		if read == nil {
			return nil
		}
		return offers()
	}); err != nil {
		return found, err
	}
	if project != nil {
		return found, a.keeping(ctx, project.KeepAnswer(question, found))
	}
	if project, err = keeper.Found(a.Host, dir, c.options); err != nil {
		return found, err
	}
	a.after = append(a.after, project.Close)
	if err = offers(); err == nil {
		err = a.keeping(ctx, project.KeepAnswer(question, found))
	}
	return found, err
}

// files gives those of a scope that may have something to change: where its rules found something, or all to simplify.
func (r repairs) files(found []finding, all *findings, in scope) []string {
	if r.simplify == 0 {
		return withRules(found, r.codes)
	}
	var paths []string
	for _, path := range all.Files {
		if in.has(path) {
			paths = append(paths, strings.Clone(path))
		}
	}
	return paths
}

// offers looks for the fixes of some files, but where it is known from before what it would find: a fix rests on what is
// found in its file and on the declarations of the project. A simplification rests on the code that its file runs as well.
func (a *App) offers(ctx context.Context, project *workspace.Reading, wanted repairs, may []string, question any) ([]offer, error) {
	var were fixable
	change, goesOn := project.Changed()
	known := false
	if goesOn && !change.Declares && wanted.simplify == 0 {
		var err error
		if known, err = project.Answered(question, &were); err != nil {
			return nil, err
		}
	}
	found := make(map[string]offer, len(were.Offered))
	look := may
	if known {
		again := setOf(change.Files)
		look = slices.DeleteFunc(slices.Clone(may), func(path string) bool { return !again[path] })
		for _, one := range were.Offered {
			if !again[one.Path] {
				found[one.Path] = one
			}
		}
	}
	looked := offersOf(look)
	if err := (fixing{project.Opened, wanted}).look(ctx, looked); err != nil {
		return nil, err
	}
	for _, one := range looked {
		found[one.path] = offer{one.path, one.edits, one.each}
	}
	var all []offer
	for _, path := range may {
		if one := found[path]; len(one.Edits) > 0 {
			all = append(all, one)
		}
	}
	return all, nil
}

// fixed gives the files with fixes as they are with them made, or for a check only which they are.
func (a *App) fixed(ctx context.Context, c *chosen, wanted repairs, offers []offer, check bool) (changed []rewrite, err error) {
	if check {
		for _, one := range offers {
			changed = append(changed, rewrite{Path: one.Path})
		}
		return changed, nil
	}
	if len(offers) == 0 {
		return nil, nil
	}
	project, err := a.openFound(c)
	if err != nil {
		return nil, err
	}
	return fixing{project.Opened, wanted}.all(ctx, offers)
}

// fixing changes the files of a project.
type fixing struct {
	*workspace.Opened
	repairs
}

// offered are the edits that fix a version of a file. Before is what it was without any.
type offered struct {
	path, before, src string
	edits             ast.TextEdits
	each              []suggestion
}

// all gives the files that have fixes, with them made. It makes them one file after the other. What it found in a file is looked for again where a fix of one before may have changed it. Then it does the
// same for what the fixes uncover.
func (f fixing) all(ctx context.Context, offers []offer) (changed []rewrite, err error) {
	all := make([]*offered, len(offers))
	for i, one := range offers {
		src, err := f.Source(one.Path)
		if err != nil {
			return nil, err
		}
		all[i] = &offered{path: one.Path, before: src, src: src, edits: one.Edits}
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

func offersOf(paths []string) []*offered {
	all := make([]*offered, len(paths))
	for i, path := range paths {
		all[i] = &offered{path: path}
	}
	return all
}

// look finds the edits of some files as the project has them.
func (f fixing) look(ctx context.Context, files []*offered) error {
	failed := make([]error, len(files))
	err := parallel.Each(ctx, len(files), func(i int) { failed[i] = f.offer(files[i]) })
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
	inspect := f.Inspect
	if f.simplify != 0 {
		inspect = f.InspectUses
	}
	seen, err := inspect(one.path)
	if err != nil {
		return err
	}
	one.src, one.each = seen.Src, nil
	edits := fixes.All(f.Session, one.path, seen, func(issue analyzer.Issue) bool { return f.wants(one.path, issue) })
	simpler := f.Simpler(one.path, seen, ast.Span{End: uint32(len(seen.Src))}, f.simplify)
	if f.listed {
		one.each = f.suggestions(one.path, seen, simpler)
	}
	one.edits = beside(one.path, edits, simpler)
	// They outlast the project, and may have text of it.
	for i := range one.edits {
		one.edits[i].Text = strings.Clone(one.edits[i].Text)
	}
	return nil
}

func (f fixing) wants(path string, issue analyzer.Issue) bool {
	return slices.Contains(f.codes, issue.Code.String()) && len(f.Issues(path, []analyzer.Issue{issue})) > 0
}

// beside adds to the fixes of a file the simplifications that can be made together with them. What changes the code of
// another waits until that is made.
func beside(path string, fixed ast.TextEdits, simpler []refactor.Refactoring) ast.TextEdits {
	if len(simpler) == 0 {
		return fixed
	}
	taken := make([]refactor.Refactoring, 0, len(fixed)+len(simpler))
	for _, at := range places(fixed) {
		taken = append(taken, refactor.Refactoring{Span: at, Edits: map[string]ast.TextEdits{path: {{Span: at}}}})
	}
	before := len(taken)
	for _, r := range refactor.Apart(append(taken, simpler...))[before:] {
		fixed = append(fixed, r.Edits[path]...)
	}
	return fixed
}

// places gives where some edits are, as one place where they touch.
func places(edits ast.TextEdits) (at []ast.Span) {
	for _, edit := range slices.SortedFunc(slices.Values(edits), func(x, y ast.TextEdit) int { return cmp.Compare(x.Span.Start, y.Span.Start) }) {
		if last := len(at) - 1; last >= 0 && edit.Span.Start <= at[last].End {
			at[last].End = max(at[last].End, edit.Span.End)
			continue
		}
		at = append(at, edit.Span)
	}
	return at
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
