package fake_test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stubbedev/phpelt/internal/fake"
)

func TestProgram(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bin", "told")
	fake.Program(t, path, "echo \"${0##*/}\"\nprintf '%s\\n' \"$@\"\ncat\nexit 3\n")
	args := []string{"", "a b", `T\\A::one|T\B`, `it's "quoted"`, "*", "$HOME", "%PATH%", "^(?:x)$"}
	cmd := exec.Command(path, args...)
	cmd.Stdin = strings.NewReader("typed")
	got, err := cmd.Output()
	if exit, exited := errors.AsType[*exec.ExitError](err); !exited || exit.ExitCode() != 3 {
		t.Errorf("ended with %v", err)
	}
	if want := "told\n" + strings.Join(args, "\n") + "\ntyped"; string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
