package cli

import (
	"errors"
	"fmt"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/indexed"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/workspace"
)

// indexed lends use a report by its index, and names it in what goes wrong.
func (a *App) indexed(path string, use func(from *report.Index) error) error {
	if err := a.usingIndex(path, indexed.Open, func(from *indexed.Report) error { return use(from.Index) }); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// ofRun lends use the index of what ran in a report, with the files on disk that it may be of.
func (a *App) ofRun(path string, s *sides, use func(from *report.Index, disk impact.Disk) error) error {
	return a.usingIndex(path, indexed.OpenRun, func(from *indexed.Report) error {
		return from.Compared(a.Host, s.dir, s.Change, func(disk impact.Disk) error { return use(from.Index, disk) })
	})
}

func (a *App) usingIndex(path string, open func(composer.Host, *workspace.Keeper, string) (*indexed.Report, error), use func(from *indexed.Report) error) error {
	keeper, err := a.keeps()
	if err != nil {
		return err
	}
	from, err := open(a.Host, keeper, a.absolute(path))
	if err != nil {
		return err
	}
	// What was found refers to the index until it is told.
	a.after = append(a.after, from.Close)
	err = use(from)
	if unkept := from.Unkept(); unkept != nil {
		a.warn("the report is read anew each time: " + unkept.Error())
	}
	return errors.Join(err, from.Unwritten())
}
