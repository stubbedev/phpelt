package workspace_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"
	"github.com/stubbedev/phpkit/session"
	"github.com/stubbedev/phpkit/tests"

	"github.com/stubbedev/phpelt/workspace"
)

const (
	kept   = "kept"
	edited = "edited"
	anew   = "anew"
)

// settled is how long after a change a project can be kept.
const settled = 60 * time.Millisecond

func write(tb testing.TB, dir string, files map[string]string) {
	tb.Helper()
	for name, src := range files {
		path := filepath.Join(dir, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(src), 0o600)); err != nil {
			tb.Fatal(err)
		}
	}
}

func place(tb testing.TB) string {
	tb.Helper()
	dir, err := filepath.EvalSymlinks(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	return dir
}

func keeperIn(tb testing.TB, dir string) *workspace.Keeper {
	tb.Helper()
	keeper, err := workspace.NewKeeper(dir)
	if err != nil {
		tb.Fatal(err)
	}
	return keeper
}

const manifest = `{"autoload": {"classmap": ["src/"]}}`

// callers gives a project in which so many functions call another one.
func callers(n int) map[string]string {
	src := map[string]string{"composer.json": manifest, "src/called.php": "<?php\nfunction called(): int { return 1; }\n"}
	for i := range n {
		src[fmt.Sprintf("src/caller%d.php", i)] = fmt.Sprintf("<?php\nfunction caller%d(): int { return called(); }\n", i)
	}
	return src
}

// asked gives the names of what calls the function of callers, and how that was known. It keeps the project.
func asked(tb testing.TB, keeper *workspace.Keeper, dir string, options workspace.Options) (names []string, how string, err error) {
	tb.Helper()
	uses, err := keeper.Uses(composer.OSHost(), dir, options)
	if err != nil {
		return nil, "", err
	}
	found, err := uses.To(tb.Context(), session.Limit{Depth: 1}, session.Code{Symbol: session.Symbol{Kind: session.SymbolFunction, Name: "called"}, Path: filepath.Join(dir, "src/called.php")})
	for _, step := range found.Steps[min(1, len(found.Steps)):] {
		names = append(names, strings.Clone(step.Symbol.Name))
	}
	slices.Sort(names)
	how = uses.How()
	return names, how, errors.Join(err, uses.Keep(tb.Context()), uses.Close())
}

func wantCallers(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("caller%d", i)
	}
	return names
}

// TestKeeperReadsWhatChanged asks for a project after each of some changes of it.
func TestKeeperReadsWhatChanged(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(2))
	ask := func(what string, options workspace.Options, how string, want []string) {
		t.Helper()
		names, was, err := asked(t, keeperIn(t, cache), dir, options)
		if err != nil {
			t.Fatal(what, err)
		}
		if was != how || !slices.Equal(names, want) {
			t.Errorf("%s: the project was %s and has %v, want %s and %v", what, was, names, how, want)
		}
	}
	change := func(files map[string]string) {
		t.Helper()
		write(t, dir, files)
		time.Sleep(settled)
	}
	time.Sleep(settled)
	ask("nothing kept", workspace.Options{}, anew, wantCallers(2))
	ask("as it was", workspace.Options{}, kept, wantCallers(2))
	older := workspace.Options{PHPVersion: "8.1"}
	ask("another version of PHP", older, anew, wantCallers(2))
	ask("another version of PHP again", older, kept, wantCallers(2))
	ask("the first version", workspace.Options{}, kept, wantCallers(2))
	change(map[string]string{"src/caller1.php": "<?php\nfunction caller1(): int { return 2; }\n"})
	ask("an edit", workspace.Options{}, edited, wantCallers(1))
	ask("the same edit again", workspace.Options{}, edited, wantCallers(1))
	ask("after the edit", workspace.Options{}, kept, wantCallers(1))
	change(map[string]string{"src/caller1.php": callers(2)["src/caller1.php"], "src/caller2.php": callers(3)["src/caller2.php"]})
	ask("a new file", workspace.Options{}, edited, wantCallers(3))
	if err := os.Remove(filepath.Join(dir, "src/caller2.php")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(settled)
	ask("a file is gone", workspace.Options{}, edited, wantCallers(2))
	change(map[string]string{"composer.json": strings.Replace(manifest, "src/", "src", 1)})
	ask("another manifest", workspace.Options{}, anew, wantCallers(2))
	ask("after the manifest", workspace.Options{}, kept, wantCallers(2))
	for path := range keptIn(t, cache) {
		whole, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, length := range []int{0, 1, 32, len(whole) / 2, len(whole) - 8} {
			if err := os.WriteFile(path, whole[:length], 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	ask("a part of what was kept", workspace.Options{}, anew, wantCallers(2))
}

// TestKeeperKeepsWhatJustChanged reads a project for the first time right after an edit, and another time. Only the file that
// may have changed after it was read is read again.
func TestKeeperKeepsWhatJustChanged(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(2))
	time.Sleep(settled)
	write(t, dir, map[string]string{"src/caller2.php": callers(3)["src/caller2.php"]})
	for _, how := range []string{anew, edited} {
		names, was, err := asked(t, keeperIn(t, cache), dir, workspace.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if was != how || !slices.Equal(names, wantCallers(3)) {
			t.Errorf("the project was %s and has %v, want %s and %v", was, names, how, wantCallers(3))
		}
	}
}

// TestKeeperChecksAfterARestart damages what is kept as a system that goes down may.
func TestKeeperChecksAfterARestart(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(2))
	time.Sleep(settled)
	keeper := keeperIn(t, cache)
	ask := func(what string, of *workspace.Keeper, how string) {
		t.Helper()
		names, was, err := asked(t, of, dir, workspace.Options{})
		if err != nil {
			t.Fatal(what, err)
		}
		if was != how || !slices.Equal(names, wantCallers(2)) {
			t.Errorf("%s: the project was %s and has %v, want %s", what, was, names, how)
		}
	}
	ask("nothing kept", keeper, anew)
	ask("after a restart", keeper.Restarted(), kept)
	for path := range keptIn(t, cache) {
		whole, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		clear(whole[len(whole)*3/4:])
		if err := os.WriteFile(path, whole, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ask("damaged before a restart", keeper.Restarted(), anew)
	ask("kept again", keeper.Restarted(), kept)
	ask("after another restart", keeper, kept)
}

// TestKeeperTakesInFolders makes a folder in a project that is asked whether it is a directory, and removes it again after the
// project was kept with it.
func TestKeeperTakesInFolders(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	src := callers(2)
	src["composer.json"] = `{"autoload": {"classmap": ["src/"]}, "require": {"symfony/framework-bundle": "*"}}`
	write(t, dir, src)
	folder := filepath.Join(dir, "scratch")
	time.Sleep(settled)
	for _, step := range []struct {
		what string
		do   func() error
		hows []string
	}{
		{"as it was", func() error { return nil }, []string{anew, kept}},
		{"a folder more", func() error { return os.Mkdir(folder, 0o700) }, []string{edited, edited, kept}},
		{"a folder less", func() error { return os.Remove(folder) }, []string{edited, edited, kept}},
	} {
		if err := step.do(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(settled)
		for i, how := range step.hows {
			names, was, err := asked(t, keeperIn(t, cache), dir, workspace.Options{})
			if err != nil {
				t.Fatal(step.what, err)
			}
			if was != how || !slices.Equal(names, wantCallers(2)) {
				t.Errorf("%s, asked %d times: the project was %s and has %v, want %s", step.what, i+1, was, names, how)
			}
		}
	}
}

// keptIn gives the files in a directory with their sizes.
func keptIn(tb testing.TB, dir string) map[string]int64 {
	tb.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		tb.Fatal(err)
	}
	all := map[string]int64{}
	for _, entry := range entries {
		is, err := entry.Info()
		if err != nil {
			tb.Fatal(err)
		}
		all[filepath.Join(dir, entry.Name())] = is.Size()
	}
	return all
}

// TestKeepersShareADirectory has many keepers ask at once for several projects with several options, after each of some
// changes, while others clean up. Each has a file system of its own to ask, as processes do.
func TestKeepersShareADirectory(t *testing.T) {
	const projects, times, rounds = 3, 4, 4
	cache := t.TempDir()
	dirs := make([]string, projects)
	for i := range dirs {
		dirs[i] = place(t)
		write(t, dirs[i], callers(i+1))
	}
	for round := range rounds {
		if round > 0 {
			for i, dir := range dirs {
				name := fmt.Sprintf("caller%d", i+round)
				write(t, dir, map[string]string{"src/" + name + ".php": callers(i + round + 1)["src/"+name+".php"]})
			}
		}
		if round%2 == 0 {
			time.Sleep(settled)
		}
		var working sync.WaitGroup
		for i, dir := range dirs {
			for _, options := range []workspace.Options{{}, {PHPVersion: "8.1"}} {
				for range times {
					working.Go(func() {
						names, how, err := asked(t, keeperIn(t, cache), dir, options)
						if want := wantCallers(i + round + 1); err != nil || !slices.Equal(names, want) {
							t.Errorf("round %d: a project that was %s has %v, want %v: %v", round, how, names, want, err)
						}
					})
				}
			}
			working.Go(func() {
				if err := keeperIn(t, cache).Forget(); err != nil {
					t.Errorf("round %d: %v", round, err)
				}
			})
		}
		working.Wait()
	}
	all := keptIn(t, cache)
	maps.DeleteFunc(all, func(path string, _ int64) bool { return filepath.Ext(path) == ".asked" })
	if len(all) != 2*projects {
		t.Errorf("there are %d files, want %d: %v", len(all), 2*projects, slices.Sorted(maps.Keys(all)))
	}
}

// TestKeeperForgets keeps a project and changes what else is in the directory.
func TestKeeperForgets(t *testing.T) {
	cache, gone := t.TempDir(), filepath.Join(place(t), "gone")
	write(t, gone, callers(1))
	time.Sleep(settled)
	if _, _, err := asked(t, keeperIn(t, cache), gone, workspace.Options{}); err != nil {
		t.Fatal(err)
	}
	if n := len(keptIn(t, cache)); n != 1 {
		t.Fatal(n, "files are kept, want 1")
	}
	const hours, days = -time.Hour, -24 * time.Hour
	for name, age := range map[string]time.Duration{".cut": 2 * hours, ".writing": 0, "old.uses": 31 * days, "used.uses": 29 * days} {
		path, at := filepath.Join(cache, name), time.Now().Add(age)
		if err := errors.Join(os.WriteFile(path, nil, 0o600), os.Chtimes(path, at, at)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(gone, gone+"now"); err != nil {
		t.Fatal(err)
	}
	if err := keeperIn(t, cache).Forget(); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(cache, ".writing"), filepath.Join(cache, "used.uses")}
	if left := slices.Sorted(maps.Keys(keptIn(t, cache))); !slices.Equal(left, want) {
		t.Errorf("left are %v, want %v", left, want)
	}
}

// TestKeeperTakesInTests keeps a project before anybody asks for its tests, and has them in what is kept once somebody did.
func TestKeeperTakesInTests(t *testing.T) {
	dir, cache := place(t), t.TempDir()
	write(t, dir, callers(1))
	write(t, dir, map[string]string{
		"src/CalledTest.php":             "<?php\nclass CalledTest extends PHPUnit\\Framework\\TestCase { public function testCalled(): void { called(); } }\n",
		"src/TestCase.php":               "<?php\nnamespace PHPUnit\\Framework;\nabstract class TestCase {}\n",
		"vendor/composer/installed.json": `{"packages": [{"name": "phpunit/phpunit", "version": "12.0.0", "install-path": "../phpunit/phpunit"}]}`,
	})
	time.Sleep(settled)
	if _, _, err := asked(t, keeperIn(t, cache), dir, workspace.Options{}); err != nil {
		t.Fatal(err)
	}
	for _, unknown := range []bool{true, false} {
		read, err := keeperIn(t, cache).Read(composer.OSHost(), dir, workspace.Options{})
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		if err := read.Tests(func(_ tests.Runner, found tests.Table) {
			for _, test := range found.Tests {
				names = append(names, test.Member())
			}
		}); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(names, []string{"CalledTest::testCalled"}) {
			t.Errorf("the project has the tests %v", names)
		}
		if read.FoundTests() != unknown {
			t.Errorf("the tests were looked for: %t, want %t", !unknown, unknown)
		}
		if err := errors.Join(read.KeepUses(t.Context()), read.Close()); err != nil {
			t.Fatal(err)
		}
	}
}
