package run

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

// stopped is the exit code of what is ended here, as that of a program that Ctrl+C ends.
const stopped = uint32(windows.STATUS_CONTROL_C_EXIT)

var stopping = []os.Signal{os.Interrupt}

// group is a command with what it starts, which Windows ends together only in a job.
type group struct {
	process *os.Process
	job     windows.Handle
}

func start(cmd *exec.Cmd) (*group, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("making a job for %s: %w", cmd.Path, err)
	}
	g := &group{job: job}
	if err := cmd.Start(); err != nil {
		g.close()
		return nil, err
	}
	g.process = cmd.Process
	var refused error
	err = g.process.WithHandle(func(process uintptr) { refused = windows.AssignProcessToJobObject(job, windows.Handle(process)) })
	// One that has ended already is in no job.
	if err = errors.Join(err, refused); err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		err = errors.Join(fmt.Errorf("taking %s into a job: %w", cmd.Path, err), g.process.Kill())
		_ = cmd.Wait()
		g.close()
		return nil, err
	}
	return g, nil
}

// pass leaves it to the console to signal the command, which it does for all that is attached to it.
func (g *group) pass(os.Signal) {}

// end ends the command, as there is no way to ask it to.
func (g *group) end() { _ = g.process.Kill() }

// finish ends all that is left.
func (g *group) finish() { _ = windows.TerminateJobObject(g.job, stopped) }

func (g *group) close() { _ = windows.CloseHandle(g.job) }

func codeOf(of *os.ProcessState) int { return of.ExitCode() }
