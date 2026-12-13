package main

import (
	"context"
	"fireball/cfg"
	"fireball/core"
	"fireball/lsp"
	"log/slog"
	"os"
	"strconv"

	"go.lsp.dev/jsonrpc2"
	"go.lsp.dev/protocol"

	"net"

	"github.com/spf13/cobra"
)

func getLspCmd() *cobra.Command {
	port := uint16(0)
	targetOs := TargetOsValue{Value: cfg.GetHost().TargetOs}

	cmd := &cobra.Command{
		Use:   "lsp",
		Short: "Starts a language server",
		RunE: runE(func(cmd *cobra.Command, args []string) error {
			core.EndProfiler()

			stream, logger, err := getStream(port)
			if err != nil {
				return err
			}

			slog.SetDefault(logger)

			server := &lsp.Server{}
			server.Logger = logger

			server.Env = cfg.GetHost()
			server.Env.TargetOs = targetOs.Value
			server.Env.ComputeDerived()

			_, conn, client := protocol.NewServer(protocol.WithLogger(context.Background(), logger), lsp.Guarded(server), stream)

			server.Client = client

			logger.Info("Connected")
			<-conn.Done()

			return nil
		}),
	}

	cmd.Flags().Uint16VarP(&port, "port", "p", 0, "use a TCP connection with the specified port instead of STDIO")
	cmd.Flags().VarP(&targetOs, "target", "t", "override the target OS")

	return cmd
}

type stdioRWC struct{}

func (s stdioRWC) Read(p []byte) (int, error)  { return os.Stdin.Read(p) }
func (s stdioRWC) Write(p []byte) (int, error) { return os.Stdout.Write(p) }

func (s stdioRWC) Close() error { return os.Stdin.Close() }

func getStream(port uint16) (jsonrpc2.Stream, *slog.Logger, error) {
	// STDIO
	if port == 0 {
		logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
		return jsonrpc2.NewStream(stdioRWC{}), logger, nil
	}

	// TCP
	logger := slog.Default()
	logger.Info("Listening on :" + strconv.Itoa(int(port)))

	listener, err := net.Listen("tcp", ":"+strconv.Itoa(int(port)))
	if err != nil {
		return nil, nil, err
	}

	//goland:noinspection GoUnhandledErrorResult
	defer listener.Close()

	conn, err := listener.Accept()
	if err != nil {
		return nil, nil, err
	}

	return jsonrpc2.NewStream(conn), logger, nil
}
