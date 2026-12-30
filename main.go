// Command phpelt analyzes, fixes and formats PHP, and is a language server for it.
package main

import (
	"os"

	"github.com/stubbedev/phpelt/internal/cli"
)

// version is set by the build.
var version = "dev"

func main() { os.Exit(cli.Main(version)) }
