package files

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteDirectory(t *testing.T) {
	errStop := errors.New("stop")
	full := map[string]string{"a.xml": "a", "in/b.xml": "b"}
	for name, tc := range map[string]struct {
		before map[string]string
		write  map[string]string
		stop   error
		after  map[string]string
		wrong  string
	}{
		"new":          {write: full, after: full},
		"empty":        {before: map[string]string{}, write: full, after: full},
		"one before":   {before: map[string]string{"old/c.xml": "c", "a.xml": "old"}, write: full, after: full},
		"other files":  {before: map[string]string{"src/A.php": "code"}, write: full, after: map[string]string{"src/A.php": "code"}, wrong: "src/A.php"},
		"stopped":      {before: map[string]string{"a.xml": "old"}, write: full, stop: errStop, after: map[string]string{"a.xml": "old"}, wrong: "stop"},
		"stopped new":  {write: full, stop: errStop, wrong: "stop"},
		"file outside": {write: map[string]string{"../b.xml": "b"}, wrong: "escapes"},
	} {
		t.Run(name, func(t *testing.T) {
			above := t.TempDir()
			at := filepath.Join(above, "out")
			if tc.before != nil {
				if err := os.Mkdir(at, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			for name, text := range tc.before {
				if err := errors.Join(os.MkdirAll(filepath.Dir(filepath.Join(at, name)), 0o700), os.WriteFile(filepath.Join(at, name), []byte(text), 0o600)); err != nil {
					t.Fatal(err)
				}
			}
			err := WriteDirectory(at, func(name string) bool { return strings.HasSuffix(name, ".xml") }, func(d Directory) error {
				for name, text := range tc.write {
					if err := d.Create(name, func(to io.Writer) error { _, err := io.WriteString(to, text); return err }); err != nil {
						return err
					}
				}
				return tc.stop
			})
			if (err == nil) != (tc.wrong == "") || err != nil && !strings.Contains(err.Error(), tc.wrong) {
				t.Fatalf("%v, want %q", err, tc.wrong)
			}
			left := 0
			_ = filepath.WalkDir(above, func(path string, entry os.DirEntry, _ error) error {
				if entry.IsDir() {
					return nil
				}
				left++
				name, _ := filepath.Rel(at, path)
				if text, _ := os.ReadFile(path); tc.after[filepath.ToSlash(name)] != string(text) {
					t.Errorf("%s has %q", path, text)
				}
				return nil
			})
			beside, _ := os.ReadDir(above)
			if left != len(tc.after) || len(beside) > 1 {
				t.Errorf("%d files and %v, want %d", left, beside, len(tc.after))
			}
		})
	}
}
