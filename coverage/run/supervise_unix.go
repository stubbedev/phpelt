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

// grace is how long what a command that was stopped has started may take to end.
const grace = 2 * time.Second

// grouped gives how a signal comes to a command and to what it starts, and what ends all that is left of it.
//
// In the foreground of a terminal it stays in the group of this process, as the terminal signals that and lets
// only that read. Elsewhere it has a group of its own, which is signalled as a whole.
func grouped(cmd *exec.Cmd) (pass func(os.Signal), finish func()) {
	if inForeground() {
		return func(s os.Signal) {
			if s != syscall.SIGINT && s != syscall.SIGQUIT {
				_ = cmd.Process.Signal(s)
			}
		}, func() {}
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	group := func(s syscall.Signal) error { return syscall.Kill(-cmd.Process.Pid, s) }
	return func(s os.Signal) { _ = group(s.(syscall.Signal)) }, func() {
		if group(syscall.SIGTERM) != nil {
			return
		}
		for until := time.Now().Add(grace); time.Now().Before(until); time.Sleep(20 * time.Millisecond) {
			if group(0) != nil {
				return
			}
		}
		_ = group(syscall.SIGKILL)
	}
}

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
