package cli

import (
	"bytes"
	"fmt"
	"io"
	"iter"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/ast"
	"github.com/stubbedev/phpkit/parser"
	"github.com/stubbedev/phpkit/plugins/phpunit/codecoverage"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/convert"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/internal/files"
)

// The names of these flags are PHPUnit's.
const (
	flagCoverageFilter   = "coverage-filter"
	flagDisableIgnore    = "disable-coverage-ignore"
	flagIgnoreDeprecated = "ignore-deprecated-code"
	flagPathCoverage     = "path-coverage"
	flagStrict           = "strict-coverage"
	flagSummary          = "only-summary-for-coverage-text"
	flagUncovered        = "show-uncovered-for-coverage-text"
	flagWithoutSource    = "exclude-source-from-xml-coverage"
	// flagTargeting is the opposite of PHPUnit's --disable-coverage-targeting.
	flagTargeting = "coverage-targeting"
	// PHPUnit has these in its configuration.
	flagLowUpper  = "low-upper-bound"
	flagHighLower = "high-lower-bound"
	flagThreshold = "crap4j-threshold"
)

// formatFlags are the flags that only some formats have a use for.
var formatFlags = []struct {
	name string
	of   convert.Setting
}{
	{flagIgnoreDeprecated, convert.SettingDeprecated},
	{flagPathCoverage, convert.SettingPaths},
	{flagSummary, convert.SettingText},
	{flagUncovered, convert.SettingText},
	{flagLowUpper, convert.SettingText},
	{flagHighLower, convert.SettingText},
	{flagThreshold, convert.SettingThreshold},
	{flagWithoutSource, convert.SettingWithoutSource},
}

// fits tells whether the format has a use for all flags that were given.
func fits(cmd *cobra.Command, format convert.Format) error {
	for _, flag := range formatFlags {
		if cmd.Flags().Changed(flag.name) && !format.Takes(flag.of) {
			return fmt.Errorf("--%s is for %s", flag.name, strings.Join(convert.Takers(flag.of), ", "))
		}
	}
	return nil
}

// textual are the flags of the text format.
type textual struct {
	summary, uncovered bool
	low, high          int
}

func (t *textual) detail() convert.Detail {
	switch {
	case t.summary:
		return convert.DetailSummary
	case t.uncovered:
		return convert.DetailAll
	}
	return convert.DetailCovered
}

func (a *App) coverageConvertCmd() *cobra.Command {
	var format, to string
	var only []string
	var everything, deprecated, paths, withoutSource bool
	var targeted targeting
	var text textual
	var threshold int
	cmd := &cobra.Command{
		Use:   "convert <report>",
		Short: "Write a report in the format of another tool",
		Long: `Write a report in the format of another tool. Its counts are numbers of tests, and
what ran outside every test, as a bootstrap or a data provider, is not counted.

What @codeCoverageIgnore and its like leave out is not in the result. That takes
the sources as they were when the report was written, as HTML does.

The formats text, crap4j, openclover, phpunit-xml and jsonl are the reports that
PHPUnit 13 writes with php-code-coverage 14, and php is its .cov, from which phpcov
makes its reports. Each release reads only its own .cov: php is that of 14.7,
php-14.6 that of 14.6, php-14.5 that of 14.3.5 to 14.5, and php-12 that of 12 and 13.
All of these need the sources. The time in them is that of the Unix epoch, for the same
report to give the same result.

The formats phpunit-xml and jsonl are directories, which --output names. One that is
there is replaced if nothing but such a report is in it. The format text has colours
on a terminal, and elsewhere with FORCE_COLOR=1.

A report has all that each test ran. With --coverage-targeting only the code that a
test names with #[CoversClass] and its like counts for it. That takes the tests as
they were when the report was written.`,
		Example: "  phpelt coverage convert build/coverage.json --format clover -o build/clover.xml\n  phpelt coverage convert build/coverage.json --format html -o build/coverage.html",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			options := convert.Options{
				Version: a.Version, Read: os.ReadFile, Warn: a.warn, Deprecated: deprecated, Paths: paths,
				Detail: text.detail(), Threshold: threshold, WithoutSource: withoutSource,
			}
			if options.Format, err = convert.ParseFormat(format); err != nil {
				return fmt.Errorf("%w, only %s", err, strings.Join(convert.Names(), ", "))
			}
			if err := fits(cmd, options.Format); err != nil {
				return err
			}
			if options.Bounds, err = convert.NewBounds(text.low, text.high); err != nil {
				return fmt.Errorf("--%s and --%s: %w", flagLowUpper, flagHighLower, err)
			}
			if threshold < 1 {
				return fmt.Errorf("--%s has to be 1 or more", flagThreshold)
			}
			if to == "" {
				options.Style = a.out
			}
			if to == "" && options.Format.Several() {
				return fmt.Errorf("%s is a directory: name it with --%s", options.Format, flagOutput)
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
	cmd.Flags().BoolVar(&deprecated, flagIgnoreDeprecated, false, "leave out what is marked @deprecated as well"+forFormats(convert.SettingDeprecated))
	cmd.Flags().BoolVar(&paths, flagPathCoverage, false, "count the paths through functions as well"+forFormats(convert.SettingPaths))
	cmd.Flags().BoolVar(&text.summary, flagSummary, false, "write only the summary"+forFormats(convert.SettingText))
	cmd.Flags().BoolVar(&text.uncovered, flagUncovered, false, "list the classes that no test ran as well"+forFormats(convert.SettingText))
	cmd.MarkFlagsMutuallyExclusive(flagSummary, flagUncovered)
	cmd.Flags().IntVar(&text.low, flagLowUpper, convert.DefaultLow, "colour coverage up to this `percentage` as low"+forFormats(convert.SettingText))
	cmd.Flags().IntVar(&text.high, flagHighLower, convert.DefaultHigh, "colour coverage from this `percentage` on as high"+forFormats(convert.SettingText))
	cmd.Flags().IntVar(&threshold, flagThreshold, convert.DefaultThreshold, "the CRAP `index` from which a method is crap"+forFormats(convert.SettingThreshold))
	cmd.Flags().BoolVar(&withoutSource, flagWithoutSource, false, "leave the sources out"+forFormats(convert.SettingWithoutSource))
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

func forFormats(of convert.Setting) string { return ", for " + strings.Join(convert.Takers(of), ", ") }

func (a *App) convert(path, to string, everything bool, targeted *targeting, options convert.Options) error {
	return a.reading(path, func(from *report.Reader) error {
		version, err := token.ParseVersion(from.Header().Generator.PHP)
		if err != nil {
			return err
		}
		options.Code = sourceCode(version).read
		if !everything {
			options.Annotations = sourceCode(version)
		}
		if targeted.on {
			if err := a.target(path, from.Header(), targeted, &options); err != nil {
				return untargeted{err}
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
		if options.Format.Several() {
			return files.WriteDirectory(a.absolute(to), options.Format.Owns, func(out files.Directory) error { return convert.WriteSeveral(out, from, options) })
		}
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

func (v sourceCode) read(path string, src []byte) (convert.Code, error) {
	code := string(src)
	tree, err := v.parse(path, code)
	return readCode{tree, code}, err
}

// readCode is a source that is read.
type readCode struct {
	tree *ast.File
	src  string
}

func (c readCode) Statements(release codecoverage.Release) codecoverage.File {
	return codecoverage.Read(c.tree, c.src, release)
}

func (c readCode) Declared() codecoverage.Units { return codecoverage.Declared(c.tree, c.src) }

func (c readCode) Tokens() iter.Seq[codecoverage.SourceToken] {
	return codecoverage.Source(c.src, c.tree.Version)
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
	is, err := v.read(path, src)
	if err != nil {
		return nil, err
	}
	return is.Statements(codecoverage.Release14).Ignored, nil
}
