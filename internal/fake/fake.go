// Package fake writes programs that stand for others in tests.
package fake

import (
	"os"
	"path/filepath"
	"testing"
)

// shebang begins a script that the system runs with the shell.
const shebang = "#!/bin/sh\n"

// Program writes a program that runs a script of the shell, by a name as what it stands for has it.
func Program(tb testing.TB, path, script string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		tb.Fatal(err)
	}
	for name, src := range written(path, shebang+script) {
		if err := os.WriteFile(name, []byte(src), 0o700); err != nil { //nolint:gosec // It is to be run.
			tb.Fatal(err)
		}
	}
}
