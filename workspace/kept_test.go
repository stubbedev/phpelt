package workspace_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/workspace"
)

// TestKeeperRefuses asks for a project that was kept in ways in which it must not be given.
func TestKeeperRefuses(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache := t.TempDir()
	for name, src := range map[string]string{"composer.json": `{"autoload": {"files": ["a.php"]}}`, "a.php": "<?php\nfunction a(): int { return 1; }\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const settled = 60 * time.Millisecond
	time.Sleep(settled)
	keeper, err := workspace.NewKeeper(cache)
	if err != nil {
		t.Fatal(err)
	}
	given := func(what string, options workspace.Options, want bool) {
		t.Helper()
		kept, err := keeper.Find(composer.OSHost(), dir, options)
		if err != nil {
			t.Fatal(err)
		}
		if (kept != nil) != want {
			t.Errorf("%s: given is %t, want %t", what, kept != nil, want)
		}
		if kept != nil {
			if err := kept.Close(); err != nil {
				t.Error(err)
			}
		}
	}
	given("nothing", workspace.Options{}, false)
	read, err := keeper.Read(composer.OSHost(), dir, workspace.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := read.Keep(t.Context()); err != nil {
		t.Fatal(err)
	}
	given("as it was", workspace.Options{}, true)
	given("another version of PHP", workspace.Options{PHPVersion: "8.1"}, false)
	paths, err := filepath.Glob(filepath.Join(cache, "*", "*"))
	if err != nil || len(paths) != 1 {
		t.Fatal(paths, err)
	}
	whole, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, length := range []int{0, 1, len(whole) / 2, len(whole) - 8} {
		if err := os.WriteFile(paths[0], whole[:length], 0o600); err != nil {
			t.Fatal(err)
		}
		given("a part", workspace.Options{}, false)
	}
}
