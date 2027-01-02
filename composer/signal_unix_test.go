//go:build !windows

package composer_test

import (
	"bufio"
	"errors"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
)

func TestSignals(t *testing.T) {
	project := install(t, version)
	t.Setenv(binaryVariable, filepath.Join(release(t, version), asset(version)))

	t.Run("one to the launcher reaches the binary", func(t *testing.T) {
		needsExec(t)
		cmd := launcher(t, project, "", waits)
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		if said, err := bufio.NewReader(out).ReadString('\n'); err != nil || said != ready+"\n" {
			t.Errorf("said %q: %v", said, err)
		}
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Error(err)
		}
		if err := cmd.Wait(); cmd.ProcessState.ExitCode() != signalExit {
			t.Errorf("ended with %v", err)
		}
	})
	t.Run("one that ends the binary ends the launcher", func(t *testing.T) {
		needsExec(t)
		exit, exited := errors.AsType[*exec.ExitError](launcher(t, project, "", dies).Run())
		if !exited {
			t.Fatal("ended well")
		}
		if status, is := exit.Sys().(syscall.WaitStatus); !is || status.Signal() != syscall.SIGKILL {
			t.Errorf("ended with %v", exit)
		}
	})
	t.Run("one that ends a process is told as shells do", func(t *testing.T) {
		if _, told, exit := finish(t, launcher(t, project, "pcntl_exec", dies)); exit != shellSignals+int(syscall.SIGKILL) {
			t.Errorf("exit %d: %s", exit, told)
		}
	})
}

func needsExec(t *testing.T) {
	t.Helper()
	if exec.Command("php", "-r", "exit(function_exists('pcntl_exec') ? 0 : 1);").Run() != nil {
		t.Skip("PHP has no pcntl to become the binary with")
	}
}
