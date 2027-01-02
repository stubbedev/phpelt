package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"slices"
	"sync"
	"time"
)

// within runs a command to its end, or until ctx is over, when it and what it started are stopped.
func within(ctx context.Context, cmd *exec.Cmd) (Ending, error) {
	if ctx.Err() != nil {
		return Ending{}, context.Cause(ctx)
	}
	cmd.WaitDelay = grace
	ending, err := ended(cmd, ctx.Done())
	if ctx.Err() != nil {
		return ending, context.Cause(ctx)
	}
	return ending, err
}

func ended(cmd *exec.Cmd, stop <-chan struct{}) (Ending, error) {
	interrupted, err := supervise(cmd, stop)
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		return Ending{}, err
	}
	return Ending{Code: codeOf(cmd.ProcessState), Interrupted: interrupted}, nil
}

// grace is how long what a command that was stopped has started may take to end.
const grace = 2 * time.Second

// supervise runs a command, and passes signals to stop on to it. It is told to stop as well once stop is closed.
func supervise(cmd *exec.Cmd, stop <-chan struct{}) (interrupted bool, err error) {
	signals := make(chan os.Signal, 4)
	// What is ignored stays so, as nohup has it.
	signal.Notify(signals, slices.DeleteFunc(slices.Clone(stopping), signal.Ignored)...)
	defer signal.Stop(signals)
	running, err := start(cmd)
	if err != nil {
		return false, err
	}
	defer running.close()
	var finishing sync.WaitGroup
	defer finishing.Wait()
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for {
		select {
		case <-stop:
			interrupted, stop = true, nil
			running.end()
			finishing.Go(running.finish)
		case s := <-signals:
			interrupted = true
			running.pass(s)
		case err := <-ended:
			// The terminal tells the command as well, which may end before the signal is had here.
			select {
			case <-signals:
				interrupted = true
			default:
			}
			if interrupted {
				running.finish()
			}
			return interrupted, err
		}
	}
}
