package cli

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/internal/ui"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	flagBase  = "base"
	flagHead  = "head"
	flagDepth = "depth"
	flagPath  = "path"

	formatMarkdown = "markdown"
)

// changed are the flags for which change a command is about.
type changed struct {
	patch
	of change.Revisions
}

// reviewedDepth is how many uses are followed for who wants to read what a change reaches.
const reviewedDepth uint = 2

func depthFlag(cmd *cobra.Command, depth *uint) {
	cmd.Flags().UintVar(depth, flagDepth, *depth, "how many uses to follow one after the other, or 0 for any `number`")
}

const changedText = `The change is what git has as different between the files on disk and the last commit,
or the commit where they went apart from --base. New files are part of it unless git
ignores them. With --head it is that of another commit, which is not checked out. With
--diff it is a unified diff that leads to the files on disk.`

func (c *changed) flags(cmd *cobra.Command) {
	c.patch.flags(cmd)
	flags := cmd.Flags()
	flags.StringVar(&c.of.Base, flagBase, "", "take what changed since this `revision` of git")
	flags.StringVar(&c.of.Head, flagHead, "", "take this `revision` of git in place of the files on disk")
	cmd.MarkFlagsMutuallyExclusive(flagDiff, flagBase)
	cmd.MarkFlagsMutuallyExclusive(flagDiff, flagHead)
}

func (c *changed) given() bool { return c.diff != "" || c.of != (change.Revisions{}) }

// sides are a project before and after a change. Each is read once it is asked for, and goes on from what is kept of the
// project where that is possible. Both may be asked for at once.
type sides struct {
	*change.Change
	dir           string
	Before, After func() (*workspace.Opened, error)

	// versions is nil where nothing is kept.
	versions *workspace.Versions
	// disk is the side after the change if it is the project on disk.
	disk *workspace.Reading
	// onDisk gives the project on disk, which is read while it is not yet known what changed.
	onDisk  func() (*workspace.Reading, error)
	version func(files fs.FS) (*workspace.Reading, error)
	// unfollowed tells what of the configuration of the side after the change is not followed.
	unfollowed func(*workspace.Layout)
	reading    sync.WaitGroup
	lock       sync.Mutex
	// read are the sides that were asked for.
	read []*workspace.Reading
}

// between gives the project of the flags on both sides of a change, and keeps it once it was used.
func (a *App) between(ctx context.Context, c *chosen, of *changed, use func(*sides) error) error {
	dir, err := a.at(c)
	if err != nil {
		return err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	s, err := a.sides(ctx, dir, c.options)
	if err != nil {
		return err
	}
	if of.of.Head == "" {
		s.ahead()
	}
	var between *change.Change
	if of.diff == "" {
		between, err = change.FromGit(ctx, a.Host.FS, dir, of.of, nil)
	} else {
		between, err = a.patched(&of.patch)
	}
	if err != nil {
		return err
	}
	s.around(between)
	used := use(s)
	if used == nil || errors.Is(used, errFound) {
		used = errors.Join(used, a.keep(ctx, s))
	}
	return used
}

// keep keeps the project on disk once both sides were used.
func (a *App) keep(ctx context.Context, s *sides) error {
	if s.versions == nil {
		return nil
	}
	return errors.Join(s.closeOthers(), a.keeping(ctx, s.versions.Keep(ctx, s.disk)))
}

// Close ends the use of both sides.
func (s *sides) Close() error {
	s.reading.Wait()
	failed := s.closeOthers()
	if s.disk != nil {
		failed = errors.Join(failed, s.disk.Close())
	}
	if s.versions != nil {
		failed = errors.Join(failed, s.versions.Close())
	}
	return failed
}

// closeOthers ends the use of all but the project on disk.
func (s *sides) closeOthers() error {
	var failed []error
	for _, read := range s.read {
		if read != s.disk {
			failed = append(failed, read.Close())
		}
	}
	return errors.Join(failed...)
}

// around gives the project in a directory on both sides of a change, until the command is done.
func (a *App) around(ctx context.Context, dir string, options workspace.Options, between *change.Change) (*sides, error) {
	s, err := a.sides(ctx, dir, options)
	if err != nil {
		return nil, err
	}
	s.around(between)
	return s, nil
}

// sides gives the project in a directory for a change that is not known yet, until the command is done.
func (a *App) sides(ctx context.Context, dir string, options workspace.Options) (*sides, error) {
	keeper, err := a.keeps()
	if err != nil {
		return nil, err
	}
	s := &sides{dir: dir}
	version := func(files fs.FS) (*workspace.Reading, error) {
		host := a.Host
		host.FS = files
		return workspace.ReadAnew(host, dir, options)
	}
	if keeper != nil {
		if s.versions, err = keeper.Versions(ctx, a.Host, dir, options); err != nil {
			return nil, err
		}
		version = s.versions.Read
	}
	s.version = func(files fs.FS) (*workspace.Reading, error) {
		reading, err := version(files)
		if err != nil {
			return nil, err
		}
		s.lock.Lock()
		defer s.lock.Unlock()
		s.read = append(s.read, reading)
		return reading, nil
	}
	s.onDisk = sync.OnceValues(func() (*workspace.Reading, error) { return s.version(a.Host.FS) })
	s.unfollowed = a.unfollowed
	a.after = append(a.after, s.Close)
	return s, nil
}

// ahead begins to read the project on disk.
func (s *sides) ahead() {
	s.reading.Go(func() { _, _ = s.onDisk() })
}

// around tells the change, after which both sides may be asked for.
func (s *sides) around(between *change.Change) {
	s.Change = between
	s.Before = sync.OnceValues(func() (*workspace.Opened, error) {
		reading, err := s.version(between.Before())
		if err != nil {
			return nil, err
		}
		return reading.Opened, nil
	})
	s.After = sync.OnceValues(func() (*workspace.Opened, error) {
		if !between.OnDisk() {
			reading, err := s.version(between.After())
			if err != nil {
				return nil, err
			}
			s.unfollowed(&reading.Layout)
			return reading.Opened, nil
		}
		reading, err := s.onDisk()
		if err != nil {
			return nil, err
		}
		s.disk = reading
		s.unfollowed(&reading.Layout)
		return reading.Opened, nil
	})
}

func (a *App) patched(by *patch) (*change.Change, error) {
	text, err := a.input(by.diff)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(a.from(by.root))
	if err != nil {
		return nil, err
	}
	return change.FromDiff(a.Host.FS, string(text), by.strip, root)
}

// inProject gives a filter for paths below the project by the files and directories that a flag names.
func (a *App) inProject(dir string, paths []string) (func(path string) bool, error) {
	in, err := a.below(paths)
	return func(path string) bool { return len(paths) == 0 || in(filepath.Join(dir, filepath.FromSlash(path))) }, err
}

// below tells of files that may be gone by now, by the directory as git and a project name it.
func (a *App) below(paths []string) (func(path string) bool, error) {
	dir, err := filepath.EvalSymlinks(a.Dir)
	return change.Below(dir, paths), err
}

// known gives an error for a format that a command does not have.
func known(format string, formats []string) error {
	if !slices.Contains(formats, format) {
		return fmt.Errorf("no such format: %q, only %s", format, strings.Join(formats, ", "))
	}
	return nil
}

func formatFlag(cmd *cobra.Command, to *string, formats []string) {
	*to = formats[0]
	cmd.Flags().StringVarP(to, flagFormat, "f", formats[0], "how to report: "+strings.Join(formats, ", "))
	complete(cmd, flagFormat, formats)
}

func asJSON(out io.Writer, value any) error {
	if err := json.MarshalWrite(out, value); err != nil {
		return err
	}
	_, err := io.WriteString(out, "\n")
	return err
}

func (a *App) heading(out io.Writer, text string) {
	fmt.Fprintln(out, a.out.Paint(text+":", ui.Bold, ui.Yellow))
}
