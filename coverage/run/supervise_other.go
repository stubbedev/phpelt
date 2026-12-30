//go:build !unix

package run

import (
	"os"
	"os/exec"
)

var stopping = []os.Signal{os.Interrupt}

// grouped leaves it to the console to signal the command, which it does for all that is attached to it.
func grouped(*exec.Cmd) (pass func(os.Signal), finish func()) {
	return func(os.Signal) {}, func() {}
}

func codeOf(of *os.ProcessState) int { return of.ExitCode() }
