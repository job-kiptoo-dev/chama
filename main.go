// Command chama is the production server deployed on Vercel with the Go
// preset: one long-running process listening on $PORT (default 3000). The
// landing page and, when present at build time, chama.apk are embedded from
// public/. Configuration comes from the process environment only.
package main

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"chama/pkg/httpapi"
	"chama/pkg/server"
)

const (
	defaultPort     = "3000"
	shutdownTimeout = 10 * time.Second
)

//go:embed public
var publicFS embed.FS

func main() {
	if err := run(); err != nil {
		slog.Error("server failed", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	static, err := staticFS()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	handler := server.NewMux(server.FromDeps(httpapi.Default()), static)
	srv := server.New(server.ListenAddr(os.Getenv, defaultPort), handler)
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	slog.Info("server listening", "addr", srv.Addr)
	return server.Serve(ctx, srv, ln, shutdownTimeout)
}

// staticFS returns the embedded public/ directory rooted at its contents.
func staticFS() (fs.FS, error) {
	sub, err := fs.Sub(publicFS, "public")
	if err != nil {
		return nil, fmt.Errorf("embedded public dir: %w", err)
	}
	return sub, nil
}
