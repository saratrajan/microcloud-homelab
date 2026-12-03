// Command travel-flights serves a small read-only flights catalogue.
//
// It follows the conventions of Canonical's Go 12-factor (go-framework)
// charm: listen on APP_PORT (default 8080) and expose Prometheus metrics at
// APP_METRICS_PATH on APP_METRICS_PORT (default /metrics on the main port).
package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

// Set at build time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	if err := run(log); err != nil {
		log.Error("exiting", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		return err
	}
	a := newApp(log, newStore(), version, commit)

	var servers []*http.Server
	if cfg.metricsPort == cfg.port {
		servers = append(servers, newServer(cfg.port, a.handler(cfg.metricsPath)))
	} else {
		metrics := http.NewServeMux()
		metrics.Handle("GET "+cfg.metricsPath, a.metricsHandler())
		servers = append(servers,
			newServer(cfg.port, a.handler("")),
			newServer(cfg.metricsPort, metrics))
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Buffered so every listener goroutine can report and exit, including
	// the http.ErrServerClosed each one returns after Shutdown.
	failed := make(chan error, len(servers))
	for _, s := range servers {
		go func() { failed <- s.ListenAndServe() }()
	}
	log.Info("listening", "port", cfg.port, "metrics_port", cfg.metricsPort,
		"metrics_path", cfg.metricsPath, "version", version, "commit", commit)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(shutdownCtx); err != nil {
			return err
		}
	}
	return nil
}

func newServer(port string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              net.JoinHostPort("", port),
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
	}
}
