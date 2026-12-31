package cli

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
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
	flagDiff  = "diff"
	flagStrip = "strip"
	flagBase  = "base"
	flagHead  = "head"
	flagDepth = "depth"
	flagPath  = "path"

	formatMarkdown = "markdown"

	standardInput = "-"
)

// changed are the flags for which change a command is about.
type changed struct {
	diff  string
	strip int
	of    change.Revisions
}

const changedText = `The change is what git has as different between the files on disk and the last commit,
or the commit where they went apart from --base. New files are part of it unless git
ignores them. With --head it is that of another commit, which is not checked out. With
--diff it is a unified diff that leads to the files on disk.`

func (c *changed) flags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&c.diff, flagDiff, "", "take the change from this `file` with a unified diff, or from standard input as -")
	flags.IntVar(&c.strip, flagStrip, 1, "how many directories to take off the paths of the diff")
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
	s := &sides{dir: dir}
	if of.diff == "" {
		s.Change, err = change.FromGit(ctx, a.Host.FS, dir, of.of)
	} else {
		var text []byte
		if text, err = a.input(of.diff); err == nil {
			s.Change, err = change.FromDiff(a.Host.FS, string(text), of.strip, dir)
		}
	}
	if err != nil {
		return nil, err
	}
	open := func(version *change.Change, told bool) (*workspace.Opened, error) {
		if err := c.options.Check(); err != nil {
			return nil, err
		}
		host := a.Host
		host.FS = version.Before()
		if told {
			host.FS = version.After()
		}
		l, err := workspace.Read(host, dir, c.options)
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
	return s, nil
}

func (a *App) input(path string) ([]byte, error) {
	if path == standardInput {
		return io.ReadAll(a.Stdin)
	}
	return os.ReadFile(a.absolute(path))
}

// inProject gives a filter for paths below the project by the files and directories that a flag names.
func (a *App) inProject(dir string, paths []string) (func(path string) bool, error) {
	in, err := a.real(paths)
	return func(path string) bool { return in.has(filepath.Join(dir, filepath.FromSlash(path))) }, err
}

// real gives the paths of files that may be gone by now, below the directory as git and a project name it.
func (a *App) real(paths []string) (scope, error) {
	dir, err := filepath.EvalSymlinks(a.Dir)
	if err != nil {
		return nil, err
	}
	in := make(scope, len(paths))
	for i, path := range paths {
		if in[i] = filepath.Clean(path); !filepath.IsAbs(path) {
			in[i] = filepath.Join(dir, path)
		}
	}
	return in, nil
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
