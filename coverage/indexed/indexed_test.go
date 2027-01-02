package indexed_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/change"
	"github.com/stubbedev/phpelt/coverage/impact"
	"github.com/stubbedev/phpelt/coverage/indexed"
	"github.com/stubbedev/phpelt/coverage/report"
	"github.com/stubbedev/phpelt/workspace"
)

const (
	first  = "first.php"
	second = "second.php"
	was    = "<?php return 1;\n"
	now    = "<?php return 2;\n"
	// settled is how long after a change a file can be told from itself.
	settled = 60 * time.Millisecond
)

// world is a project of two files with a report and what is kept of that.
type world struct {
	*testing.T
	dir, report string
	keeper      *workspace.Keeper
}

func begin(t *testing.T) world {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keeper, err := workspace.NewKeeper(filepath.Join(t.TempDir(), "kept"))
	if err != nil {
		t.Fatal(err)
	}
	w := world{t, dir, filepath.Join(t.TempDir(), "report.json"), keeper}
	w.write(filepath.Join(dir, first), was)
	w.write(filepath.Join(dir, second), was)
	w.write(w.report, w.of("T::one"))
	return w
}

// of gives a report of the files as they were first, by a test.
func (w world) of(test string) string {
	file := fmt.Sprintf(`{"sha256":"%s","lines":{"1":[0]},"functions":{}}`, report.DigestOf([]byte(was)))
	return fmt.Sprintf(`{"schema":"opcov-report/2","generator":{"opcov":"1.0.0","php":"8.5.12","zts":false,"vm":"HYBRID"},"settings":{"collect_paths":[],"exclude_paths":[],"exclude_pattern":null},"paths":{"mode":"relative","root":%q},"tests":[%q],"files":{%q:%s,%q:%s}}`+"\n",
		filepath.ToSlash(w.dir), test, first, file, second, file)
}

func (w world) write(path, text string) {
	w.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		w.Fatal(err)
	}
	time.Sleep(settled)
}

// compare reads the report for a change, which is that of a file or none. It gives the test, and the files that had to be
// compared with the report.
func (w world) compare(changed string) (test string, compared []string, err error) {
	w.Helper()
	host, diff := composer.OSHost(), ""
	if changed != "" {
		diff = fmt.Sprintf("--- a/%[1]s\n+++ b/%[1]s\n@@ -1 +1 @@\n-%[2]s+%[3]s", changed, was, now)
	}
	of, err := change.FromDiff(host.FS, diff, 1, w.dir)
	if err != nil {
		w.Fatal(err)
	}
	from, err := indexed.OpenRun(host, w.keeper, w.report)
	if err != nil {
		w.Fatal(err)
	}
	err = from.Compared(host, w.dir, of, func(disk impact.Disk) error {
		found := disk.Found
		disk.Found = func(path string) {
			compared = append(compared, filepath.Base(path))
			found(path)
		}
		_, err := impact.Read(w.Context(), from.Index, w.dir, of, disk)
		return err
	})
	test = strings.Clone(from.Header().Tests.At(0).String())
	if failed := errors.Join(from.Unkept(), from.Unwritten(), from.Close()); failed != nil {
		w.Fatal(failed)
	}
	return test, compared, err
}

func (w world) want(what, changed string, compared ...string) {
	w.Helper()
	if _, got, err := w.compare(changed); err != nil || !slices.Equal(got, compared) {
		w.Errorf("%s: %v were compared with the report, not %v: %v", what, got, compared, err)
	}
}

func (w world) wantStale(what, file string) {
	w.Helper()
	_, _, err := w.compare("")
	if stale, is := errors.AsType[*impact.Stale](err); !is || len(stale.Files) != 1 || !strings.Contains(stale.Files[0], file) {
		w.Errorf("%s: %v does not tell of %s", what, err, file)
	}
}

func TestFilesAreComparedOnce(t *testing.T) {
	w := begin(t)
	w.want("the first time", "", first, second)
	w.want("the second time", "")
	w.write(filepath.Join(w.dir, second), was)
	w.want("a file that was written anew", "", second)
	w.want("after that", "")
}

func TestAChangedFileIsNoticed(t *testing.T) {
	w := begin(t)
	w.want("the first time", "", first, second)
	path := filepath.Join(w.dir, first)
	is, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	w.write(path, now)
	if err := os.Chtimes(path, is.ModTime(), is.ModTime()); err != nil {
		t.Fatal(err)
	}
	w.wantStale("a file with another text of the same time and size", first)
	w.wantStale("the same again", first)
	w.write(path, was)
	w.want("the text of the report", "", first)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	w.wantStale("a file that is gone", first)
}

// TestAnEditIsNotTakenForCompared keeps what was compared while one file is another by the change itself, which then ends.
func TestAnEditIsNotTakenForCompared(t *testing.T) {
	w := begin(t)
	w.want("the first time", "", first, second)
	w.write(filepath.Join(w.dir, first), now)
	w.write(filepath.Join(w.dir, second), was)
	w.want("with an edit", first, second)
	w.want("with the same edit", first)
	w.wantStale("the edit without the change", first)
}

func TestAnotherReportIsNoticed(t *testing.T) {
	w := begin(t)
	for _, name := range []string{"T::one", "T::one", "T::two"} {
		if text := w.of(name); text != read(t, w.report) {
			w.write(w.report, text)
		}
		if got, _, err := w.compare(""); got != name || err != nil {
			t.Errorf("the test is %s, not %s: %v", got, name, err)
		}
	}
	w.want("the last report again", "")
	w.write(w.report, strings.Replace(w.of("T::two"), report.DigestOf([]byte(was)).String(), report.DigestOf([]byte(now)).String(), 1))
	w.wantStale("a report of another text", first)
}

func read(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// TestAnIndexServesWhatItHas opens a report for one file and for what ran, in any order.
func TestAnIndexServesWhatItHas(t *testing.T) {
	w := begin(t)
	host := composer.OSHost()
	for _, ran := range []bool{false, true, false, true} {
		open := indexed.Open
		if ran {
			open = indexed.OpenRun
		}
		from, err := open(host, w.keeper, w.report)
		if err != nil {
			t.Fatal(err)
		}
		var f report.File
		if err := from.Read(first, &f); err != nil || len(f.Lines()) != 1 {
			t.Error(f.Lines(), err)
		}
		if ran {
			if by, has := from.RanIn(first); !has || !slices.Equal(by, report.Hits{0}) || !from.RanAny(0) {
				t.Error("nothing ran", by)
			}
		}
		if err := errors.Join(from.Unkept(), from.Close()); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAMalformedReportIsAnErrorEachTime(t *testing.T) {
	w := begin(t)
	w.write(w.report, strings.TrimSuffix(w.of("T::one"), "}}\n"))
	for range 2 {
		if from, err := indexed.OpenRun(composer.OSHost(), w.keeper, w.report); err == nil {
			t.Error("it was read", from.Close())
		}
	}
}
