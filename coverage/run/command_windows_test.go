package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunningABatchFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "check.bat"), []byte("@echo ran %1\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	r, err := Tests{Dir: dir, Commands: [][]string{{"./check.bat", "all"}}}.Unmeasured()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	ending, err := r.Start(t.Context(), Streams{In: strings.NewReader(""), Out: &out, Err: &out})
	if err != nil || ending != (Ending{}) || out.String() != "ran all\r\n" {
		t.Errorf("%+v, %v: %q", ending, err, out.String())
	}
}
