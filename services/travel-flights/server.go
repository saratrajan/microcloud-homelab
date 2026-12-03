package main

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const serviceName = "travel-flights"

type app struct {
	log      *slog.Logger
	store    *store
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

func newApp(log *slog.Logger, st *store, version, commit string) *app {
	a := &app{
		log:      log,
		store:    st,
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total",
			Help: "HTTP requests handled, by route, method and status code.",
		}, []string{"route", "method", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency in seconds, by route and method.",
			Buckets: prometheus.DefBuckets,
		}, []string{"route", "method"}),
	}

	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "travel_build_info",
		Help: "Build metadata. The value is always 1.",
	}, []string{"service", "version", "commit"})
	buildInfo.WithLabelValues(serviceName, version, commit).Set(1)

	items := prometheus.NewGauge(prometheus.GaugeOpts{
		Name:        "travel_catalog_items",
		Help:        "Number of items in the in-memory catalogue.",
		ConstLabels: prometheus.Labels{"service": serviceName},
	})
	items.Set(float64(len(st.flights)))

	// The Go and process collectors feed the "Go Operator" Grafana dashboard
	// that the go-framework charm ships.
	a.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		a.requests, a.duration, buildInfo, items,
	)
	return a
}

// handler returns the API routes. If metricsPath is not empty the metrics
// endpoint is served on the same mux; pass "" when metrics has its own port.
func (a *app) handler(metricsPath string) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /flights", a.instrument("/flights", a.listFlights))
	mux.Handle("GET /flights/{id}", a.instrument("/flights/{id}", a.getFlight))
	mux.HandleFunc("GET /healthz", a.healthz)
	if metricsPath != "" {
		mux.Handle("GET "+metricsPath, a.metricsHandler())
	}
	return mux
}

func (a *app) metricsHandler() http.Handler {
	return promhttp.HandlerFor(a.registry, promhttp.HandlerOpts{})
}

func (a *app) listFlights(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	flights := a.store.list(q.Get("origin"), q.Get("destination"))
	a.writeJSON(w, http.StatusOK, map[string]any{"count": len(flights), "flights": flights})
}

func (a *app) getFlight(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	flight, ok := a.store.get(id)
	if !ok {
		a.writeJSON(w, http.StatusNotFound, map[string]string{"error": fmt.Sprintf("flight %q not found", id)})
		return
	}
	a.writeJSON(w, http.StatusOK, flight)
}

func (a *app) healthz(w http.ResponseWriter, _ *http.Request) {
	a.writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "service": serviceName})
}

func (a *app) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		a.log.Error("write response", "error", err)
	}
}

// instrument records request count and latency under a fixed route label
// (the pattern, not the raw path, so label cardinality stays bounded) and
// writes one access-log line per request.
func (a *app) instrument(route string, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		next(rec, r)
		elapsed := time.Since(start)

		a.requests.WithLabelValues(route, r.Method, strconv.Itoa(rec.status)).Inc()
		a.duration.WithLabelValues(route, r.Method).Observe(elapsed.Seconds())
		a.log.Info("request",
			"route", route, "path", r.URL.Path, "method", r.Method,
			"status", rec.status, "duration_ms", float64(elapsed.Microseconds())/1000)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}
