package cli

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/check"
	"github.com/stubbedev/phpelt/coverage/gate"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/coverage/run"
	"github.com/stubbedev/phpelt/coverage/touched"
	"github.com/stubbedev/phpelt/workspace"
)

// checking are the flags of a check.
type checking struct {
	chosen
	base, format, state string
	ignored, settings   []string
	depth               int
	all                 bool
	command             []string
}

func (a *App) coverageCheckCmd() *cobra.Command {
	c := checking{format: gate.Text.String(), depth: 1}
	cmd := &cobra.Command{
		Use:   "check [flags] [-- <command>...]",
		Short: "Run the tests that what changed since the last check reaches, and gate the change",
		Long: `Check the code as it is on disk, in one command for the hook of an editor or an agent:
find what changed since the last check, run the tests that this can reach, lay them over
the report of the last check, and tell what the change leaves untested as coverage gate
does. Where nothing changed, the last answer is given again and no PHP starts.

The first check runs every test, and so does one where the last report does not tell
which tests a change reaches, or where other packages, another PHP or other settings are
there, as in .env or an INI file; it says why. Of other files that git ignores, databases
and services it does not know: run every test after those change with --all.

What is gated is what changed since the branch went apart from its upstream, or from the
default branch where that is its own, or from --base.

When a test fails, the check ends there, and the next one looks at the same change again.
Without the extension opcov the same tests run, and the change is listed with what uses it.

Tests run with the runners that the project has. A <command> is run in their place where
every test has to run, from the directory of the project. For some of them its PHP, the
options of that and its phpunit.xml are used, and nothing else of it.

What is known of the last check is in the cache directory of the user, or in --state.

The exit code is 0 when nothing is left open, 1 when something is or a test fails, 2 when
the check could not do its work, and 3 when the tests pass and coverage was not checked,
or not of all that changed.`,
		Example: "  phpelt coverage check\n  phpelt coverage check --base origin/main --ignore docs\n  phpelt coverage check -- vendor/bin/pest --parallel",
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.ArgsLenAtDash() != 0 && len(args) > 0 {
				return fmt.Errorf("%q is not after --, as the command that runs every test has to be", args[0])
			}
			c.command = args
			return a.check(cmd.Context(), &c)
		},
	}
	flags := cmd.Flags()
	c.project(cmd)
	flags.StringVar(&c.base, flagBase, "", "gate what changed since this `revision` of git (default: where the branch began)")
	flags.IntVar(&c.depth, flagDepth, c.depth, "how many `uses` to follow from a changed member, or 0 to gate only what changed")
	flags.StringArrayVar(&c.ignored, "ignore", nil, "a file or `directory` that no test depends on, which may be given again")
	flags.StringArrayVar(&c.settings, "define", nil, "a `setting` for every PHP of the run, as name=value, which may be given again")
	flags.StringVar(&c.state, "state", "", "keep what is known of the last check in this `directory`")
	flags.BoolVar(&c.all, "all", false, "run every test")
	flags.StringVarP(&c.format, flagFormat, "f", c.format, "how to report: "+strings.Join(gate.Formats(), ", "))
	complete(cmd, flagFormat, gate.Formats())
	return cmd
}

func (a *App) check(ctx context.Context, c *checking) (err error) {
	k := &checker{App: a, checking: c}
	if k.told, err = gate.ParseFormat(c.format); err != nil {
		return fmt.Errorf("%w, only %s", err, strings.Join(gate.Formats(), ", "))
	}
	if c.depth < 0 {
		return fmt.Errorf("--%s takes a number from 0, not %d", flagDepth, c.depth)
	}
	dir, err := a.directory(c.dir)
	if err != nil {
		return err
	}
	if c.dir, err = filepath.EvalSymlinks(dir); err != nil {
		return err
	}
	if k.ignores, err = a.below(c.ignored); err != nil {
		return err
	}
	for i, path := range c.ignored {
		c.ignored[i] = a.absolute(path)
	}
	kept, err := a.kept(c)
	if err != nil {
		return err
	}
	k.store, err = check.Open(ctx.Done(), kept, func() { a.warn("another check of this project runs, which is waited for") })
	if err != nil {
		return err
	}
	failed := k.run(ctx)
	if k.compared != nil {
		failed = errors.Join(failed, a.keep(ctx, k.compared), k.compared.Close())
	}
	if k.alone != nil {
		failed = errors.Join(failed, k.alone.Close())
	}
	return errors.Join(failed, k.store.Close())
}

// kept gives the directory for the state of a project.
func (a *App) kept(c *checking) (string, error) {
	if c.state != "" {
		return a.absolute(c.state), nil
	}
	if a.Cache == "" {
		return "", errors.New("the user has no cache directory: name one with --state")
	}
	of := sha256.Sum256([]byte(c.dir))
	return filepath.Join(a.Cache, name, "check", filepath.Base(c.dir)+"-"+hex.EncodeToString(of[:8])), nil
}

// checker is one check of a project, which has the state for itself.
type checker struct {
	*App
	*checking
	told    gate.Format
	store   *check.Store
	ignores func(path string) bool
	now     *change.Tree
	opened  func() (*workspace.Opened, error)
	last    *check.State
	// compared are the last checked version of the project and this one, to which what is selected may refer.
	compared *sides
	// alone is the project where it was read without a change.
	alone *workspace.Reading
	// touched are the files that opening the project asked for, with whether that was for their text.
	touched map[string]bool
	means   run.Means
	// installed is the digest of the list of packages.
	installed string
	// against has what the change is gated against.
	against, parted string
}

// every is why every test has to run.
type every string

// some are the tests that a change reaches, with what a report of these is laid over the last one by.
type some struct {
	selection *impact.Selection
	plan      *impact.Plan
	bounds    *touched.Bounds
}

func (k *checker) run(ctx context.Context) (err error) {
	if k.now, err = change.Take(ctx, k.Host.FS, k.dir); err != nil {
		return err
	}
	if k.against, k.parted, err = k.now.Parted(ctx, k.base); err != nil {
		return err
	}
	if k.installed, err = k.packages(); err != nil {
		return err
	}
	common, err := k.tests(nil)
	if err != nil {
		return err
	}
	if k.means, err = common.Means(); err != nil {
		return err
	}
	k.opened = sync.OnceValues(k.open)
	last, err := k.store.Load()
	k.last = last
	why := k.anew(last, err)
	if why == "" {
		var same bool
		if same, why, err = k.unchanged(ctx, last); err != nil {
			return err
		}
		if same {
			return k.again(ctx, last)
		}
	}
	next := &check.State{Means: k.means, Installed: k.installed, Ignored: k.ignored, Passed: k.now.Snapshot}
	var reached *some
	if why == "" {
		next.Measured = last.Measured
		if reached, why, err = k.reached(ctx, last); err != nil {
			return err
		}
	}
	if reached != nil {
		k.sayReached(reached)
		if len(reached.plan.Commands) == 0 {
			if err := k.mark(ctx, next, nil); err != nil {
				return err
			}
			if _, why, err = k.unchanged(ctx, last); err != nil {
				return err
			}
			if why != "" {
				k.sayEvery(why)
				return k.runEvery(ctx, next)
			}
			if last.Uncovered {
				return k.uncovered(ctx, next)
			}
			next.Measured = &check.Measured{Report: last.Measured.Report, Of: next.Passed}
			return k.passed(ctx, next)
		}
		if why, err = k.runReached(ctx, next, reached); err != nil || why == "" {
			return err
		}
	}
	k.sayEvery(why)
	return k.runEvery(ctx, next)
}

// open gives the project on disk and notes what that asked of the disk.
func (k *checker) open() (*workspace.Opened, error) {
	read, err := k.read()
	if err != nil {
		return nil, err
	}
	// The settings of the runners are only read when they are asked for.
	if _, err := impact.Caches(read.Opened); err != nil {
		return nil, err
	}
	k.touched = map[string]bool{}
	for path, text := range read.Asked() {
		k.touched[strings.Clone(path)] = k.touched[path] || text
	}
	return read.Opened, nil
}

// read gives the project on disk, which is that after the change where one is looked at.
func (k *checker) read() (*workspace.Reading, error) {
	if k.compared != nil {
		_, err := k.compared.After()
		return k.compared.disk, err
	}
	keeper, err := k.keeps()
	if err != nil {
		return nil, err
	}
	if keeper == nil {
		k.alone, err = workspace.ReadAnew(k.Host, k.dir, k.options)
	} else {
		k.alone, err = keeper.Read(k.Host, k.dir, k.options)
	}
	if err != nil {
		return nil, err
	}
	k.unfollowed(&k.alone.Layout)
	return k.alone, nil
}

// mark notes in a state what else the tests are set up by than what git tells of, before they run. Further are
// files that PHP read.
func (k *checker) mark(ctx context.Context, next *check.State, further []string) error {
	project, err := k.opened()
	if err != nil {
		return err
	}
	if next.Caches, err = impact.Caches(project); err != nil {
		return err
	}
	seen, err := k.now.Seen(ctx)
	if err != nil {
		return err
	}
	files := map[string]bool{}
	add := func(path string, read bool) {
		if _, is := seen[path]; !is && !project.Autoload.Vendored(path) && !hostfs.IsDir(k.Host.FS, path) {
			files[path] = files[path] || read
		}
	}
	for path, read := range k.touched {
		add(path, read)
	}
	for _, path := range further {
		add(path, true)
	}
	if k.last != nil {
		for path, read := range k.last.Unseen.Asked() {
			add(path, read)
		}
	}
	next.Unseen, err = check.Mark(k.Host.FS, k.dir, project.Environment(), files)
	return err
}

// packages gives the digest of what Composer lists as installed, or nothing where there is no such list.
func (k *checker) packages() (string, error) {
	layout, err := composer.Locate(k.Host, k.dir)
	if errors.Is(err, composer.ErrNoManifest) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	list, err := hostfs.ReadFile(k.Host.FS, layout.Installed())
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	of := sha256.Sum256(list)
	return hex.EncodeToString(of[:]), err
}

// anew gives why the last check tells nothing of this one, if so.
func (k *checker) anew(last *check.State, unread error) every {
	switch {
	case unread != nil:
		return every(unread.Error())
	case last == nil:
		return "no check of the project passed before"
	case k.all:
		return "--all asks for it"
	case len(k.means.Differs(last.Means)) > 0:
		return every("the tests run in another way than at the last check: " + strings.Join(k.means.Differs(last.Means), ", "))
	case last.Installed != k.installed:
		return "other packages are installed than at the last check"
	}
	if i := slices.IndexFunc(last.Ignored, func(path string) bool { return !slices.Contains(k.ignored, path) }); i >= 0 {
		return every(last.Ignored[i] + " was ignored at the last check and is not now")
	}
	return ""
}

// unchanged tells whether the code is what the last check passed.
func (k *checker) unchanged(ctx context.Context, last *check.State) (same bool, why every, err error) {
	since, why, err := k.since(ctx, last.Passed)
	if err != nil || why != "" {
		return false, why, err
	}
	if why, err := k.unseen(last, since); err != nil || why != "" {
		return false, why, err
	}
	ignored := k.reachesNone(last)
	return !slices.ContainsFunc(since.Paths(), func(path string) bool { return !ignored(path) }), "", nil
}

// unseen gives why every test has to run where a file is not as it was that git does not tell of.
func (k *checker) unseen(last *check.State, since *change.Change) (every, error) {
	paths, err := last.Unseen.Differ(k.Host.FS, k.dir)
	if err != nil {
		return "", err
	}
	ignored := k.reachesNone(last)
	for _, path := range paths {
		if !ignored(path) && !slices.Contains(since.Paths(), path) {
			return every(k.shown(path) + " changed, which the project or PHP reads and git does not tell of"), nil
		}
	}
	return "", nil
}

// reachesNone tells of what no test depends on, and of what the runners write themselves.
func (k *checker) reachesNone(of *check.State) func(path string) bool {
	cached := change.Below(k.dir, of.Caches)
	return func(path string) bool { return k.ignores(path) || cached(path) }
}

func (k *checker) since(ctx context.Context, was change.Snapshot) (*change.Change, every, error) {
	since, err := k.now.Since(ctx, was)
	if forgotten, is := errors.AsType[*change.Forgotten](err); is {
		return nil, every(forgotten.Error()), nil
	}
	return since, "", err
}

// reached selects the tests that what changed since the last report can reach.
func (k *checker) reached(ctx context.Context, last *check.State) (*some, every, error) {
	if last.Measured == nil {
		return nil, "the last check has no report", nil
	}
	since, why, err := k.since(ctx, last.Measured.Of)
	if err != nil || why != "" {
		return nil, why, err
	}
	sides, err := k.around(ctx, k.dir, k.options, since)
	if err != nil {
		return nil, "", err
	}
	k.compared = sides
	baseline, err := k.baseline(k.store.Path(last.Measured.Report), sides)
	if stale, is := errors.AsType[*impact.Stale](err); is {
		return nil, every("the last report is not of the code that was checked: " + stale.Files[0]), nil
	}
	if err != nil {
		return nil, every("the last report cannot be read: " + err.Error()), nil
	}
	selection, err := impact.Select(ctx, impact.Question{
		Change: since, Before: sides.Before, After: k.opened, Project: k.dir, Ignored: k.ignores, WholeFiles: true,
	}, baseline)
	if err != nil {
		return nil, "", err
	}
	if selection.Every {
		return nil, every(strings.Join(selection.Reasons(), "\n  ")), nil
	}
	project, err := k.opened()
	if err != nil {
		return nil, "", err
	}
	s := &some{selection: selection}
	if s.plan, err = selection.Plan(project); err != nil {
		return nil, "", err
	}
	if len(k.command) == 0 {
		s.plan.Commands = s.plan.All()
	} else if why, err := k.mayRun(project, s.plan.Blind); err != nil || why != "" {
		return nil, why, err
	}
	var header report.Header
	if err := k.reading(k.store.Path(last.Measured.Report), func(from *report.Reader) error {
		header = from.Header()
		return nil
	}); err != nil {
		return nil, "", err
	}
	set := touched.Of(since)
	s.bounds, err = set.Within(touched.Opened(project), touched.Run{Header: header, Selection: report.FormerSelectionBelow(k.dir)}, k.reachesNone(last))
	if refused(err) {
		return nil, every(err.Error()), nil
	}
	return s, "", err
}

// mayRun gives why every test has to run where the command of the user may run a test that is not found: it names
// the runner of that, or none that has tests which are found.
func (k *checker) mayRun(project *workspace.Opened, blind [][]string) (every, error) {
	if len(blind) == 0 {
		return "", nil
	}
	all, err := impact.Everything(project)
	if err != nil {
		return "", err
	}
	named := func(runner []string) bool {
		return slices.ContainsFunc(k.command, func(word string) bool { return filepath.Base(word) == filepath.Base(runner[0]) })
	}
	at := slices.IndexFunc(blind, named)
	if at < 0 && slices.ContainsFunc(all.Commands, named) {
		return "", nil
	}
	return every("no test is found that " + blind[max(at, 0)][0] + " runs, and the command may run some"), nil
}

func (k *checker) sayEvery(why every) {
	fmt.Fprintf(k.Stderr, "running every test: %s\n", why)
}

func (k *checker) sayReached(reached *some) {
	if len(k.command) > 0 {
		reached.plan.Blind = nil
	}
	k.tellPlan(reached.plan)
	if len(reached.plan.Commands) == 0 {
		fmt.Fprintln(k.Stderr, "running no test, as none reaches what changed since the last check")
		return
	}
	var parts []string
	if n := len(reached.selection.Tests); n > 0 {
		parts = append(parts, counted(n, "test"))
	}
	if n := len(reached.selection.Classes); n > 0 {
		parts = append(parts, "all tests of "+counted(n, "test case"))
	}
	fmt.Fprintf(k.Stderr, "running %s, which what changed since the last check can reach\n", cmp.Or(strings.Join(parts, " and "), "tests that are not found"))
}

// tests gives how to run some commands of the runners of the project, or every test without any.
func (k *checker) tests(runners [][]string) (run.Tests, error) {
	t := run.Tests{Dir: k.dir, Root: k.dir, Settings: k.settings, Work: k.store.Work(), Host: k.Host, Commands: runners}
	if len(k.command) == 0 {
		return t, nil
	}
	t.Commands = [][]string{k.command}
	if runners == nil {
		return t, nil
	}
	return t.Instead(runners)
}

// runReached runs the tests that a change reaches. It gives why every test has to run after all.
func (k *checker) runReached(ctx context.Context, next *check.State, reached *some) (why every, err error) {
	tests, err := k.tests(reached.plan.Commands)
	if err != nil {
		return "", err
	}
	ready, err := k.ready(ctx, next, tests)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, ready.Close()) }()
	// What changed until it was marked is only seen now.
	if _, why, err := k.unchanged(ctx, k.last); err != nil || why != "" {
		return why, err
	}
	if err := k.pass(ctx, ready); err != nil {
		return "", err
	}
	if !ready.Measures() {
		return "", k.uncovered(ctx, next)
	}
	stitched, err := k.store.Report(func(out io.Writer) error {
		before, done, err := k.reports(k.store.Path(next.Measured.Report))
		if err != nil {
			return err
		}
		defer done()
		left, err := ready.Stitch(ctx, out, before[0], reached.bounds)
		k.tellLeft(left)
		return err
	})
	if err != nil {
		return k.instead(ctx, err)
	}
	next.Measured = &check.Measured{Report: stitched, Of: next.Passed}
	return "", k.passed(ctx, next)
}

// instead has every test run for what went wrong with the report of some, unless the check is to stop.
func (k *checker) instead(ctx context.Context, wrong error) (every, error) {
	if ctx.Err() != nil {
		return "", context.Cause(ctx)
	}
	return every(wrong.Error()), nil
}

func (k *checker) runEvery(ctx context.Context, next *check.State) (err error) {
	var runners [][]string
	if len(k.command) == 0 {
		project, err := k.opened()
		if err != nil {
			return err
		}
		plan, err := impact.Everything(project)
		if errors.Is(err, impact.ErrNoRunner) {
			return fmt.Errorf("%w: give the command that runs every test after --", err)
		}
		if err != nil {
			return err
		}
		runners = plan.All()
	}
	tests, err := k.tests(runners)
	if err != nil {
		return err
	}
	ready, err := k.ready(ctx, next, tests)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, ready.Close()) }()
	if err := k.pass(ctx, ready); err != nil {
		return err
	}
	if !ready.Measures() {
		return k.uncovered(ctx, next)
	}
	whole, err := k.store.Report(func(out io.Writer) error { return k.collect(ctx, ready, out) })
	if err != nil {
		return err
	}
	next.Measured = &check.Measured{Report: whole, Of: next.Passed}
	return k.passed(ctx, next)
}

// ready prepares a run, which does not measure where PHP has no extension for it, and marks what it is set up by.
func (k *checker) ready(ctx context.Context, next *check.State, tests run.Tests) (*run.Run, error) {
	ready, err := tests.Prepare(ctx)
	if cannot, is := errors.AsType[*run.Unmeasurable](err); is {
		k.tellCheckup(k.Stderr, cannot.Checkup)
		k.warn(cannot.Error() + ", so coverage is not checked")
		ready, err = tests.Unmeasured()
	}
	if err != nil {
		return nil, err
	}
	if err := k.mark(ctx, next, ready.Read); err != nil {
		return nil, errors.Join(err, ready.Close())
	}
	return ready, nil
}

// pass runs tests, and has told where they do not pass.
func (k *checker) pass(ctx context.Context, ready *run.Run) error {
	ending, err := k.start(ctx, ready, k.Stderr)
	switch {
	case err != nil:
		return err
	case ending.Interrupted:
		k.warn("stopped: the next check looks at the same change again")
		return ended(max(ending.Code, exitFound))
	case ending.Code != exitOK:
		k.fail(fmt.Errorf("the tests failed with exit code %d, so nothing else was checked: the next check looks at the same change again", ending.Code))
		return ended(exitFound)
	}
	return nil
}

// passed keeps the code as it is now as checked, and gates the change. The tests are not run again if that fails.
func (k *checker) passed(ctx context.Context, next *check.State) error {
	return k.answer(ctx, next, k.gated)
}

// uncovered keeps the code as it is now as tested, and lists the change.
func (k *checker) uncovered(ctx context.Context, next *check.State) error {
	next.Uncovered = true
	return k.answer(ctx, next, k.listed)
}

func (k *checker) answer(ctx context.Context, next *check.State, find func(context.Context, *check.State) (*check.Answer, error)) error {
	if err := k.store.Save(next); err != nil {
		return err
	}
	return k.finish(ctx, next, find)
}

// finish finds the answer for a state and keeps it.
func (k *checker) finish(ctx context.Context, of *check.State, find func(context.Context, *check.State) (*check.Answer, error)) (err error) {
	if of.Answer, err = find(ctx, of); err != nil {
		return err
	}
	of.Answer.To = k.asked()
	return errors.Join(k.store.Save(of), k.give(of.Answer))
}

// asked is what an answer depends on besides the code.
func (k *checker) asked() string {
	return strings.Join(append([]string{k.Version, k.Dir, k.parted, strconv.Itoa(k.depth), k.told.String(), k.options.PHPVersion}, k.ignored...), "\x00")
}

// again answers for code that did not change since the last check.
func (k *checker) again(ctx context.Context, last *check.State) error {
	fmt.Fprintln(k.Stderr, "nothing changed since the last check")
	switch {
	case last.Answer != nil && last.Answer.To == k.asked():
		return k.give(last.Answer)
	case last.Uncovered:
		return k.finish(ctx, last, k.listed)
	}
	return k.finish(ctx, last, k.gated)
}

func (k *checker) give(answer *check.Answer) error {
	_, err := k.Stdout.Write(answer.Out)
	_, failed := k.Stderr.Write(answer.Err)
	if err := errors.Join(err, failed); err != nil {
		return err
	}
	switch answer.Exit {
	case exitOK:
		return nil
	case exitFound:
		return errFound
	}
	return ended(answer.Exit)
}

// gated gates the change by the report of a state.
func (k *checker) gated(ctx context.Context, of *check.State) (*check.Answer, error) {
	set, err := since(ctx, k.dir, []string{k.parted})
	if err != nil {
		return nil, err
	}
	set.Drop(change.Below(k.dir, of.Caches))
	g := gating{chosen: k.chosen, depth: k.depth}
	var found *gate.Report
	err = k.reading(k.store.Path(of.Measured.Report), func(from *report.Reader) error {
		found, err = k.gate(ctx, from, &g, set, nil)
		return err
	})
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := found.Write(&out, k.told, k.shown); err != nil {
		return nil, err
	}
	exits := map[gate.Verdict]int{gate.Pass: exitOK, gate.Found: exitFound, gate.Unknown: exitUnmeasurable}
	return &check.Answer{Out: out.Bytes(), Err: []byte(found.Summary() + " of what changed since " + k.shownBase() + "\n"), Exit: exits[found.Verdict()]}, nil
}

func (k *checker) shownBase() string {
	const long = 12
	return cmp.Or(strings.TrimPrefix(strings.TrimPrefix(k.against, "refs/heads/"), "refs/remotes/"), "HEAD") + " (" + k.parted[:min(long, len(k.parted))] + ")"
}

// unchecked is a change of which coverage was not checked.
type unchecked struct {
	Verdict string `json:"verdict"`
	*impact.Selection
}

// listed lists the change with what uses it, as there is no report of it.
func (k *checker) listed(ctx context.Context, of *check.State) (answer *check.Answer, failed error) {
	between, err := change.FromGit(ctx, k.Host.FS, k.dir, change.Revisions{Base: k.parted}, nil)
	if err != nil {
		return nil, err
	}
	sides, err := k.around(ctx, k.dir, k.options, between)
	if err != nil {
		return nil, err
	}
	defer func() { failed = errors.Join(failed, sides.Close()) }()
	found, err := impact.WithoutReport(ctx, impact.Question{Change: between, Before: sides.Before, After: k.opened, Project: k.dir, Ignored: k.reachesNone(of), Depth: int(reviewedDepth)})
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if k.told == gate.JSON {
		err = asJSON(&out, unchecked{"unchecked", found})
	} else {
		k.changeText(&out, found)
	}
	return &check.Answer{Out: out.Bytes(), Err: []byte("the tests passed, but coverage was not checked of what changed since " + k.shownBase() + ": check --all does that once PHP has the extension\n"), Exit: exitUnmeasurable}, err
}
