// Command pg-mcp serves the read-only PostgreSQL MCP endpoint.
package main

import (
	"context"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"pg-mcp/internal/config"
	"pg-mcp/internal/server"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stderr, nil)))

	path := flag.String("config", "config.yaml", "path to the YAML configuration")
	listen := flag.String("listen", "", "override server.listen from the YAML configuration")
	flag.Parse()
	if err := run(*path, *listen); err != nil {
		slog.Error("pg-mcp stopped", "error", err)
		os.Exit(1)
	}
}

func run(path, listen string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if listen != "" {
		cfg.Server.Listen = listen
	}
	handler, err := server.New(cfg)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              cfg.Server.Listen,
		Handler:           handler,
		ErrorLog:          slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      cfg.Server.QueryTimeout + 30*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errs := make(chan error, 1)
	go func() {
		slog.Info("serving pg-mcp", "address", srv.Addr)
		errs <- srv.ListenAndServe()
	}()
	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdown)
	}
}
