// Command devserver runs the API and landing page locally on :8080 (or
// $PORT), serving static files from ./public on disk. It reads configuration
// from the process environment only. The root main.go is the same server
// with public/ embedded, as deployed on Vercel.
package main

import (
	"context"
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
	defaultPort     = "8080"
	publicDir       = "public"
	shutdownTimeout = 10 * time.Second
)

func main() {
	if err := run(); err != nil {
		slog.Error("devserver failed", "error", err.Error())
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	handler := server.NewMux(server.FromDeps(httpapi.Default()), os.DirFS(publicDir))
	srv := server.New(server.ListenAddr(os.Getenv, defaultPort), handler)
	ln, err := net.Listen("tcp", srv.Addr)
	if err != nil {
		return err
	}
	slog.Info("devserver listening", "addr", srv.Addr)
	return server.Serve(ctx, srv, ln, shutdownTimeout)
}
