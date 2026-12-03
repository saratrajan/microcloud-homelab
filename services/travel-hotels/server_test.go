package main

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

func newTestApp() *app {
	return newApp(slog.New(slog.NewTextHandler(io.Discard, nil)), newStore(), "test", "abc123")
}

func get(t *testing.T, h http.Handler, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("decode body %q: %v", rec.Body.String(), err)
	}
	return v
}

type listResponse struct {
	Count  int     `json:"count"`
	Hotels []Hotel `json:"hotels"`
}

func TestListHotels(t *testing.T) {
	a := newTestApp()
	rec := get(t, a.handler("/metrics"), http.MethodGet, "/hotels")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[listResponse](t, rec)
	if want := len(a.store.hotels); got.Count != want || len(got.Hotels) != want {
		t.Errorf("count = %d, len(hotels) = %d, want %d", got.Count, len(got.Hotels), want)
	}
}

func TestListHotelsFilter(t *testing.T) {
	tests := []struct {
		query   string
		wantIDs []string
	}{
		{"city=Vancouver", []string{"HT-2001", "HT-2002"}},
		{"city=tokyo", []string{"HT-2004"}},
		{"city=Sydney", nil},
	}
	h := newTestApp().handler("/metrics")
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			got := decode[listResponse](t, get(t, h, http.MethodGet, "/hotels?"+tt.query))
			var ids []string
			for _, h := range got.Hotels {
				ids = append(ids, h.ID)
			}
			if strings.Join(ids, ",") != strings.Join(tt.wantIDs, ",") {
				t.Errorf("ids = %v, want %v", ids, tt.wantIDs)
			}
			if got.Count != len(tt.wantIDs) {
				t.Errorf("count = %d, want %d", got.Count, len(tt.wantIDs))
			}
			if got.Hotels == nil {
				t.Error("hotels is null, want an empty array")
			}
		})
	}
}

func TestGetHotel(t *testing.T) {
	rec := get(t, newTestApp().handler("/metrics"), http.MethodGet, "/hotels/HT-2003")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	got := decode[Hotel](t, rec)
	if got.ID != "HT-2003" || got.City != "London" {
		t.Errorf("got %+v, want HT-2003 in London", got)
	}
}

func TestGetHotelNotFound(t *testing.T) {
	rec := get(t, newTestApp().handler("/metrics"), http.MethodGet, "/hotels/HT-9999")

	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
	got := decode[map[string]string](t, rec)
	if !strings.Contains(got["error"], "HT-9999") {
		t.Errorf("error = %q, want it to name the id", got["error"])
	}
}

func TestHealthz(t *testing.T) {
	rec := get(t, newTestApp().handler("/metrics"), http.MethodGet, "/healthz")

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if got := decode[map[string]string](t, rec); got["status"] != "ok" {
		t.Errorf("status field = %q, want ok", got["status"])
	}
}

func TestWriteMethodsRejected(t *testing.T) {
	h := newTestApp().handler("/metrics")
	for _, target := range []string{"/hotels", "/hotels/HT-2001"} {
		if rec := get(t, h, http.MethodPost, target); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s status = %d, want 405", target, rec.Code)
		}
	}
}

func TestRequestMetrics(t *testing.T) {
	a := newTestApp()
	h := a.handler("/metrics")
	get(t, h, http.MethodGet, "/hotels")
	get(t, h, http.MethodGet, "/hotels/HT-2001")
	get(t, h, http.MethodGet, "/hotels/HT-9999")
	get(t, h, http.MethodGet, "/healthz")

	counts := map[[2]string]float64{
		{"/hotels", "200"}:      1,
		{"/hotels/{id}", "200"}: 1,
		{"/hotels/{id}", "404"}: 1,
	}
	for key, want := range counts {
		if got := testutil.ToFloat64(a.requests.WithLabelValues(key[0], http.MethodGet, key[1])); got != want {
			t.Errorf("http_requests_total{route=%q,code=%q} = %v, want %v", key[0], key[1], got, want)
		}
	}
	// Three instrumented requests above; /healthz must not add a series.
	if got := testutil.CollectAndCount(a.requests); got != len(counts) {
		t.Errorf("http_requests_total has %d series, want %d", got, len(counts))
	}
}

func TestMetricsEndpoint(t *testing.T) {
	h := newTestApp().handler("/custom-metrics")
	get(t, h, http.MethodGet, "/hotels")

	rec := get(t, h, http.MethodGet, "/custom-metrics")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`http_requests_total{code="200",method="GET",route="/hotels"} 1`,
		`http_request_duration_seconds_count{method="GET",route="/hotels"} 1`,
		`travel_build_info{commit="abc123",service="travel-hotels",version="test"} 1`,
		`travel_catalog_items{service="travel-hotels"} 6`,
		"go_goroutines",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output is missing %q", want)
		}
	}
}

func TestMetricsOmittedFromAPIMux(t *testing.T) {
	// With a separate metrics port the API mux must not serve metrics.
	if rec := get(t, newTestApp().handler(""), http.MethodGet, "/metrics"); rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    config
		wantErr bool
	}{
		{"defaults", nil, config{"8080", "8080", "/metrics"}, false},
		{"charm contract", map[string]string{"APP_PORT": "8080", "APP_METRICS_PORT": "9090", "APP_METRICS_PATH": "/m"}, config{"8080", "9090", "/m"}, false},
		{"metrics port follows port", map[string]string{"APP_PORT": "9000"}, config{"9000", "9000", "/metrics"}, false},
		{"unprefixed fallback", map[string]string{"PORT": "7000", "METRICS_PORT": "7001", "METRICS_PATH": "/x"}, config{"7000", "7001", "/x"}, false},
		{"prefixed wins", map[string]string{"APP_PORT": "8081", "PORT": "7000"}, config{"8081", "8081", "/metrics"}, false},
		{"port not a number", map[string]string{"APP_PORT": "http"}, config{}, true},
		{"port out of range", map[string]string{"APP_METRICS_PORT": "70000"}, config{}, true},
		{"path without slash", map[string]string{"APP_METRICS_PATH": "metrics"}, config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := loadConfig(func(k string) string { return tt.env[k] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("config = %+v, want %+v", got, tt.want)
			}
		})
	}
}
