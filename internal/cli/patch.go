package cli

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/hostfs"
	"github.com/stubbedev/phpkit/token"

	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/internal/git"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	flagDiff  = "diff"
	flagStrip = "strip"
	flagRoot  = "root"

	standardInput = "-"
)

// patch are the flags for what changed, by a diff.
type patch struct {
	diff, root string
	strip      int
}

func (p *patch) flags(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&p.diff, flagDiff, "", "a unified `diff` up to the files as they are now, or - for standard input")
	flags.IntVar(&p.strip, flagStrip, 1, "how many directories to take off the `paths` of the diff, as patch -p does")
	flags.StringVar(&p.root, flagRoot, "", "the `directory` that paths of changed files are relative to (default: the current one)")
}

func (a *App) from(root string) string {
	if root == "" {
		return a.Dir
	}
	return a.absolute(root)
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

func (a *App) diffed(c *patch) (touched.Set, error) {
	diff, err := a.input(c.diff)
	if err != nil {
		return touched.Set{}, err
	}
	return touched.Diff(string(diff), c.strip, a.from(c.root), readText)
}

// since gives what changed since the first revision parted from the second, or from the files as
// they are now, with those that Git does not know yet, in the repository that a directory is in.
func since(ctx context.Context, dir string, revisions []string) (touched.Set, error) {
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return touched.Set{}, err
	}
	r, err := git.Open(ctx, dir)
	if err != nil {
		return touched.Set{}, err
	}
	var unknown []string
	var failed error
	var listing sync.WaitGroup
	if len(revisions) == 1 {
		listing.Go(func() { unknown, failed = r.Unknown(ctx) })
	}
	diff, err := r.Patch(ctx, revisions...)
	listing.Wait()
	if err := cmp.Or(err, failed); err != nil {
		return touched.Set{}, err
	}
	set, err := touched.Diff(diff, 1, r.Dir, readText)
	if err != nil {
		return set, err
	}
	for _, path := range unknown {
		src, err := readText(path)
		if err != nil {
			return set, err
		}
		set.Add(path, src)
	}
	return set, nil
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
func (a *App) measured(in *chosen, of report.Header) (*workspace.Reading, error) {
	if _, err := a.measuredLayout(in, of); err != nil {
		return nil, err
	}
	return a.open(in)
}

// measuredLayout is measured for a command that may not need the code. It has the flags say what the report does. They do
// not name the PHP where that is the one of the project, so that the project is the same as that of other commands.
func (a *App) measuredLayout(in *chosen, of report.Header) (workspace.Layout, error) {
	// The topmost directory of another system is not one here.
	if root, relative := of.Base.Directory(); in.dir == "" && relative && filepath.IsAbs(root) && hostfs.IsDir(a.Host.FS, root) {
		in.dir = root
	}
	layout, err := a.read(in)
	if err != nil || in.options.PHPVersion != "" {
		return layout, err
	}
	version, err := token.ParseVersion(of.Generator.PHP)
	if err != nil || version == layout.Version {
		return layout, err
	}
	in.options.PHPVersion = of.Generator.PHP
	return a.read(in)
}

// ran gives the directory that the tests of a report ran in, which the paths that it was told to measure are relative to.
func (a *App) ran(by *patch, of report.Header) string {
	if root, relative := of.Base.Directory(); by.root == "" && relative {
		return root
	}
	return a.from(by.root)
}
