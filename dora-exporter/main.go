// Command dora-exporter derives DORA metrics (deployment frequency, lead time,
// change failure rate, time to restore) for Juju applications and serves them
// to Prometheus.
//
// Juju has no event stream to subscribe to, so it polls `juju status` and
// works out what happened from the difference between polls. State is kept in
// memory: a restart takes a new baseline.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "dora-exporter"

// Set at build time with -ldflags "-X main.version=... -X main.commit=...".
var (
	version = "dev"
	commit  = "unknown"
)

type config struct {
	models        []string
	apps          []string
	listen        string
	interval      time.Duration
	failureWindow time.Duration
	juju          string
}

func parseFlags(args []string) (config, error) {
	var cfg config
	fs := flag.NewFlagSet(serviceName, flag.ExitOnError)
	models := fs.String("models", "travel-lab,travel-prod", "comma-separated Juju model names")
	apps := fs.String("apps", "travel-flights,travel-hotels", "comma-separated application names to track")
	fs.StringVar(&cfg.listen, "listen", ":9099", "address to serve /metrics and /healthz on")
	fs.DurationVar(&cfg.interval, "interval", 15*time.Second, "poll interval")
	fs.DurationVar(&cfg.failureWindow, "failure-window", 5*time.Minute,
		"how long a deployment has to become healthy before it counts as failed")
	fs.StringVar(&cfg.juju, "juju", "juju", "path of the juju binary")
	fs.Parse(args) // exits on a bad flag

	cfg.models, cfg.apps = splitList(*models), splitList(*apps)
	switch {
	case len(cfg.models) == 0:
		return config{}, errors.New("--models must name at least one model")
	case len(cfg.apps) == 0:
		return config{}, errors.New("--apps must name at least one application")
	case cfg.interval <= 0:
		return config{}, errors.New("--interval must be positive")
	}
	return cfg, nil
}

func splitList(s string) []string {
	var out []string
	for _, item := range strings.Split(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

func main() {
	log := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With("service", serviceName)
	if err := run(log); err != nil {
		log.Error("exiting", "error", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		return err
	}
	t := newTracker(log, cfg.models, cfg.apps, cfg.failureWindow)
	srv := &http.Server{
		Addr:              cfg.listen,
		Handler:           handler(t.registry),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	status := jujuCLI(cfg.juju)
	go pollLoop(ctx, cfg.interval, func() { pollOnce(ctx, status, t, cfg.models) })
	log.Info("listening", "addr", cfg.listen, "models", cfg.models, "apps", cfg.apps,
		"interval", cfg.interval.String(), "failure_window", cfg.failureWindow.String(),
		"version", version, "commit", commit)

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
		log.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// pollLoop calls poll at once and then every interval, until ctx is done.
func pollLoop(ctx context.Context, interval time.Duration, poll func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		poll()
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}

// pollOnce fetches the status of every model and feeds it to the tracker. The
// models are polled one after the other, which keeps the tracker
// single-threaded.
func pollOnce(ctx context.Context, status statusFunc, t *tracker, models []string) {
	for _, model := range models {
		st, err := status(ctx, model)
		switch {
		case ctx.Err() != nil:
			return // shutting down: a killed juju is not a poll error
		case err != nil:
			t.pollFailed(model, err)
		default:
			t.observe(model, st, time.Now())
		}
	}
}

func handler(registry *prometheus.Registry) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", promhttp.HandlerFor(registry, promhttp.HandlerOpts{}))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"status": "ok", "service": serviceName})
	})
	return mux
}
