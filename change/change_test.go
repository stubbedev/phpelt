package change_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/hostfs"

	"github.com/stubbedev/phpelt/change"
)

// TestARecordTellsVersionsApart has what was read of the files after a change tell what is another before it.
func TestARecordTellsVersionsApart(t *testing.T) {
	dir := t.TempDir()
	same, edited, added, gone := filepath.Join(dir, "same"), filepath.Join(dir, "edited"), filepath.Join(dir, "few", "added"), filepath.Join(dir, "many", "gone")
	other := filepath.Join(dir, "many", "other")
	for path, text := range map[string]string{same: "same\n", edited: "after\n", added: "added\n", other: "other\n"} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(60 * time.Millisecond)
	recording := hostfs.Record(os.DirFS("/"))
	for _, path := range []string{same, edited, added, gone, other} {
		_, _ = hostfs.ReadString(recording.FS(), path)
	}
	few, many := filepath.Dir(added), filepath.Dir(gone)
	for _, path := range []string{few, many} {
		if _, err := fs.ReadDir(recording.FS(), hostfs.Name(path)); err != nil {
			t.Fatal(err)
		}
	}
	record, err := recording.Encode()
	if err != nil {
		t.Fatal(err)
	}
	c, err := change.FromDiff(os.DirFS("/"), "--- a/edited\n+++ b/edited\n@@ -1 +1 @@\n-before\n+after\n--- /dev/null\n+++ b/few/added\n@@ -0,0 +1 @@\n+added\n--- a/many/gone\n+++ /dev/null\n@@ -1 +0,0 @@\n-gone\n", 1, dir)
	if err != nil {
		t.Fatal(err)
	}
	before, known := hostfs.Compare(c.Before(), record)
	if want := []string{edited, few, added, many, gone}; !known || !slices.Equal(before.Changed(), want) {
		t.Errorf("before the change %v is another, want %v", before.Changed(), want)
	}
	if after, known := hostfs.Compare(c.After(), record); !known || len(after.Changed()) > 0 {
		t.Errorf("after the change %v is another", after.Changed())
	}
}
