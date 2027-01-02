package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/analyzer"
	"github.com/stubbedev/phpkit/ast"

	"github.com/stubbedev/phpelt/internal/parallel"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/workspace"
)

// codeSyntax stands in a report for the rule of what PHP does not parse.
const codeSyntax = "syntax"

const (
	flagFormat = "format"

	formatText   = "text"
	formatJSON   = "json"
	formatGitHub = "github"
)

var reporters = map[string]func(a *App, found []finding) error{
	formatText: (*App).reportText, formatJSON: (*App).reportJSON, formatGitHub: (*App).reportGitHub,
}

var reportFormats = []string{formatText, formatJSON, formatGitHub}

// severity is how much something matters: its word, that of GitHub, and its colour.
type severity struct {
	word, github string
	color        ui.Attr
}

var severities = [...]severity{
	analyzer.Info: {"info", "notice", ui.Blue}, analyzer.Warning: {"warning", "warning", ui.Yellow}, analyzer.Error: {"error", "error", ui.Red},
}

// finding is one thing that is wrong, with lines and columns from 1 and columns in bytes.
type finding struct {
	Path      string `json:"path"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"endLine"`
	EndColumn int    `json:"endColumn"`
	Severity  string `json:"severity"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

func (f *finding) level() severity {
	return severities[slices.IndexFunc(severities[:], func(s severity) bool { return s.word == f.Severity })]
}

// findings are all that was found in some files, by their paths from the root.
type findings struct {
	Files []string  `json:"files"`
	Found []finding `json:"found"`
}

// in gives those of a scope, and how many files are in it.
func (f *findings) in(scope scope) (found []finding, files int) {
	found = slices.DeleteFunc(slices.Clone(f.Found), func(one finding) bool { return !scope.has(one.Path) })
	return found, len(slices.DeleteFunc(slices.Clone(f.Files), func(path string) bool { return !scope.has(path) }))
}

// analyzed gives what is found in a scope, or in more, to who shows it. It is what was kept, if nothing changed since, and
// what is found in all of a project is kept. The findings are good until show returns, as is the project, which there is only
// if it had to be read.
func (a *App) analyzed(ctx context.Context, c *chosen, in scope, show func(all *findings, project *workspace.Reading) error) error {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return err
	}
	if keeper == nil {
		project, err := a.open(c)
		if err != nil {
			return err
		}
		all, err := a.findings(ctx, project.Opened, wanted(project.Opened, in))
		if err != nil {
			return err
		}
		return show(all, project)
	}
	all := &findings{}
	project, err := keeper.Findings(a.Host, dir, c.options, all)
	if err != nil {
		return err
	}
	if project == nil {
		l, err := workspace.Read(a.Host, dir, c.options)
		if err != nil {
			return err
		}
		a.unfollowed(&l)
		return show(all, nil)
	}
	a.after = append(a.after, project.Close)
	a.unfollowed(&project.Layout)
	change, goesOn := project.Changed()
	if goesOn {
		all, err = a.renewed(ctx, project.Opened, all, change.Files)
	} else {
		all, err = a.findings(ctx, project.Opened, wanted(project.Opened, in))
	}
	if err != nil {
		return err
	}
	shown := show(all, project)
	if !goesOn && len(in) > 0 || shown != nil && !errors.Is(shown, errFound) {
		return shown
	}
	return errors.Join(shown, a.keeping(ctx, project.KeepFindings(all)))
}

// renewed gives the findings of a project as it is now, where only those in the files that changed may be others.
func (a *App) renewed(ctx context.Context, project *workspace.Opened, were *findings, changed []string) (*findings, error) {
	paths := wanted(project, nil)
	before, again := setOf(were.Files), setOf(changed)
	now, err := a.findings(ctx, project, slices.DeleteFunc(slices.Clone(paths), func(path string) bool { return before[path] && !again[path] }))
	if err != nil {
		return nil, err
	}
	replaced := setOf(now.Files)
	byPath := map[string][]finding{}
	for _, one := range were.Found {
		if !replaced[one.Path] {
			byPath[one.Path] = append(byPath[one.Path], one)
		}
	}
	for _, one := range now.Found {
		byPath[one.Path] = append(byPath[one.Path], one)
	}
	all := &findings{Files: paths}
	for _, path := range paths {
		all.Found = append(all.Found, byPath[path]...)
	}
	return all, nil
}

func setOf(paths []string) map[string]bool {
	set := make(map[string]bool, len(paths))
	for _, path := range paths {
		set[path] = true
	}
	return set
}

func (a *App) analyzeCmd() *cobra.Command {
	var of chosen
	format := formatText
	cmd := &cobra.Command{
		Use:   "analyze [path]...",
		Short: "Report what is wrong in the code",
		Long: `Report what is wrong in the code of a project, or in some of its files and
directories.

Level, rules, paths and baselines are those of phpstan.neon or psalm.xml.`,
		Example: "  phpelt analyze\n  phpelt analyze src tests/CartTest.php --level 9\n  phpelt analyze --format github",
		Aliases: []string{"analyse"},
		GroupID: groupCode,
		RunE: func(cmd *cobra.Command, args []string) error {
			report, ok := reporters[format]
			if !ok {
				return fmt.Errorf("no such format: %q, only %s", format, strings.Join(reportFormats, ", "))
			}
			in, err := a.scope(args)
			if err != nil {
				return err
			}
			return a.analyzed(cmd.Context(), &of, in, func(all *findings, _ *workspace.Reading) error {
				found, files := all.in(in)
				if files == 0 {
					return a.noFiles(&of)
				}
				for i := range found {
					found[i].Path = a.shown(found[i].Path)
				}
				if err := report(a, found); err != nil {
					return err
				}
				a.summarize(found, files)
				if len(found) > 0 {
					return errFound
				}
				return nil
			})
		},
	}
	of.project(cmd)
	of.rules(cmd)
	cmd.Flags().StringVarP(&format, flagFormat, "f", format, "how to report: "+strings.Join(reportFormats, ", "))
	complete(cmd, flagFormat, reportFormats)
	return cmd
}

// noFiles is what goes wrong where a command has nothing to look at.
func (a *App) noFiles(c *chosen) error {
	dir, err := a.at(c)
	if err != nil {
		return err
	}
	return errNoFiles(dir)
}

func errNoFiles(dir string) error { return fmt.Errorf("no PHP files to look at in %s", dir) }

func complete(cmd *cobra.Command, flag string, values []string) {
	if err := cmd.RegisterFlagCompletionFunc(flag, cobra.FixedCompletions(values, cobra.ShellCompDirectiveNoFileComp)); err != nil {
		panic(err)
	}
}

// wanted gives the files of a project itself that a command is about.
func wanted(project *workspace.Opened, in scope) []string {
	return slices.DeleteFunc(slices.Clone(project.Files()), func(path string) bool {
		return !in.has(path) || !project.Ours(path) || !project.Settings.Covers(path)
	})
}

// findings gives what is wrong in some files of a project.
func (a *App) findings(ctx context.Context, project *workspace.Opened, paths []string) (*findings, error) {
	byFile := make([][]finding, len(paths))
	failed := make([]error, len(paths))
	err := parallel.Each(ctx, len(paths), func(i int) { byFile[i], failed[i] = findingsIn(project, paths[i]) })
	if err = errors.Join(append(failed, err)...); err != nil {
		return nil, err
	}
	return &findings{paths, slices.Concat(byFile...)}, nil
}

func findingsIn(project *workspace.Opened, path string) (found []finding, err error) {
	src, tree, err := project.Tree(path)
	if err != nil {
		return nil, err
	}
	lines := ast.NewLines(src)
	add := func(at ast.Span, level analyzer.Severity, code, message string) {
		line, column := lines.Position(at.Start)
		endLine, endColumn := lines.Position(at.End)
		found = append(found, finding{
			path, line + 1, column + 1, endLine + 1, endColumn + 1, severities[level].word, code, message,
		})
	}
	for _, e := range tree.Errors {
		add(e.Span, analyzer.Error, codeSyntax, e.Message)
	}
	for _, e := range tree.Warnings {
		add(e.Span, analyzer.Warning, codeSyntax, e.Message)
	}
	err = project.Session.Issues(path, func(_ string, issues []analyzer.Issue) {
		for _, issue := range project.Issues(path, issues) {
			add(issue.Focus(), issue.Severity, issue.Code.String(), issue.Message())
		}
	})
	return found, err
}

func (a *App) reportText(found []finding) error {
	var out strings.Builder
	for _, f := range found {
		fmt.Fprintf(&out, "%s:%d:%d: %s %s %s\n", a.out.Paint(f.Path, ui.Bold), f.Line, f.Column,
			a.out.Paint(f.Severity+":", ui.Bold, f.level().color), f.Message, a.out.Paint("["+f.Code+"]", ui.Gray))
	}
	_, err := io.WriteString(a.Stdout, out.String())
	return err
}

func (a *App) reportJSON(found []finding) error {
	if err := json.MarshalWrite(a.Stdout, found); err != nil {
		return err
	}
	_, err := io.WriteString(a.Stdout, "\n")
	return err
}

var (
	githubText  = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")
	githubValue = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A", ":", "%3A", ",", "%2C")
)

func (a *App) reportGitHub(found []finding) error {
	var out strings.Builder
	for _, f := range found {
		fmt.Fprintf(&out, "::%s file=%s,line=%d,endLine=%d,col=%d,title=%s::%s\n", f.level().github,
			githubValue.Replace(f.Path), f.Line, f.EndLine, f.Column, githubValue.Replace(f.Code), githubText.Replace(f.Message))
	}
	_, err := io.WriteString(a.Stdout, out.String())
	return err
}

func (a *App) summarize(found []finding, files int) {
	if len(found) == 0 {
		fmt.Fprintf(a.Stderr, "%s in %s\n", a.err.Paint("nothing found", ui.Green), counted(files, "file"))
		return
	}
	var parts []string
	for _, s := range slices.Backward(severities[:]) {
		n := 0
		for _, f := range found {
			if f.Severity == s.word {
				n++
			}
		}
		if n > 0 {
			parts = append(parts, a.err.Paint(counted(n, s.word), ui.Bold, s.color))
		}
	}
	fmt.Fprintf(a.Stderr, "%s in %s\n", strings.Join(parts, ", "), counted(files, "file"))
}
