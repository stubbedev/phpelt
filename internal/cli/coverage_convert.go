package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/coverage/convert"
	"github.com/stubbedev/phpelt/coverage/report"
)

// The names of these flags are PHPUnit's.
const (
	flagCoverageFilter = "coverage-filter"
	flagDisableIgnore  = "disable-coverage-ignore"
)

func (a *App) coverageConvertCmd() *cobra.Command {
	var format, to string
	var only []string
	everything := false
	cmd := &cobra.Command{
		Use:   "convert <report>",
		Short: "Write a report as Clover, Cobertura, HTML or lcov",
		Long: `Write a report in the format of another tool. Its counts are numbers of tests, and
what ran outside every test, as a bootstrap or a data provider, is not counted.

What @codeCoverageIgnore and its like leave out is not in the result. That takes
the sources as they were when the report was written, as HTML does.`,
		Example: "  phpelt coverage convert build/coverage.json --format clover -o build/clover.xml\n  phpelt coverage convert build/coverage.json --format html -o build/coverage.html",
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) (err error) {
			options := convert.Options{Version: a.Version, Read: os.ReadFile}
			if options.Format, err = convert.ParseFormat(format); err != nil {
				return fmt.Errorf("%w, only %s", err, strings.Join(convert.Names(), ", "))
			}
			if !everything {
				options.Annotations = annotations{}
			}
			if len(only) > 0 {
				in, err := a.scope(only)
				if err != nil {
					return err
				}
				options.Wanted = in.has
			}
			return a.convert(args[0], to, options)
		},
	}
	cmd.Flags().StringVarP(&format, flagFormat, "f", "", "the format to write: "+strings.Join(convert.Names(), ", "))
	cmd.Flags().StringArrayVar(&only, flagCoverageFilter, nil, "convert only the files in this `directory`, which may be given again")
	cmd.Flags().BoolVar(&everything, flagDisableIgnore, false, "count what annotations leave out as well")
	output(cmd, &to)
	complete(cmd, flagFormat, convert.Names())
	if err := cmd.MarkFlagRequired(flagFormat); err != nil {
		panic(err)
	}
	return cmd
}

func (a *App) convert(path, to string, options convert.Options) error {
	return a.reading(path, func(from *report.Reader) error {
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

// annotations finds the lines that are not to be counted.
type annotations struct{}

func (annotations) Ignored(path string, src []byte) ([]uint32, error) {
	if !bytes.Contains(bytes.ToLower(src), []byte("codecoverageignore")) {
		return nil, nil
	}
	return nil, errors.New(path + " has code that is not to be counted, which cannot be found yet: convert with --" + flagDisableIgnore + " to count all of it")
}
