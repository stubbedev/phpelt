package git_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stubbedev/phpelt/internal/git"
)

func TestRepositoryOfALinkedDirectory(t *testing.T) {
	const file = "a file.php"
	real, link := t.TempDir(), filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	write := func(src string) {
		if err := os.WriteFile(filepath.Join(real, file), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "--all"}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "--quiet", "--message", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", real}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write("two")
	r, err := git.Open(t.Context(), link)
	if err != nil {
		t.Fatal(err)
	}
	head, err := r.Commit(t.Context(), "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	found, err := r.Changed(t.Context(), head, "")
	if err != nil || len(found) != 1 || found[0].Path != filepath.Join(link, file) {
		t.Errorf("%+v, %v", found, err)
	}
	if _, err := r.Commit(t.Context(), "--all"); err == nil {
		t.Error("an option is taken for a revision")
	}
}

func TestBeginning(t *testing.T) {
	origin, dir := filepath.Join(t.TempDir(), "origin"), filepath.Join(t.TempDir(), "clone")
	run := func(in string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", in, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	run(".", "init", "--quiet", "--initial-branch", "trunk", origin)
	run(origin, "commit", "--quiet", "--allow-empty", "--message", "one")
	run(origin, "branch", "next")
	for _, c := range []struct {
		name string
		does [][]string
		want string
	}{
		{"the default branch itself", nil, "refs/remotes/origin/HEAD"},
		{"a branch without an upstream", [][]string{{"switch", "--quiet", "--create", "a", "--no-track"}}, "refs/remotes/origin/HEAD"},
		{"a branch that is pushed", [][]string{{"push", "--quiet", "--set-upstream", "origin", "a"}}, "refs/remotes/origin/HEAD"},
		{"a branch of another one", [][]string{{"switch", "--quiet", "--create", "b", "--track", "origin/next"}}, "refs/remotes/origin/next"},
		{"a branch of a local one", [][]string{{"switch", "--quiet", "--create", "c", "--track", "a"}}, "refs/heads/a"},
		{"no branch", [][]string{{"switch", "--quiet", "--detach"}}, "refs/remotes/origin/HEAD"},
		{"no default branch", [][]string{{"remote", "set-head", "origin", "--delete"}, {"switch", "--quiet", "a"}}, "refs/remotes/origin/a"},
		{"no remote", [][]string{{"remote", "remove", "origin"}}, "HEAD"},
		{"a local main", [][]string{{"branch", "main"}}, "refs/heads/main"},
	} {
		if c.does == nil {
			run(".", "clone", "--quiet", origin, dir)
		}
		for _, args := range c.does {
			run(dir, args...)
		}
		r, err := git.Open(t.Context(), dir)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := r.Beginning(t.Context()); err != nil || got != c.want {
			t.Errorf("%s: %s, %v", c.name, got, err)
		}
	}
}
