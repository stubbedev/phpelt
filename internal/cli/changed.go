package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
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

// sides are a project before and after a change. Each is read once it is asked for.
type sides struct {
	*change.Change
	dir           string
	Before, After func() (*workspace.Opened, error)
}

// sides reads a change, and gives the project of the flags on both sides of it.
func (a *App) sides(ctx context.Context, c *chosen, of *changed) (*sides, error) {
	dir, err := a.directory(c.dir)
	if err != nil {
		return nil, err
	}
	if dir, err = filepath.EvalSymlinks(dir); err != nil {
		return nil, err
	}
	var between *change.Change
	if of.diff == "" {
		between, err = change.FromGit(ctx, a.Host.FS, dir, of.of, nil)
	} else {
		between, err = a.patched(&of.patch)
	}
	if err != nil {
		return nil, err
	}
	return a.around(dir, c.options, between), nil
}

// around gives the project in a directory on both sides of a change.
func (a *App) around(dir string, options workspace.Options, between *change.Change) *sides {
	s := &sides{Change: between, dir: dir}
	open := func(version *change.Change, told bool) (*workspace.Opened, error) {
		if err := options.Check(); err != nil {
			return nil, err
		}
		host := a.Host
		host.FS = version.Before()
		if told {
			host.FS = version.After()
		}
		l, err := workspace.Read(host, dir, options)
		if err != nil {
			return nil, err
		}
		if told {
			for _, part := range l.Unfollowed() {
				a.warn(part)
			}
		}
		return l.Open()
	}
	s.Before = sync.OnceValues(func() (*workspace.Opened, error) { return open(s.Change, false) })
	s.After = sync.OnceValues(func() (*workspace.Opened, error) { return open(s.Change, true) })
	return s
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
