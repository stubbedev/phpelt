package touched_test

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/coverage/touched"
)

const (
	header  = "--- a/a.php\n+++ b/a.php\n"
	changed = "one\ntwo\nthree\nfour\n"
)

// root is absolute, which takes a drive on Windows.
var root = func() string {
	path, err := filepath.Abs("/project")
	if err != nil {
		panic(err)
	}
	return path
}()

// told writes a change as one line for each file: its paths, then its lines and gaps.
func told(set touched.Set) string {
	var out strings.Builder
	for _, f := range set.Files {
		path, _ := filepath.Rel(root, f.Path)
		was := "-"
		if f.Was != "" {
			was, _ = filepath.Rel(root, f.Was)
		}
		fmt.Fprintf(&out, "%s<%s %v %v", path, was, f.Lines, f.Gaps)
		if f.Gone {
			out.WriteString(" gone")
		}
		if f.Extent != touched.Parts {
			out.WriteString([]string{touched.Whole: " whole", touched.Opaque: " opaque"}[f.Extent])
		}
		out.WriteString("\n")
	}
	return out.String()
}

func TestDiff(t *testing.T) {
	for _, tc := range []struct {
		name, diff, want, err string
		strip                 int
	}{
		{name: "a line", diff: header + "@@ -2 +2 @@\n-2\n+two\n", want: "a.php<a.php [2] []\n"},
		{name: "lines that follow each other", diff: header + "@@ -1,2 +1,3 @@\n+one\n+two\n-2\n three\n", want: "a.php<a.php [1-2] []\n"},
		{name: "lines taken out", diff: header + "@@ -2,2 +2,1 @@\n two\n-between\n", want: "a.php<a.php [] [3]\n"},
		{name: "lines taken out without what is around", diff: header + "@@ -3 +2,0 @@\n-between\n", want: "a.php<a.php [] [3]\n"},
		{name: "added before they are taken out", diff: header + "@@ -2 +2 @@\n+two\n-2\n", want: "a.php<a.php [2] []\n"},
		{name: "a new file", diff: "--- /dev/null\n+++ b/a.php\n@@ -0,0 +1,4 @@\n+one\n+two\n+three\n+four\n", want: "a.php<- [1-4] []\n"},
		{name: "a file that is gone", diff: "--- a/gone.php\n+++ /dev/null\n@@ -1 +0,0 @@\n-one\n", want: "gone.php<gone.php [] [1] gone\n"},
		{name: "another name", diff: "diff --git a/b.php b/a.php\nsimilarity index 100%\nrename from b.php\nrename to a.php\n", want: "a.php<b.php [] []\n"},
		{name: "no text", diff: "diff --git a/a.php b/a.php\nindex 1..2 100644\nBinary files a/a.php and b/a.php differ\n", want: "a.php<a.php [] [] opaque\n"},
		{name: "deeper", strip: 2, diff: "--- a/x/a.php\n+++ b/x/a.php\n@@ -2 +2 @@\n-2\n+two\n", want: "a.php<a.php [2] []\n"},
		{name: "not up to the file as it is", diff: header + "@@ -2 +2 @@\n-2\n+to\n", err: "a.php"},
		{name: "a file that is not there", diff: strings.ReplaceAll(header, "a.php", "b.php") + "@@ -2 +2 @@\n-2\n+two\n", err: "b.php"},
		{name: "no diff", diff: "@@ -2 +2 @@\n", err: "reading the diff: line 1 "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.strip == 0 {
				tc.strip = 1
			}
			set, err := touched.Diff(tc.diff, tc.strip, root, func(path string) (string, error) {
				if path != filepath.Join(root, "a.php") {
					return "", fmt.Errorf("reading %s: %w", path, fs.ErrNotExist)
				}
				return changed, nil
			})
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Errorf("no %q in %v", tc.err, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := told(set); got != tc.want {
				t.Errorf("got %swant %s", got, tc.want)
			}
		})
	}
}

func TestEntries(t *testing.T) {
	for _, tc := range []struct{ entries, want, err string }{
		{entries: "a.php", want: "a.php<a.php [] [] whole\n"},
		{entries: "./x/../a.php:7-9,2 b.php:1", want: "a.php<a.php [2 7-9] []\nb.php<b.php [1] []\n"},
		{entries: "a.php:7 " + root + "/a.php:2", want: "a.php<a.php [2 7] []\n"},
		{entries: root + "/a.php", want: "a.php<a.php [] [] whole\n"},
		{entries: "a.php:7 a.php", want: "a.php<a.php [] [] whole\n"},
		{entries: "a.php:5-3", err: `a.php:5-3: "5-3" is not a line range`},
		{entries: "a.php:0", err: `"0" is not a line range`},
		{entries: "a.php:", err: `"" is not a line range`},
		{entries: ":4", err: `":4" names no file`},
	} {
		set, err := touched.Entries(strings.Fields(tc.entries), root)
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) {
				t.Errorf("%s: no %q in %v", tc.entries, tc.err, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if got := told(set); got != tc.want {
			t.Errorf("%s: got %swant %s", tc.entries, got, tc.want)
		}
	}
}
