package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/coverage/change"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	flagDiff  = "diff"
	flagStrip = "strip"
	flagBase  = "base"

	standardInput = "-"
)

// changed are the flags for what changed, by a diff.
type changed struct {
	diff, base string
	strip      int
}

func (c *changed) flags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&c.diff, flagDiff, "", "a unified `diff` up to the files as they are now, or - for standard input")
	flags.IntVar(&c.strip, flagStrip, 1, "how many directories to take off the `paths` of the diff, as patch -p does")
	flags.StringVar(&c.base, flagBase, "", "the `directory` that paths of changed files are relative to (default: the current one)")
}

func (a *App) from(base string) string {
	if base == "" {
		return a.Dir
	}
	return a.absolute(base)
}

func (a *App) input(path string) ([]byte, error) {
	if path == standardInput {
		return io.ReadAll(a.Stdin)
	}
	return os.ReadFile(a.absolute(path))
}

func readText(path string) (string, error) {
	src, err := os.ReadFile(path) //nolint:gosec // The user names the files, or the diff does.
	return string(src), err
}

func (a *App) diffed(c *changed) (change.Set, error) {
	diff, err := a.input(c.diff)
	if err != nil {
		return change.Set{}, err
	}
	return change.Diff(string(diff), c.strip, a.from(c.base), readText)
}

// since gives what changed since the first revision parted from the second, or from the files as
// they are now, with those that Git does not know yet.
func (a *App) since(ctx context.Context, revisions []string) (change.Set, error) {
	top, err := a.git(ctx, "rev-parse", "--show-toplevel")
	if err != nil {
		return change.Set{}, err
	}
	base := filepath.FromSlash(strings.TrimSuffix(top, "\n"))
	args := []string{"diff", "--merge-base", "--unified=0", "--no-color", "--no-ext-diff", "--no-textconv", "--src-prefix=a/", "--dst-prefix=b/", "--find-renames", "--end-of-options"}
	diff, err := a.git(ctx, append(append(args, revisions...), "--")...)
	if err != nil {
		return change.Set{}, err
	}
	set, err := change.Diff(diff, 1, base, readText)
	if err != nil || len(revisions) > 1 {
		return set, err
	}
	unknown, err := a.git(ctx, "-C", base, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return set, err
	}
	for path := range strings.SplitSeq(strings.TrimSuffix(unknown, "\x00"), "\x00") {
		if path == "" {
			continue
		}
		path = filepath.Join(base, filepath.FromSlash(path))
		src, err := readText(path)
		if err != nil {
			return set, err
		}
		set.Add(path, src)
	}
	return set, nil
}

func (a *App) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // Arguments are never read as options after --end-of-options.
	var out, failed bytes.Buffer
	cmd.Dir, cmd.Stdout, cmd.Stderr = a.Dir, &out, &failed
	if err := cmd.Run(); err != nil {
		if _, ended := errors.AsType[*exec.ExitError](err); ended && failed.Len() > 0 {
			err = errors.New(strings.TrimSpace(failed.String()))
		}
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return out.String(), nil
}

// entries gives the files and lines that are named, of which @list stands for the lines of a file.
func (a *App) entries(given []string) (all []string, err error) {
	for _, entry := range given {
		list, is := strings.CutPrefix(entry, "@")
		if !is {
			all = append(all, entry)
			continue
		}
		text, err := a.input(list)
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(text)) {
			if line = strings.TrimSpace(line); line != "" {
				all = append(all, line)
			}
		}
	}
	return all, nil
}

// measured opens the project that a report is of, for the PHP that it ran on.
func (a *App) measured(in *chosen, of report.Header) (*workspace.Opened, error) {
	root, relative := of.Base.Root()
	if root = report.Bytes(root); in.dir == "" && relative && hostfs.IsDir(a.Host.FS, root) {
		in.dir = root
	}
	if in.options.PHPVersion == "" {
		in.options.PHPVersion = of.Generator.PHP
	}
	return a.open(in)
}

// selection finds the paths that a run was told to measure, which are relative to where it ran.
func (a *App) selection(by *changed, of report.Header, resolve func(string) (string, error)) report.Selection {
	ran := a.from(by.base)
	if root, relative := of.Base.Root(); by.base == "" && relative {
		ran = report.Bytes(root)
	}
	return report.Selection{Resolve: func(path string) (string, error) {
		if !filepath.IsAbs(path) {
			path = filepath.Join(ran, path)
		}
		return resolve(path)
	}}
}

// resolveGone gives the real path of what may not be there any more, by what of it still is.
func resolveGone(path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if dir := filepath.Dir(path); errors.Is(err, fs.ErrNotExist) && dir != path {
		if real, err = resolveGone(dir); err == nil {
			real = filepath.Join(real, filepath.Base(path))
		}
	}
	return real, err
}
