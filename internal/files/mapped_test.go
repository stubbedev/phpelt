package files

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestReplacingWhatIsInUse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "kept")
	write := func(text string) {
		t.Helper()
		if err := Write(path, func(out io.Writer) error {
			_, err := io.WriteString(out, text)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	mapped, err := Map(path)
	if err != nil {
		t.Fatal(err)
	}
	write("another")
	if got, err := Read(path); string(got) != "another" || err != nil {
		t.Errorf("replaced by %q, %v", got, err)
	}
	if got := string(mapped.Bytes()); got != "one" {
		t.Errorf("what is mapped turned into %q", got)
	}
	open, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	write("the last")
	if got, err := io.ReadAll(open); string(got) != "another" || err != nil {
		t.Errorf("what is open turned into %q, %v", got, err)
	}
	if err := open.Close(); err != nil {
		t.Error(err)
	}
	newer, err := Map(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Remove(path); err != nil {
		t.Errorf("removing what is mapped: %v", err)
	}
	for _, m := range []Mapped{mapped, newer} {
		if err := m.Close(); err != nil {
			t.Error(err)
		}
	}
	left, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range left {
		if !Unfinished(file.Name()) {
			t.Errorf("%s is still there", file.Name())
		}
	}
}
