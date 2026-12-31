package check

import (
	"errors"
	"os"
	"time"
)

// again is how long to wait before the lock is tried again.
const again = 50 * time.Millisecond

var errStopped = errors.New("stopped")

// hold locks a file until it is closed, which the system also does for a process that is killed.
func hold(done <-chan struct{}, file *os.File, waiting func()) error {
	for told := false; ; {
		held, err := try(file)
		if held || err != nil {
			return err
		}
		if !told {
			told = true
			waiting()
		}
		select {
		case <-done:
			return errStopped
		case <-time.After(again):
		}
	}
}
