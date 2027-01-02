package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/stubbedev/phpelt/coverage/convert"
	"github.com/stubbedev/phpelt/coverage/run"
)

const (
	// standardOutput is how PHPUnit names it.
	standardOutput = "php://stdout"
	// htmlPage is the page of a directory, which is what PHPUnit is given for HTML.
	htmlPage = "index.html"
)

// writeWanted writes the reports that PHPUnit was told to, from that of the run.
func (a *App) writeWanted(ready *run.Run, report string) error {
	if ready.Wanted == nil || !ready.Withheld {
		return nil
	}
	wanted := ready.Wanted
	targeted := targeting{on: !wanted.Untargeted, strict: wanted.Strict && !wanted.Untargeted}
	bounds, err := convert.NewBounds(convert.DefaultLow, convert.DefaultHigh)
	if err != nil {
		return err
	}
	text := textual{summary: wanted.Summary, uncovered: wanted.Uncovered}
	var failed []error
	for _, name := range slices.Sorted(maps.Keys(wanted.Reports)) {
		options := convert.Options{
			Version: a.Version, Read: os.ReadFile, Warn: a.warn, Deprecated: wanted.Deprecated, Paths: wanted.Paths,
			Detail: text.detail(), Bounds: bounds, Threshold: wanted.Threshold, WithoutSource: wanted.WithoutSource,
		}
		to := wanted.Reports[name]
		if options.Format, err = wantedFormat(name, wanted.Release); err == nil {
			switch {
			case to == standardOutput:
				to, options.Style = "", a.out
			case options.Format == convert.HTML:
				to = filepath.Join(to, htmlPage)
			}
			if to != "" {
				err = os.MkdirAll(filepath.Dir(a.absolute(to)), 0o777) //nolint:gosec // The umask decides who reads a new directory.
			}
		}
		if err == nil {
			err = a.convert(report, to, wanted.Everything, &targeted, options)
			if _, is := errors.AsType[untargeted](err); is {
				a.warn(fmt.Sprintf("in the reports that PHPUnit was told to write each test counts for all that it ran: %v", err))
				targeted.on = false
				err = a.convert(report, to, wanted.Everything, &targeted, options)
			}
		}
		if err != nil {
			failed = append(failed, fmt.Errorf("writing the %s that PHPUnit was told to: %w", name, err))
		}
	}
	if wanted.GapsOnly {
		a.warn("the jsonl has more than the gaps, which are not written alone")
	}
	return errors.Join(failed...)
}

// wantedFormat gives the format of a report of PHPUnit. Its .cov is that of the project's php-code-coverage.
func wantedFormat(name, release string) (convert.Format, error) {
	format, err := convert.ParseFormat(name)
	if err == nil && format == convert.CodeCoverage {
		return convert.ReadBy(release)
	}
	return format, err
}
