// Command phpelt is a language server for PHP.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"syscall"
	"time"

	"github.com/stubbedev/phpkit/composer"

	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/server"
)

const dialTimeout = 10 * time.Second

// version is set by the build.
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "phpelt:", err)
		os.Exit(1)
	}
}

func run() error {
	stdio := flag.Bool("stdio", false, "talk over standard input and output, which is the default")
	socket := flag.Int("socket", 0, "connect to the client at this `port` of the machine")
	pipe := flag.String("pipe", "", "connect to the client at this `path` of a Unix socket")
	_ = flag.Int("clientProcessId", 0, "the `process` of the client, whose connection ends with it")
	show := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *show {
		fmt.Println(version)
		return nil
	}
	if flag.NArg() > 0 {
		return fmt.Errorf("not known: %q", flag.Args())
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stream, err := connect(ctx, *stdio, *socket, *pipe)
	if err != nil {
		return err
	}
	debug.SetGCPercent(50)
	on := server.Machine{Host: composer.OSHost()}
	if cache, err := os.UserCacheDir(); err == nil {
		on.Cache = filepath.Join(cache, "phpelt")
	}
	err = server.New(jsonrpc.NewStream(stream), on, version).Serve(ctx)
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func connect(ctx context.Context, stdio bool, port int, pipe string) (io.ReadWriteCloser, error) {
	d := net.Dialer{Timeout: dialTimeout}
	switch {
	case stdio && (port != 0 || pipe != ""), port != 0 && pipe != "":
		return nil, errors.New("only one of -stdio, -socket and -pipe can be used")
	case port != 0:
		return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	case pipe != "":
		return d.DialContext(ctx, "unix", pipe)
	}
	return standard{}, nil
}

// standard is the standard input and output of the process.
type standard struct{}

func (standard) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (standard) Write(p []byte) (int, error) { return os.Stdout.Write(p) }
func (standard) Close() error                { return errors.Join(os.Stdin.Close(), os.Stdout.Close()) }
