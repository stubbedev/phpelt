package rerun

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/stubbedev/phpkit/changes"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/run"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/internal/replace"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	parts       = "phpelt-rerun-*"
	mergedName  = "merged.json"
	reportMode  = 0o644
	reportDirs  = 0o755
	partOfTests = "%d.json"
)

// Run runs the commands without coverage until ctx is over, and tells whether all tests passed.
func (c Commands) Run(ctx context.Context, project *workspace.Opened, out io.Writer) (passed bool, err error) {
	passed = true
	for _, args := range c {
		cmd := exec.Command(args[0], args[1:]...) //nolint:gosec,noctx // The user runs the tests of the project, and Within ends them.
		cmd.Dir, cmd.Stdout, cmd.Stderr = project.Root.Dir, out, out
		ending, err := run.Within(ctx, cmd)
		if err != nil {
			return false, fmt.Errorf("running %s: %w", args[0], err)
		}
		passed = passed && ending.Code == 0
	}
	return passed, nil
}

// Measured is a run under coverage. It is to be closed.
type Measured struct {
	Passed bool
	dir    string
	report string
}

// Close takes the report of the run away.
func (m *Measured) Close() error { return os.RemoveAll(m.dir) }

// Measure is Run under coverage. It is run.Unmeasurable, with nothing run, where PHP does not measure.
func (c Commands) Measure(ctx context.Context, project *workspace.Opened, out io.Writer) (_ *Measured, err error) {
	dir, err := os.MkdirTemp("", parts)
	if err != nil {
		return nil, err
	}
	m := &Measured{Passed: true, dir: dir}
	defer func() {
		if err != nil {
			err = errors.Join(err, m.Close())
		}
	}()
	reports := make([]string, len(c))
	for i, args := range c {
		reports[i] = filepath.Join(dir, fmt.Sprintf(partOfTests, i))
		passed, err := measure(ctx, project, args, reports[i], out)
		if err != nil {
			return nil, err
		}
		m.Passed = m.Passed && passed
	}
	m.report = reports[0]
	if len(reports) > 1 {
		m.report = filepath.Join(dir, mergedName)
		err = reading(reports, func(all []report.Input) error {
			return writing(m.report, func(to io.Writer) error { return report.Merge(to, all...) })
		})
	}
	return m, err
}

func measure(ctx context.Context, project *workspace.Opened, args []string, to string, out io.Writer) (passed bool, err error) {
	ready, err := run.Tests{Commands: [][]string{args}, Dir: project.Root.Dir, Root: project.Root.Dir, Host: project.Root.Host}.Prepare(ctx)
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, ready.Close()) }()
	ending, err := ready.Within(ctx, run.Streams{Out: out, Err: out})
	if err != nil {
		return false, fmt.Errorf("running %s: %w", args[0], err)
	}
	return ending.Code == 0, writing(to, func(to io.Writer) error {
		_, err := ready.Report(ctx, to)
		return err
	})
}

func writing(path string, write func(io.Writer) error) error {
	to, err := os.Create(path) //nolint:gosec // The path is below a directory of the run.
	if err != nil {
		return err
	}
	return errors.Join(write(to), to.Close())
}

func reading(paths []string, use func([]report.Input) error) (err error) {
	inputs := make([]report.Input, len(paths))
	for i, path := range paths {
		from, err := os.Open(path) //nolint:gosec // The path is below a directory of the run.
		if err != nil {
			return err
		}
		defer func() { _ = from.Close() }()
		inputs[i] = report.Input{Name: filepath.Base(path), From: from}
	}
	return use(inputs)
}

// Replace has the report of the run of all tests stand at a path.
func (m *Measured) Replace(path string) error {
	return m.write(path, func(to io.Writer, now report.Input) error {
		_, err := io.Copy(to, now.From)
		return err
	})
}

// Before is the report of all tests before a change, and how to read it.
type Before struct {
	Header report.Header
	Read   func(use func(io.Reader) error) error
}

// Stitch lays the run of the tests that a change can reach over the report of all of them before that change, and has the
// result stand at a path. It is a report.Refusal, with the file as it was, where only a run of all tests tells.
func (m *Measured) Stitch(path string, before Before, project *workspace.Opened, of *change.Change) error {
	bounds, err := bound(before.Header, project, of)
	if err != nil {
		return err
	}
	return m.write(path, func(to io.Writer, now report.Input) error {
		return before.Read(func(was io.Reader) error {
			if _, err := report.Stitch(to, report.Input{Name: filepath.Base(path), From: was}, now, bounds); err != nil {
				return err
			}
			return bounds.Settle()
		})
	})
}

func (m *Measured) write(path string, write func(to io.Writer, now report.Input) error) error {
	if err := os.MkdirAll(filepath.Dir(path), reportDirs); err != nil { //nolint:gosec // The umask decides who reads a new directory.
		return err
	}
	return reading([]string{m.report}, func(now []report.Input) error {
		return replace.File(path, reportMode, func(to io.Writer) error { return write(to, now[0]) })
	})
}

func bound(header report.Header, project *workspace.Opened, of *change.Change) (*touched.Bounds, error) {
	opaque := make([]string, len(of.Unread))
	for i, unread := range of.Unread {
		opaque[i] = unread.Path
	}
	set := touched.Between(of.Files, opaque)
	code := touched.Code{Templates: project.Templates(), Tests: touched.Tests{}, Version: project.Version}
	var err error
	if code.Changes, err = changes.Of(set.Versions, code.Templates, code.Version); err != nil {
		return nil, err
	}
	if err := project.Tests(func(_ tests.Runner, found tests.Table) { code.Tests.Add(found) }); err != nil {
		return nil, err
	}
	selection := report.SelectionBelow(project.Root.Dir)
	digest := func(path string) (d report.Digest, there bool, err error) {
		src, err := hostfs.ReadString(project.Root.Host.FS, path)
		if errors.Is(err, fs.ErrNotExist) {
			return d, false, nil
		}
		return report.DigestOf([]byte(src)), err == nil, err
	}
	return set.Bound(code, touched.Run{Header: header, Selection: selection}, digest, func(string) bool { return false })
}
