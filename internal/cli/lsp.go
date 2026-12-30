package cli

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/stubbedev/phpelt/jsonrpc"
	"github.com/stubbedev/phpelt/server"
)

const (
	dialTimeout = 10 * time.Second
	// serverGC trades some processor time for memory in a process that lives as long as the editor.
	serverGC = 50

	flagStdio   = "stdio"
	flagSocket  = "socket"
	flagPipe    = "pipe"
	flagProcess = "clientProcessId"
)

func (a *App) lspCmd() *cobra.Command {
	var port int
	var pipe string
	cmd := &cobra.Command{
		Use:     "lsp",
		Short:   "Run the language server",
		Long:    "Run the language server, on standard input and output unless a flag says otherwise.",
		GroupID: groupEditor,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			stream, err := a.connect(cmd.Context(), port, pipe)
			if err != nil {
				return err
			}
			debug.SetGCPercent(serverGC)
			on := server.Machine{Host: a.Host}
			if a.Cache != "" {
				on.Cache = filepath.Join(a.Cache, name)
			}
			err = server.New(jsonrpc.NewStream(stream), on, a.Version).Serve(cmd.Context())
			if errors.Is(err, context.Canceled) {
				return nil
			}
			return err
		},
	}
	cmd.Flags().Bool(flagStdio, false, "talk over standard input and output, which is the default")
	cmd.Flags().IntVar(&port, flagSocket, 0, "connect to the client at this `port` of the machine")
	cmd.Flags().StringVar(&pipe, flagPipe, "", "connect to the client at this `path` of a Unix socket")
	cmd.Flags().Int(flagProcess, 0, "the `process` of the client, whose connection ends with it")
	cmd.MarkFlagsMutuallyExclusive(flagStdio, flagSocket, flagPipe)
	return cmd
}

func (a *App) connect(ctx context.Context, port int, pipe string) (io.ReadWriteCloser, error) {
	d := net.Dialer{Timeout: dialTimeout}
	switch {
	case port != 0:
		return d.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	case pipe != "":
		return d.DialContext(ctx, "unix", pipe)
	}
	return standard{a.Stdin, a.Stdout}, nil
}

// standard is the standard input and output of the process.
type standard struct {
	in  io.ReadCloser
	out io.WriteCloser
}

func (s standard) Read(p []byte) (int, error)  { return s.in.Read(p) }
func (s standard) Write(p []byte) (int, error) { return s.out.Write(p) }
func (s standard) Close() error                { return errors.Join(s.in.Close(), s.out.Close()) }
