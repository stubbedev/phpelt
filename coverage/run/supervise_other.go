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

// end ends a process, as there is no way to ask it to.
func end(p *os.Process) { _ = p.Kill() }

func codeOf(of *os.ProcessState) int { return of.ExitCode() }
