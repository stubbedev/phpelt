// Package cli is the command line of phpelt.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"
	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/internal/ui"
)

const (
	name = "phpelt"

	exitOK      = 0
	exitFound   = 1
	exitFailure = 2
	// exitUnmeasurable is for what cannot be measured: by PHP that has no extension for it, or of code
	// that is in no report.
	exitUnmeasurable = 3

	groupCode     = "code"
	groupCoverage = "coverage"
	groupEditor   = "editor"
)

// errFound is what a command gives when it did its work and has something to complain of, which it
// has told already.
var errFound = errors.New("something was found")

// ended is what a command gives that has told all there is to tell, and has an exit code of its own.
type ended int

func (e ended) Error() string { return fmt.Sprintf("exit code %d", int(e)) }

// Machine is what a command knows of where it runs.
type Machine struct {
	Stdin  io.ReadCloser
	Stdout io.WriteCloser
	Stderr io.Writer
	// Out and Err paint what goes to Stdout and Stderr.
	Out, Err ui.Style
	Host     composer.Host
	// Dir is the directory that paths are relative to.
	Dir string
	// Cache is a directory for what can be made again, or empty where there is none.
	Cache   string
	Version string
}

// App has what the commands share.
type App struct {
	Machine
	out, err ui.Style
	// after is what to do once the command is done, the last first: what it shows may refer to projects that are then kept and
	// closed.
	after []func() error
}

// gcPercent is how much garbage there may be for what is used. Nearly all of what an analysis holds it holds to
// its end, so collecting often takes little time and saves a third of the memory.
const (
	gcPercent = 12
	// gcLead is memory that is never touched, so it takes none, and counts as used. A small heap is collected again only
	// once it grew by gcPercent of this too, and not over and over.
	gcLead = 384 << 20
)

// Main runs the command line of the process and gives its exit code: 0 for all is well, 1 for
// something was found, and 2 for the command could not do its work.
func Main(version string) int {
	debug.SetGCPercent(gcPercent)
	lead := make([]byte, gcLead)
	defer runtime.KeepAlive(&lead)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	at := Machine{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		Out: ui.NewStyle(ui.DetectColor(os.Stdout, os.Getenv)), Err: ui.NewStyle(ui.DetectColor(os.Stderr, os.Getenv)),
		Host: composer.OSHost(), Version: version,
	}
	if cache, err := os.UserCacheDir(); err == nil {
		at.Cache = cache
	}
	a := New(at)
	var err error
	if a.Dir, err = os.Getwd(); err != nil {
		a.fail(err)
		return exitFailure
	}
	return a.Run(ctx, os.Args[1:])
}

// New gives the command line on a machine.
func New(at Machine) *App { return &App{Machine: at, out: at.Out, err: at.Err} }

// Run runs one command line and gives its exit code.
func (a *App) Run(ctx context.Context, args []string) int {
	root := a.root()
	root.SetArgs(args)
	code := a.told(root.ExecuteContext(ctx))
	if err := a.cleanUp(); err != nil {
		a.fail(err)
		return exitFailure
	}
	return code
}

// told shows an error and gives the exit code for it.
func (a *App) told(err error) int {
	if ended, is := errors.AsType[ended](err); is {
		return int(ended)
	}
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, errFound):
		return exitFound
	case refused(err):
		a.fail(err)
		return exitFound
	default:
		a.fail(err)
		return exitFailure
	}
}

func (a *App) cleanUp() error {
	var failed []error
	for _, do := range slices.Backward(a.after) {
		failed = append(failed, do())
	}
	a.after = nil
	return errors.Join(failed...)
}

func (a *App) fail(err error) {
	fmt.Fprintf(a.Stderr, "%s %v\n", a.err.Paint("error:", ui.Bold, ui.Red), err)
}

func (a *App) warn(of string) {
	fmt.Fprintf(a.Stderr, "%s %s\n", a.err.Paint("warning:", ui.Bold, ui.Yellow), of)
}

func (a *App) root() *cobra.Command {
	root := &cobra.Command{
		Use:   name,
		Short: "Analyze, fix and format PHP, in the terminal and in the editor",
		Long: `phpelt, PHP Extended Language Tools, analyzes, fixes and formats PHP,
and is a language server for editors.

It reads the configuration that a project has for PHPStan, Psalm, Pint or mago,
and runs the code of the project only with "coverage run" and "coverage check".

Exit codes:
  0  all is well
  1  something was found
  2  the command could not do its work

coverage run gives the exit code of the tests, or 3 where PHP cannot measure. coverage gate
gives 3 where it found nothing, but cannot tell of all that changed, and so does coverage
check, also where the tests pass and PHP cannot measure.`,
		Version:       a.Version,
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          onlyCommands,
		RunE:          showHelp,
	}
	a.installHelp(root)
	root.SetIn(a.Stdin)
	root.SetOut(a.Stdout)
	root.SetErr(a.Stderr)
	root.AddGroup(&cobra.Group{ID: groupCode, Title: "Code:"}, &cobra.Group{ID: groupCoverage, Title: "Coverage:"}, &cobra.Group{ID: groupEditor, Title: "Editor:"})
	root.AddCommand(a.analyzeCmd(), a.fixCmd(), a.formatCmd(), a.usesCmd(), a.graphCmd(), a.coverageCmd(), a.lspCmd())
	return root
}

// onlyCommands is for a command that has others and does nothing itself.
func onlyCommands(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("no such command: %q", strings.Join(append(strings.Fields(cmd.CommandPath())[1:], args[0]), " "))
	}
	return nil
}

func showHelp(cmd *cobra.Command, _ []string) error { return cmd.Help() }
