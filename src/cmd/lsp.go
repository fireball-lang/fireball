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

			conn := jsonrpc2.NewConn(stream, jsonrpc2.WithCodec(lspCodec{}))
			client := protocol.ClientDispatcher(conn)
			ctx := protocol.WithClient(context.Background(), client)

			server.Client = client

			handler := protocol.ServerHandler(lsp.Guarded(server), jsonrpc2.MethodNotFoundHandler)
			async := jsonrpc2.AsyncHandler(handler)

			conn.Go(ctx, protocol.CancelHandler(func(ctx context.Context, req *jsonrpc2.Request) (any, error) {
				switch req.Method() {
				case protocol.MethodTextDocumentDidOpen, protocol.MethodTextDocumentDidChange, protocol.MethodTextDocumentDidClose:
					return handler(ctx, req)
				default:
					return async(ctx, req)
				}
			}))

			logger.Info("Connected")
			<-conn.Done()

			return nil
		}),
	}

	cmd.Flags().Uint16VarP(&port, "port", "p", 0, "use a TCP connection with the specified port instead of STDIO")
	cmd.Flags().VarP(&targetOs, "target", "t", "override the target OS")

	return cmd
}

type lspCodec struct{}

func (lspCodec) Marshal(v any) ([]byte, error) {
	switch m := v.(type) {
	case jsonrpc2.RawMessage:
		if m == nil {
			return []byte("null"), nil
		}
		return m, nil
	case *jsonrpc2.RawMessage:
		if m == nil || *m == nil {
			return []byte("null"), nil
		}
		return *m, nil
	}

	return protocol.Marshal(v)
}

func (lspCodec) Unmarshal(data []byte, v any) error {
	if p, ok := v.(*jsonrpc2.RawMessage); ok {
		*p = append(jsonrpc2.RawMessage(nil), data...)
		return nil
	}

	return protocol.Unmarshal(data, v)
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
