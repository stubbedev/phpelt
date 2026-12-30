package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/workspace"
)

// chosen are the flags for how a project is looked at.
type chosen struct {
	dir     string
	options workspace.Options
}

func (c *chosen) project(cmd *cobra.Command) {
	cmd.Flags().StringVarP(&c.dir, "dir", "d", "", "the `directory` of the project (default: the closest one above with a composer.json)")
	cmd.Flags().StringVar(&c.options.PHPVersion, "php", "", "the `version` of PHP that the code is for (default: that of the project)")
}

func (c *chosen) rules(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.VarP(maybe[uint8]{&c.options.Level, level}, "level", "l", "the PHPStan `level`, 0 to 10 (default: that of the project)")
	optional := func(to **bool, name, usage string) {
		flags.Var(maybe[bool]{to, strconv.ParseBool}, name, usage)
		flags.Lookup(name).NoOptDefVal = strconv.FormatBool(true)
	}
	optional(&c.options.Strict, "strict", "add the rules of phpstan-strict-rules")
	optional(&c.options.Psalm, "psalm", "add the rules that only Psalm has")
	flags.BoolVar(&c.options.Proof, "proof", false, "add the rules that ask for a proof that nothing fails")
	flags.BoolVar(&c.options.OwnSettings, "no-config", false, "leave phpstan.neon and psalm.xml unread")
}

func level(text string) (uint8, error) {
	n, err := strconv.ParseUint(text, 10, 8)
	return uint8(n), err
}

// maybe is a flag that is nothing until it is given.
type maybe[T any] struct {
	to    **T
	parse func(string) (T, error)
}

func (m maybe[T]) Set(text string) error {
	v, err := m.parse(text)
	if err == nil {
		*m.to = &v
	}
	return err
}

func (m maybe[T]) String() string {
	if m.to == nil || *m.to == nil {
		return ""
	}
	return fmt.Sprint(**m.to)
}

func (m maybe[T]) Type() string { return fmt.Sprintf("%T", *new(T)) }

// read reads the configuration of the project that the flags are about.
func (a *App) read(c *chosen) (workspace.Layout, error) {
	if err := c.options.Check(); err != nil {
		return workspace.Layout{}, err
	}
	dir, err := a.directory(c.dir)
	if err != nil {
		return workspace.Layout{}, err
	}
	return workspace.Read(a.Host, dir, c.options)
}

// open reads the project that the flags are about, with its code.
func (a *App) open(c *chosen) (*workspace.Opened, error) {
	l, err := a.read(c)
	if err != nil {
		return nil, err
	}
	for _, part := range l.Unfollowed() {
		a.warn(part)
	}
	return l.Open()
}

func (a *App) directory(given string) (string, error) {
	if given == "" {
		return a.closest()
	}
	dir := a.absolute(given)
	if !hostfs.IsDir(a.Host.FS, dir) {
		return "", fmt.Errorf("%s is no directory", given)
	}
	return dir, nil
}

// closest gives the first directory from the current one up with a composer.json, or the current.
func (a *App) closest() (string, error) {
	for dir, last := a.Dir, ""; dir != last; dir, last = filepath.Dir(dir), dir {
		_, err := fs.Stat(a.Host.FS, hostfs.Name(filepath.Join(dir, composer.ManifestName)))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	}
	return a.Dir, nil
}

func (a *App) absolute(path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(a.Dir, path)
	}
	return filepath.Clean(path)
}

// shown gives a path as the user would write it.
func (a *App) shown(path string) string {
	if relative, err := filepath.Rel(a.Dir, path); err == nil {
		return relative
	}
	return path
}

// scope are the files and directories that a command was given, or everything.
type scope []string

func (a *App) scope(args []string) (scope, error) {
	var in scope
	for _, arg := range args {
		path := a.absolute(arg)
		if _, err := fs.Stat(a.Host.FS, hostfs.Name(path)); err != nil {
			return nil, err
		}
		in = append(in, path)
	}
	return in, nil
}

func (in scope) has(path string) bool {
	return len(in) == 0 || slices.ContainsFunc(in, func(given string) bool {
		_, below := hostfs.Within(given, path)
		return below || given == path
	})
}

// each does something for each number below n on all processors, until the context is done.
func each(ctx context.Context, n int, do func(i int)) error {
	var next atomic.Int64
	var working sync.WaitGroup
	for range min(n, runtime.GOMAXPROCS(0)) {
		working.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= n {
					return
				}
				do(i)
			}
		})
	}
	working.Wait()
	return ctx.Err()
}

// write writes a file at once, so that nobody finds a part of it only. What is no regular file, as a
// pipe, is written to as it is.
func write(path string, to func(io.Writer) error) (err error) {
	was, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case !was.Mode().IsRegular():
		out, err := os.OpenFile(path, os.O_WRONLY, 0) //nolint:gosec // The user names the file.
		if err != nil {
			return err
		}
		return errors.Join(buffered(out, to), out.Close())
	default:
		if path, err = filepath.EvalSymlinks(path); err != nil {
			return err
		}
	}
	name := filepath.Join(filepath.Dir(path), "."+filepath.Base(path)+"."+strconv.FormatUint(rand.Uint64(), 36)) //nolint:gosec // The name has to be free, not secret.
	next, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o666)                                     //nolint:gosec // The umask decides who reads a new file.
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(name))
		}
	}()
	err = buffered(next, to)
	if err == nil && was != nil {
		err = next.Chmod(was.Mode().Perm())
	}
	if err = errors.Join(err, next.Close()); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// buffered writes with few calls to the system.
func buffered(out io.Writer, to func(io.Writer) error) error {
	const size = 1 << 16
	w := bufio.NewWriterSize(out, size)
	if err := to(w); err != nil {
		return err
	}
	return w.Flush()
}

// counted gives a number with its word.
func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}
