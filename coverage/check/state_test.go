package check_test

import (
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stubbedev/phpelt/coverage/check"
)

func open(t *testing.T, dir string) *check.Store {
	t.Helper()
	store, err := check.Open(t.Context().Done(), dir, func() { t.Error("waits") })
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestOneAtATime(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "new", "state")
	first := open(t, dir)
	stopped := make(chan struct{})
	close(stopped)
	if _, err := check.Open(stopped, dir, func() {}); err == nil {
		t.Error("opened while another has it")
	}
	waits, got := make(chan struct{}), make(chan error, 1)
	go func() {
		second, err := check.Open(t.Context().Done(), dir, func() { close(waits) })
		if err == nil {
			err = second.Close()
		}
		got <- err
	}()
	<-waits
	select {
	case err := <-got:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-got; err != nil {
		t.Error(err)
	}
}

func TestStateNamesItsReport(t *testing.T) {
	dir := t.TempDir()
	store := open(t, dir)
	defer func() {
		if err := store.Close(); err != nil {
			t.Error(err)
		}
	}()
	if state, err := store.Load(); state != nil || err != nil {
		t.Errorf("%v, %v before the first", state, err)
	}
	write := func(text string) string {
		name, err := store.Report(func(out io.Writer) error { _, err := io.WriteString(out, text); return err })
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	save := func(name string) {
		if err := store.Save(&check.State{Measured: &check.Measured{Report: name}}); err != nil {
			t.Fatal(err)
		}
	}
	one := write("one")
	save(one)
	two := write("two")
	// A check that is killed here leaves the state with the report that it is of.
	state, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if src, err := os.ReadFile(store.Path(state.Measured.Report)); err != nil || string(src) != "one" {
		t.Errorf("%s, %v", src, err)
	}
	save(two)
	if _, err := os.Stat(store.Path(one)); !os.IsNotExist(err) {
		t.Errorf("the report before is still there: %v", err)
	}
	if src, err := os.ReadFile(store.Path(two)); err != nil || string(src) != "two" {
		t.Errorf("%s, %v", src, err)
	}
}
