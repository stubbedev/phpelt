package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/branches"
	"github.com/stubbedev/phpkit/compiled"
	"github.com/stubbedev/phpkit/names"
	"github.com/stubbedev/phpkit/session"

	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	flagFiles     = "files"
	flagPaths     = "paths"
	flagPathLimit = "path-limit"
	flagDepth     = "depth"
)

// gating are the flags of the gate.
type gating struct {
	chosen
	patch
	report    string
	files     []string
	format    string
	percent   int
	pathLimit uint64
	depth     int
}

func (a *App) coverageGateCmd() *cobra.Command {
	g := gating{report: "coverage.json", format: gate.Text.String(), depth: 1}
	cmd := &cobra.Command{
		Use:   "gate [<before> [<after>]]",
		Short: "Tell what a change leaves untested",
		Long: `Tell what the tests leave open in the functions that a change touches: lines that
none ran, outcomes of a branch that none had, loops that none ran zero times or more
than once, and changed files that none loaded. Functions that use a changed member
are checked as well.

The change is what is new since the Git revision <before> parted from <after>, or
from the files as they are. Or it is a --diff, or --files. The report has to be of
the files as they are.

What cannot come about by the types that PHP itself holds code to is listed apart,
and so is what a comment on the line rules out by a fact about the data:

  foreach ($rows as $row) { // phpelt: non-empty every order has a row
  $owner = $file->owner ?? $me; // phpelt: impossible CoalesceFallback owner_id is NOT NULL
  } // phpelt: impossible fail() always throws

The exit code is 0 when nothing is left open, 1 when something is, and 3 when nothing
was found but the report cannot tell of all that changed, as of a template.`,
		Example: "  phpelt coverage gate origin/main\n  phpelt coverage gate origin/main --report build/coverage.json --format markdown\n  git diff | phpelt coverage gate --diff -\n  phpelt coverage gate --files src/Cart.php:10-20,31 --paths 80",
		Args:    cobra.MaximumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			format, err := gate.ParseFormat(g.format)
			if err != nil {
				return fmt.Errorf("%w, only %s", err, strings.Join(gate.Formats(), ", "))
			}
			rule, err := g.rule(cmd)
			if err != nil {
				return err
			}
			set, err := a.change(cmd.Context(), &g, args)
			if err != nil {
				return err
			}
			var found *gate.Report
			err = a.reading(g.report, func(from *report.Reader) error {
				found, err = a.gate(cmd.Context(), from, &g, set, rule)
				return err
			})
			if err != nil {
				return err
			}
			if err := a.write("", func(out io.Writer) error { return found.Write(out, format, a.shown) }); err != nil {
				return err
			}
			fmt.Fprintln(a.Stderr, found.Summary())
			switch found.Verdict() {
			case gate.Found:
				return errFound
			case gate.Unknown:
				return ended(exitUnmeasurable)
			case gate.Pass:
			}
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&g.report, flagReport, g.report, "the `report` of the tests")
	g.flags(cmd)
	flags.StringArrayVar(&g.files, flagFiles, nil, "a file to check, or some lines of it as `path:10-20,31`, or @list for a file with such lines; may be given again")
	flags.IntVar(&g.depth, flagDepth, g.depth, "how many `uses` to follow from a changed member, or 0 to check only what changed")
	flags.IntVar(&g.percent, flagPaths, 0, "the `percentage` of the ways through a function that tests have to take, for a report with paths")
	flags.Uint64Var(&g.pathLimit, flagPathLimit, 0, "do not hold a function with more than so many `ways` to --paths")
	flags.StringVarP(&g.format, flagFormat, "f", g.format, "how to report: "+strings.Join(gate.Formats(), ", "))
	complete(cmd, flagFormat, gate.Formats())
	g.project(cmd)
	return cmd
}

func (g *gating) rule(cmd *cobra.Command) (*gate.PathRule, error) {
	asked, limited := cmd.Flags().Changed(flagPaths), cmd.Flags().Changed(flagPathLimit)
	switch {
	case !asked && limited:
		return nil, fmt.Errorf("--%s needs --%s", flagPathLimit, flagPaths)
	case !asked:
		return nil, nil
	case g.percent < 1 || g.percent > 100:
		return nil, fmt.Errorf("--%s takes a percentage from 1 to 100, not %d", flagPaths, g.percent)
	case limited && g.pathLimit == 0:
		return nil, fmt.Errorf("--%s takes a number of ways from 1, not 0", flagPathLimit)
	}
	return &gate.PathRule{Percent: uint8(g.percent), Limit: g.pathLimit}, nil
}

// change reads what changed from the one place that says it.
func (a *App) change(ctx context.Context, g *gating, revisions []string) (touched.Set, error) {
	given := 0
	for _, is := range [...]bool{len(revisions) > 0, g.diff != "", len(g.files) > 0} {
		if is {
			given++
		}
	}
	switch {
	case g.depth < 0:
		return touched.Set{}, fmt.Errorf("--%s takes a number from 0, not %d", flagDepth, g.depth)
	case given != 1:
		return touched.Set{}, fmt.Errorf("give either a revision to compare with, or --%s, or --%s", flagDiff, flagFiles)
	case g.diff != "":
		return a.diffed(&g.patch)
	case len(revisions) > 0:
		return a.since(ctx, revisions)
	}
	entries, err := a.entries(g.files)
	if err != nil {
		return touched.Set{}, err
	}
	return touched.Entries(entries, a.from(g.root))
}

func (a *App) gate(ctx context.Context, from *report.Reader, g *gating, set touched.Set, rule *gate.PathRule) (*gate.Report, error) {
	g.options.Proof = true
	project, err := a.measured(&g.chosen, from.Header())
	if err != nil {
		return nil, err
	}
	request := gate.Request{Paths: rule, Selection: a.selection(&g.patch, from.Header(), filepath.EvalSymlinks)}
	templates := project.Templates()
	for _, f := range set.Files {
		request.Files = append(request.Files, gate.Wanted{File: f, Template: templates.Of(f.Path) != nil})
	}
	if g.depth > 0 {
		if err := request.Follow(ctx, project.Session, set.Versions, project.Version, session.Limit{Depth: g.depth}, project.Ours); err != nil {
			return nil, err
		}
	}
	return gate.Check(from, request, inspected{project})
}

// inspected gives the code of a project with what the analyzer says of it.
type inspected struct{ *workspace.Opened }

func (p inspected) Read(path string, use func(*gate.Code) error) error {
	physical := p.Autoload.Physical(path)
	if _, ours := slices.BinarySearch(p.Files(), physical); !ours {
		return p.parse(path, use)
	}
	seen, err := p.Inspect(physical)
	if err != nil {
		return err
	}
	if err := sound(seen.Tree, seen.Src); err != nil {
		return fmt.Errorf("reading %s as PHP %s: %w", path, p.Version, err)
	}
	source := compiled.Source{Tree: seen.Tree, Text: seen.Src, Names: seen.Names, Branches: branches.Find(seen.Tree, seen.Src)}
	p.Session.Read(func(in session.Declarations) { err = use(gate.Analyzed(source, in, seen.Scan, seen.Result)) })
	return err
}

func (p inspected) parse(path string, use func(*gate.Code) error) error {
	src, err := os.ReadFile(path) //nolint:gosec // The user trusts the report with the files to read.
	if err != nil {
		return err
	}
	code := string(src)
	tree, err := sourceCode(p.Version).parse(path, code)
	if err != nil {
		return err
	}
	source := compiled.Source{Tree: tree, Text: code, Names: names.Resolve(tree, code), Branches: branches.Find(tree, code)}
	p.Session.Read(func(in session.Declarations) { err = use(gate.Parsed(source, in)) })
	return err
}
