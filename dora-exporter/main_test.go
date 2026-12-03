package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func TestParseFlags(t *testing.T) {
	defaults := config{
		models:        []string{"travel-lab", "travel-prod"},
		apps:          []string{"travel-flights", "travel-hotels"},
		listen:        ":9099",
		interval:      15 * time.Second,
		failureWindow: 5 * time.Minute,
		juju:          "juju",
	}
	tests := []struct {
		name    string
		args    []string
		want    config
		wantErr bool
	}{
		{"defaults", nil, defaults, false},
		{
			"everything set",
			[]string{"--models", "a, b,", "--apps=x", "--listen", "10.10.10.1:9099", "--interval", "1m",
				"--failure-window", "90s", "--juju", "/snap/bin/juju"},
			config{[]string{"a", "b"}, []string{"x"}, "10.10.10.1:9099", time.Minute, 90 * time.Second, "/snap/bin/juju"},
			false,
		},
		{"no models", []string{"--models", ","}, config{}, true},
		{"no apps", []string{"--apps", ""}, config{}, true},
		{"zero interval", []string{"--interval", "0s"}, config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseFlags(tt.args)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestPollOnce(t *testing.T) {
	tr := newTestTracker()
	rev := 1
	var polled []string
	fake := func(_ context.Context, model string) (*jujuStatus, error) {
		polled = append(polled, model)
		if model == prod {
			return nil, errors.New("connection refused")
		}
		return flightsAt(rev, "active"), nil
	}

	models := []string{prod, lab}
	pollOnce(context.Background(), fake, tr, models)
	rev = 2
	pollOnce(context.Background(), fake, tr, models)

	if want := []string{prod, lab, prod, lab}; !reflect.DeepEqual(polled, want) {
		t.Errorf("polled %v, want %v", polled, want)
	}
	// A model that fails does not stop the one after it.
	if got := testutil.ToFloat64(tr.deployments.WithLabelValues(lab, flights)); got != 1 {
		t.Errorf("travel-lab deployments = %v, want 1", got)
	}
	if got := testutil.ToFloat64(tr.pollErrors.WithLabelValues(lab)); got != 0 {
		t.Errorf("travel-lab poll errors = %v, want 0", got)
	}
	if got := testutil.ToFloat64(tr.lastSuccess.WithLabelValues(lab)); got == 0 {
		t.Error("travel-lab last success timestamp is not set")
	}
	if got := testutil.ToFloat64(tr.pollErrors.WithLabelValues(prod)); got != 2 {
		t.Errorf("travel-prod poll errors = %v, want 2", got)
	}
	if got := testutil.ToFloat64(tr.lastSuccess.WithLabelValues(prod)); got != 0 {
		t.Errorf("travel-prod last success timestamp = %v, want 0", got)
	}
}

func TestPollOnceIgnoresErrorsDuringShutdown(t *testing.T) {
	tr := newTestTracker()
	ctx, cancel := context.WithCancel(context.Background())
	killed := func(context.Context, string) (*jujuStatus, error) {
		cancel()
		return nil, errors.New("signal: killed")
	}

	pollOnce(ctx, killed, tr, []string{lab, prod})

	for _, model := range []string{lab, prod} {
		if got := testutil.ToFloat64(tr.pollErrors.WithLabelValues(model)); got != 0 {
			t.Errorf("%s poll errors = %v, want 0", model, got)
		}
	}
}

func TestPollLoop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	polls := 0
	pollLoop(ctx, time.Millisecond, func() {
		if polls++; polls == 3 {
			cancel()
		}
	})
	if polls != 3 {
		t.Errorf("polled %d times, want 3: at once, on each tick, and not after cancel", polls)
	}
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func TestHealthz(t *testing.T) {
	rec := get(t, handler(newTestTracker().registry), http.MethodGet, "/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	if body["status"] != "ok" {
		t.Errorf("status field = %q, want ok", body["status"])
	}
}

func TestMetricsEndpoint(t *testing.T) {
	tr := newTestTracker()
	tr.observe(lab, flightsAt(1, "active"), t0)
	tr.observe(lab, flightsAt(2, "error"), t0.Add(time.Minute))

	rec := get(t, handler(tr.registry), http.MethodGet, "/metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	// The dashboard depends on these exact names, labels and bucket bounds.
	for _, want := range []string{
		`dora_deployments_total{application="travel-flights",model="travel-lab"} 1`,
		`dora_deployments_total{application="travel-hotels",model="travel-prod"} 0`,
		`dora_deployment_failures_total{application="travel-flights",model="travel-lab"} 1`,
		`dora_lead_time_seconds_bucket{application="travel-flights",model="travel-lab",le="3600"} 0`,
		`dora_lead_time_seconds_bucket{application="travel-flights",model="travel-lab",le="14400"} 1`,
		`dora_lead_time_seconds_bucket{application="travel-flights",model="travel-lab",le="2.592e+06"} 1`,
		`dora_last_lead_time_seconds{application="travel-flights",model="travel-lab"} 3660`,
		`dora_last_deployment_timestamp_seconds{application="travel-flights",model="travel-lab"} 1.79628846e+09`,
		`dora_incidents_total{application="travel-flights",model="travel-lab"} 1`,
		`dora_time_to_restore_seconds_bucket{application="travel-flights",model="travel-lab",le="30"} 0`,
		`dora_time_to_restore_seconds_bucket{application="travel-flights",model="travel-lab",le="86400"} 0`,
		`dora_incident_open{application="travel-flights",model="travel-lab"} 1`,
		`dora_application_healthy{application="travel-flights",model="travel-lab"} 0`,
		`dora_charm_revision{application="travel-flights",model="travel-lab"} 2`,
		`dora_deployed_commit_info{application="travel-flights",commit="3f2a9c1",model="travel-lab"} 1`,
		`dora_juju_poll_errors_total{model="travel-prod"} 0`,
		`dora_juju_last_success_timestamp_seconds{model="travel-lab"} 1.79628846e+09`,
		"go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output is missing %q", want)
		}
	}
}

func TestOtherRoutesRejected(t *testing.T) {
	h := handler(newTestTracker().registry)
	if rec := get(t, h, http.MethodPost, "/metrics"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST /metrics status = %d, want 405", rec.Code)
	}
	if rec := get(t, h, http.MethodGet, "/"); rec.Code != http.StatusNotFound {
		t.Errorf("GET / status = %d, want 404", rec.Code)
	}
}
