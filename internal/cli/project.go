package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/analyzer"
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
	flags.VarP(maybe[uint8]{&c.options.Level, level}, "level", "l", "the PHPStan `level`, 0 to 10 or max (default: that of the project)")
	optional := func(to **bool, name, usage string) {
		flags.Var(maybe[bool]{to, strconv.ParseBool}, name, usage)
		flags.Lookup(name).NoOptDefVal = strconv.FormatBool(true)
	}
	optional(&c.options.Strict, "strict", "add the rules of phpstan-strict-rules")
	optional(&c.options.Psalm, "psalm", "add the rules that only Psalm has")
	flags.BoolVar(&c.options.Proof, "proof", false, "add the rules that ask for a proof that nothing fails")
	flags.BoolVar(&c.options.OwnSettings, "no-config", false, "leave phpstan.neon and psalm.xml unread")
}

const highestLevel = "max"

func level(text string) (uint8, error) {
	if text == highestLevel {
		return uint8(analyzer.MaxLevel), nil
	}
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

// at gives the directory of the project that the flags are about.
func (a *App) at(c *chosen) (string, error) {
	if err := c.options.Check(); err != nil {
		return "", err
	}
	return a.directory(c.dir)
}

// read reads the configuration of the project that the flags are about.
func (a *App) read(c *chosen) (workspace.Layout, error) {
	dir, err := a.at(c)
	if err != nil {
		return workspace.Layout{}, err
	}
	return workspace.Read(a.Host, dir, c.options)
}

// open reads the project that the flags are about, with its code. It goes on from what is kept for who asks for uses, and
// is good until the command is done, as what it gives may refer to that.
func (a *App) open(c *chosen) (*workspace.Reading, error) {
	read, err := a.goOn(c, (*workspace.Keeper).Read)
	if err != nil {
		return nil, err
	}
	a.unfollowed(&read.Layout)
	return read, nil
}

// openFound is open for who knows what is found in the project, which it goes on from, and told what is not followed.
func (a *App) openFound(c *chosen) (*workspace.Reading, error) {
	return a.goOn(c, (*workspace.Keeper).Found)
}

func (a *App) goOn(c *chosen, kept func(*workspace.Keeper, composer.Host, string, workspace.Options) (*workspace.Reading, error)) (*workspace.Reading, error) {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return nil, err
	}
	var read *workspace.Reading
	if keeper == nil {
		read, err = workspace.ReadAnew(a.Host, dir, c.options)
	} else {
		read, err = kept(keeper, a.Host, dir, c.options)
	}
	if err != nil {
		return nil, err
	}
	a.after = append(a.after, read.Close)
	return read, nil
}

// known gives the project that the flags are about to who asks what uses what in it. What of it was
// kept and did not change is not read again.
func (a *App) known(ctx context.Context, c *chosen, use func(*workspace.Known) error) error {
	keeper, dir, err := a.keeper(c)
	if err != nil {
		return err
	}
	if keeper == nil {
		project, err := a.open(c)
		if err != nil {
			return err
		}
		return use(project.Known(project.Graph()))
	}
	project, err := keeper.Uses(a.Host, dir, c.options)
	if err != nil {
		return err
	}
	a.unfollowed(&project.Layout)
	if err := use(project.Known); err != nil {
		return errors.Join(err, project.Close())
	}
	return errors.Join(a.keeping(ctx, project.Keep(ctx)), project.Close())
}

// keeper gives what keeps projects, or nothing where there is no place for them, and the directory of the project that
// the flags are about.
func (a *App) keeper(c *chosen) (*workspace.Keeper, string, error) {
	dir, err := a.at(c)
	if err != nil {
		return nil, "", err
	}
	keeper, err := a.keeps()
	return keeper, dir, err
}

// keeps gives what keeps projects, or nothing where there is no place for them.
func (a *App) keeps() (*workspace.Keeper, error) {
	if a.Cache == "" {
		return nil, nil
	}
	return workspace.NewKeeper(filepath.Join(a.Cache, name, "projects"))
}

// keeping tells what kept a project from being kept, which is no error of a command that has done its work.
func (a *App) keeping(ctx context.Context, err error) error {
	if err != nil && ctx.Err() == nil {
		a.warn("the project is read anew each time: " + err.Error())
	}
	return ctx.Err()
}

// unfollowed tells what of the configuration of a project is not followed.
func (a *App) unfollowed(l *workspace.Layout) {
	for _, part := range l.Unfollowed() {
		a.warn(part)
	}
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

// counted gives a number with its word.
func counted(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return strconv.Itoa(n) + " " + word
}
