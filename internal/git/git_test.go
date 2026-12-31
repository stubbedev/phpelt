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
