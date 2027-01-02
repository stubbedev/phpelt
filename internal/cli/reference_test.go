package cli_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stubbedev/phpelt/internal/cli"
)

// TestReference holds the page of the documentation that has the help of every command to that help.
func TestReference(t *testing.T) {
	path := filepath.Join("..", "..", "docs", "commands.md")
	want := cli.Reference()
	if *update {
		if err := os.WriteFile(path, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Errorf("%s is not the help of the commands: run `just reference`", path)
	}
}
