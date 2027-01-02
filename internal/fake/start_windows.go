package fake

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	extension = ".exe"
	// argumentsVariable has the arguments as words of the shell, since sh.exe drops backslashes of its command line
	// and expands the patterns in it.
	argumentsVariable = "PHPELT_FAKE_ARGUMENTS"
	prologue          = "eval \"set -- $" + argumentsVariable + "\"\n"
)

// init runs the script beside this program where the program is a copy that startable made.
func init() {
	program, err := os.Executable()
	if err != nil {
		return
	}
	script := strings.TrimSuffix(program, extension)
	if src, err := os.ReadFile(script); err != nil || !strings.HasPrefix(string(src), shebang+prologue) { //nolint:gosec // It is beside this program.
		return
	}
	words := make([]string, 0, len(os.Args))
	for _, arg := range os.Args[1:] {
		words = append(words, "'"+strings.ReplaceAll(arg, "'", `'\''`)+"'")
	}
	cmd := exec.Command("sh", filepath.ToSlash(script)) //nolint:gosec,noctx // It is the script of a test.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), argumentsVariable+"="+strings.Join(words, " "))
	err = cmd.Run()
	if _, exited := errors.AsType[*exec.ExitError](err); err != nil && !exited {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(cmd.ProcessState.ExitCode())
}

// startable puts a copy of this program beside a script, as Windows starts no script by its first line.
func startable(script string) (err error) {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	from, err := os.Open(self) //nolint:gosec // It is this program.
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenFile(script+extension, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700) //nolint:gosec // It is to be run.
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, to.Close()) }()
	_, err = io.Copy(to, from)
	return err
}
