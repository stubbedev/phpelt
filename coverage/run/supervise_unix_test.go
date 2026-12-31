//go:build unix

package run

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestStopping has the command start a process that does not obey, as nothing of a run is to stay.
func TestStopping(t *testing.T) {
	dir := t.TempDir()
	r := &Run{workDir: dir, lines: [][]string{{"sh", "-c", `sh -c 'trap "" INT TERM; echo $$ > child; mv child started; while :; do sleep 1; done' & wait`}, {"touch", "after"}}}
	started := filepath.Join(dir, "started")
	go func() {
		for !exists(started) {
			time.Sleep(10 * time.Millisecond)
		}
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	ending, err := r.Start(t.Context(), Streams{In: strings.NewReader("")})
	if err != nil || !ending.Interrupted || ending.Code != 128+int(syscall.SIGTERM) {
		t.Fatalf("%+v, %v", ending, err)
	}
	if exists(filepath.Join(dir, "after")) {
		t.Error("the next command ran")
	}
	pid, err := os.ReadFile(started)
	if err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(5 * time.Second); exists(filepath.Join("/proc", strings.TrimSpace(string(pid)))); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("what the command started is still there")
		}
	}
}

// TestUnmeasured has several commands, of which each runs and the first that fails tells the code.
func TestUnmeasured(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "php"), []byte("#!/bin/sh\nprintf \"%s\\n\" \"$*\"\nexit ${3#a}\n"), 0o700); err != nil {
		t.Fatal(err)
	}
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
