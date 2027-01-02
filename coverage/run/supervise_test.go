package run

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stubbedev/phpelt/internal/fake"
)

// TestCancelling has the command start a process that goes on by itself, as nothing of a run is to stay.
func TestCancelling(t *testing.T) {
	dir := t.TempDir()
	alive := filepath.Join(dir, "alive")
	r := &Run{workDir: dir, lines: [][]string{{"sh", "-c", `sh -c 'while :; do echo >> alive; sleep 0.1; done' & wait`}}}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for !exists(alive) {
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
	}()
	if _, err := r.Within(ctx, Streams{In: strings.NewReader("")}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	size := func() int64 {
		is, err := os.Stat(alive)
		if err != nil {
			t.Fatal(err)
		}
		return is.Size()
	}
	before := size()
	time.Sleep(time.Second)
	if after := size(); after != before {
		t.Errorf("what the command started goes on: it wrote %d bytes since", after-before)
	}
}

// TestUnmeasured has several commands, of which each runs and the first that fails tells the code.
func TestUnmeasured(t *testing.T) {
	dir := t.TempDir()
	fake.Program(t, filepath.Join(dir, "php"), "printf \"%s\\n\" \"$*\"\nexit ${3#a}\n")
	line := func(code string) []string { return []string{"./php", "a" + code} }
	r, err := Tests{Dir: dir, Settings: []string{"b=1"}, Commands: [][]string{line("0"), line("4"), line("5")}}.Unmeasured()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	ending, err := r.Start(t.Context(), Streams{In: strings.NewReader(""), Out: &out})
	if err != nil || ending != (Ending{Code: 4}) || out.String() != "-d b=1 a0\n-d b=1 a4\n-d b=1 a5\n" {
		t.Errorf("%+v, %v: %s", ending, err, out.String())
	}
	if err := r.Close(); err != nil {
		t.Error(err)
	}
}
