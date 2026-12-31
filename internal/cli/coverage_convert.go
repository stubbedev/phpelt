package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/convert"
	"github.com/stubbedev/phpelt/coverage/report"
)

// The names of these flags are PHPUnit's.
const (
	flagCoverageFilter   = "coverage-filter"
	flagDisableIgnore    = "disable-coverage-ignore"
	flagIgnoreDeprecated = "ignore-deprecated-code"
	flagPathCoverage     = "path-coverage"
	flagStrict           = "strict-coverage"
	// flagTargeting is the opposite of PHPUnit's --disable-coverage-targeting.
	flagTargeting = "coverage-targeting"
)

func (a *App) coverageConvertCmd() *cobra.Command {
	var format, to string
	var only []string
	everything, deprecated, paths, targeted := false, false, false, targeting{}
	cmd := &cobra.Command{
		Use:   "convert <report>",
		Short: "Write a report as Clover, Cobertura, HTML, lcov or .cov",
		Long: `Write a report in the format of another tool. Its counts are numbers of tests, and
what ran outside every test, as a bootstrap or a data provider, is not counted.

What @codeCoverageIgnore and its like leave out is not in the result. That takes
the sources as they were when the report was written, as HTML does.

The format php is the .cov of php-code-coverage 14, and php-12 that of 12 and 13,
from which phpcov makes its reports.

A report has all that each test ran. With --coverage-targeting only the code that a
test names with #[CoversClass] and its like counts for it. That takes the tests as
they were when the report was written.`,
		Example: "  phpelt coverage convert build/coverage.json --format clover -o build/clover.xml\n  phpelt coverage convert build/coverage.json --format html -o build/coverage.html",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) (err error) {
			options := convert.Options{Version: a.Version, Read: os.ReadFile, Warn: a.warn, Deprecated: deprecated, Paths: paths}
			if options.Format, err = convert.ParseFormat(format); err != nil {
				return fmt.Errorf("%w, only %s", err, strings.Join(convert.Names(), ", "))
			}
			if (deprecated || paths) && options.Format != convert.CodeCoverage && options.Format != convert.CodeCoverage12 {
				return fmt.Errorf("--%s and --%s are for %s and %s", flagIgnoreDeprecated, flagPathCoverage, convert.CodeCoverage, convert.CodeCoverage12)
			}
			if targeted.strict && !targeted.on {
				return fmt.Errorf("--%s is for --%s", flagStrict, flagTargeting)
			}
			if len(only) > 0 {
				in, err := a.scope(only)
				if err != nil {
					return err
				}
				options.Wanted = in.has
			}
			return a.convert(args[0], to, everything, &targeted, options)
		},
	}
	cmd.Flags().StringVarP(&format, flagFormat, "f", "", "the format to write: "+strings.Join(convert.Names(), ", "))
	cmd.Flags().StringArrayVar(&only, flagCoverageFilter, nil, "convert only the files in this `directory`, which may be given again")
	cmd.Flags().BoolVar(&everything, flagDisableIgnore, false, "count what annotations leave out as well")
	cmd.Flags().BoolVar(&deprecated, flagIgnoreDeprecated, false, "leave out what is marked @deprecated as well, for php and php-12")
	cmd.Flags().BoolVar(&paths, flagPathCoverage, false, "add the paths through functions, for php and php-12")
	cmd.Flags().BoolVar(&targeted.on, flagTargeting, false, "count for each test only the code that it names, as PHPUnit does")
	cmd.Flags().BoolVar(&targeted.strict, flagStrict, false, "leave out the tests that run code which they do not name")
	targeted.in.project(cmd)
	output(cmd, &to)
	complete(cmd, flagFormat, convert.Names())
	if err := cmd.MarkFlagRequired(flagFormat); err != nil {
		panic(err)
	}
	return cmd
}

func (a *App) convert(path, to string, everything bool, targeted *targeting, options convert.Options) error {
	return a.reading(path, func(from *report.Reader) error {
		version, err := token.ParseVersion(from.Header().Generator.PHP)
		if err != nil {
			return err
		}
		options.Statements = sourceCode(version)
		if !everything {
			options.Annotations = sourceCode(version)
		}
		if targeted.on {
			if err := a.target(path, from.Header(), targeted, &options); err != nil {
				return err
			}
		}
		aside, err := os.CreateTemp("", name+"-*")
		if err != nil {
			return err
		}
		defer aside.Close()
		if err := os.Remove(aside.Name()); err != nil {
			return err
		}
		options.Scratch = aside
		return a.write(to, func(out io.Writer) error { return convert.Write(out, from, options) })
	})
}

// reading opens a report, and names it in what goes wrong.
func (a *App) reading(path string, do func(from *report.Reader) error) error {
	in, done, err := a.reports(path)
	if err != nil {
		return err
	}
	defer done()
	from, err := report.Open(in[0].From)
	if err == nil {
		err = do(from)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// sourceCode says what php-code-coverage says of code for a version of PHP.
type sourceCode token.Version

func (v sourceCode) Statements(path string, src []byte, release codecoverage.Release) (is codecoverage.File, err error) {
	code := string(src)
	tree, err := v.parse(path, code)
	if err != nil {
		return is, err
	}
	return codecoverage.Read(tree, code, release), nil
}

func (v sourceCode) parse(path, code string) (*ast.File, error) {
	tree, err := parser.Parse(code, token.Version(v))
	if err == nil {
		err = sound(tree, code)
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s as PHP %s: %w", path, token.Version(v), err)
	}
	return tree, nil
}

// sound gives the first error of code that PHP does not compile.
func sound(tree *ast.File, code string) error {
	if len(tree.Errors) == 0 {
		return nil
	}
	line, _ := ast.NewLines(code).Position(tree.Errors[0].Start)
	return fmt.Errorf("line %d: %s", line+1, tree.Errors[0].Message)
}

// Ignored looks first for the word that every annotation has, as reading the code takes far longer.
func (v sourceCode) Ignored(path string, src []byte) ([]uint32, error) {
	if !bytes.Contains(bytes.ToLower(src), []byte("codecoverageignore")) {
		return nil, nil
	}
	is, err := v.Statements(path, src, codecoverage.Release14)
	return is.Ignored, err
}
