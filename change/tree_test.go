package change_test

import (
	"encoding/json/v2"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
)

// step does something to a repository, after which what changed since the step before is asked for.
type step struct {
	name string
	does func()
	// want are the files that changed, each with its texts before and after, or as unread.
	want string
}

func TestSince(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const commit = "git add -A && git commit -qm x"
	sh := func(does string) func() {
		return func() {
			t.Helper()
			cmd := exec.Command("sh", "-ec", does)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull,
				"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s: %v: %s", does, err, out)
			}
		}
	}
	link := func(to, name string) func() {
		return func() {
			t.Helper()
			path := filepath.Join(dir, name)
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if err := os.Symlink(to, path); err != nil {
				t.Fatal(err)
			}
		}
	}
	var last change.Snapshot
	take := func() *change.Tree {
		t.Helper()
		now, err := change.Take(t.Context(), hostfs.OS(), dir)
		if err != nil {
			t.Fatal(err)
		}
		return now
	}
	sh("git init -q; mkdir -p d; printf 1 > a; printf 1 > b; printf 1 > d/c; echo out > .gitignore")()
	link("a", "link")()
	sh(commit)()
	last = take().Snapshot
	for _, s := range []step{
		{"nothing", sh(":"), ""},
		{"an edit", sh("printf 2 > a"), "a 1>2"},
		{"the same again", sh(":"), ""},
		{"a commit of it", sh(commit), ""},
		{"an edit back to before", sh("printf 1 > a"), "a 2>1"},
		{"back to the commit", sh("git checkout -q a"), "a 1>2"},
		{"a new file", sh("printf 1 > new"), "new ->1"},
		{"another edit of it, in a commit", sh("printf 2 > new; " + commit), "new 1>2"},
		{"an edit in a commit, and one after it", sh("printf 3 > new; " + commit + "; printf 4 > new"), "new 2>4"},
		{"another commit", sh("git stash -q; git checkout -q HEAD~1"), "new 4>2"},
		{"no text of UTF-8", sh("printf '\\377' > b"), "b 1>\xff"},
		{"a file that is gone", sh("rm b"), "b \xff>-"},
		{"a file that is ignored", sh("printf 1 > out"), ""},
		{"a link that leads elsewhere", link("b", "link"), "link ?"},
		{"the same link", sh(":"), ""},
		{"a new link to a directory", link("d", "linked"), "linked ?"},
		{"a directory in place of a file", sh("rm a; mkdir a; printf 1 > a/a"), "a 2>-, a/a ->1"},
		{"a file in place of a directory", sh("rm -r d; printf 1 > d"), "d ->1, d/c 1>-"},
		{"another repository", sh("git init -q inner; touch inner/x"), "inner ?"},
		{"the same repository, which may have changed", sh(":"), "inner ?"},
	} {
		s.does()
		written, err := json.Marshal(last)
		if err != nil {
			t.Fatal(err)
		}
		var kept change.Snapshot
		if err := json.Unmarshal(written, &kept); err != nil {
			t.Fatal(err)
		}
		now := take()
		found, err := now.Since(t.Context(), kept)
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		var got []string
		below := func(path string) string {
			return filepath.ToSlash(strings.TrimPrefix(path, dir+string(filepath.Separator)))
		}
		for _, f := range found.Files {
			before, after := "-", "-"
			if f.Before != nil {
				before = f.Before.Src
			}
			if f.After != nil {
				after = f.After.Src
			}
			got = append(got, below(change.Path(f))+" "+before+">"+after)
		}
		for _, f := range found.Unread {
			got = append(got, below(f.Path)+" ?")
		}
		slices.Sort(got)
		if strings.Join(got, ", ") != s.want {
			t.Errorf("%s: %q and not %q", s.name, got, s.want)
		}
		last = now.Snapshot
	}
	last.Commit = strings.Repeat("0", 39) + "1"
	if _, err := take().Since(t.Context(), last); err == nil {
		t.Error("a commit that is not there")
	} else if _, is := errors.AsType[*change.Forgotten](err); !is {
		t.Error(err)
	}
}
