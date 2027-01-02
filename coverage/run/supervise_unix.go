//go:build unix

package run

import (
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

var stopping = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}

// group is a command with what it starts.
//
// In the foreground of a terminal it stays in the group of this process, as the terminal signals that and lets
// only that read. Elsewhere it has a group of its own, which is signalled as a whole.
type group struct {
	process *os.Process
	own     bool
}

func start(cmd *exec.Cmd) (*group, error) {
	own := !inForeground()
	if own {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &group{process: cmd.Process, own: own}, nil
}

func (g *group) signal(s syscall.Signal) error { return syscall.Kill(-g.process.Pid, s) }

// pass has a signal come to the command and to what it starts.
func (g *group) pass(s os.Signal) {
	if g.own {
		_ = g.signal(s.(syscall.Signal))
	} else if s != syscall.SIGINT && s != syscall.SIGQUIT {
		_ = g.process.Signal(s)
	}
}

// end asks the command to end.
func (g *group) end() { _ = g.process.Signal(syscall.SIGTERM) }

// finish ends all that is left.
func (g *group) finish() {
	if !g.own || g.signal(syscall.SIGTERM) != nil {
		return
	}
	for until := time.Now().Add(grace); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
		if g.signal(0) != nil {
			return
		}
	}
	_ = g.signal(syscall.SIGKILL)
}

func (g *group) close() {}

func inForeground() bool {
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		return false
	}
	defer terminal.Close()
	group, err := unix.IoctlGetInt(int(terminal.Fd()), unix.TIOCGPGRP)
	return err == nil && group == syscall.Getpgrp()
}

// codeOf gives the exit code of a process as a shell does.
func codeOf(of *os.ProcessState) int {
	const signalled = 128
	if status, is := of.Sys().(syscall.WaitStatus); is && status.Signaled() {
		return signalled + int(status.Signal())
	}
	return of.ExitCode()
}
