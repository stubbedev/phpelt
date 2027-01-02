package composer_test

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

const (
	assetPrefix = "phpelt-v"

	echoes = "echo"
	waits  = "wait"
	dies   = "die"

	ready        = "ready"
	echoExit     = 5
	signalExit   = 7
	shellSignals = 128
)

// TestMain lets this program stand for the binaries of a release, which is what it is a copy of by its name.
func TestMain(m *testing.M) {
	if strings.HasPrefix(filepath.Base(os.Args[0]), assetPrefix) {
		os.Exit(standIn(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func standIn(args []string) int {
	switch args[0] {
	case echoes:
		err := json.NewEncoder(os.Stdout).Encode(args[1:])
		if err == nil {
			_, err = io.Copy(os.Stderr, os.Stdin)
		}
		if err == nil {
			return echoExit
		}
	case waits:
		told := make(chan os.Signal, 1)
		signal.Notify(told, syscall.SIGTERM)
		fmt.Println(ready)
		<-told
		return signalExit
	case dies:
		self, err := os.FindProcess(os.Getpid())
		if err == nil {
			err = self.Kill()
		}
		if err == nil {
			select {}
		}
	}
	return 1
}
