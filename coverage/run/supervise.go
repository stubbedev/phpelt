package run

import (
	"os"
	"os/exec"
	"os/signal"
	"slices"
)

// supervise runs a command, and passes signals to stop on to it.
func supervise(cmd *exec.Cmd) (interrupted bool, err error) {
	signals := make(chan os.Signal, 4)
	// What is ignored stays so, as nohup has it.
	signal.Notify(signals, slices.DeleteFunc(slices.Clone(stopping), signal.Ignored)...)
	defer signal.Stop(signals)
	pass, finish := grouped(cmd)
	if err := cmd.Start(); err != nil {
		return false, err
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	for {
		select {
		case s := <-signals:
			interrupted = true
			pass(s)
		case err := <-ended:
			// The terminal tells the command as well, which may end before the signal is had here.
			select {
			case <-signals:
				interrupted = true
			default:
			}
			if interrupted {
				finish()
			}
			return interrupted, err
		}
	}
}
