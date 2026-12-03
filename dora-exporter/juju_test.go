package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// A trimmed `juju status -m travel-lab --format json --utc` from a Kubernetes
// model: travel-flights is settled, travel-hotels was deployed a moment ago
// and has no version or units yet, and traefik is not tracked.
const sampleStatus = `{
  "model": {
    "name": "travel-lab", "type": "caas", "controller": "microk8s", "cloud": "microk8s",
    "region": "localhost", "version": "3.6.11",
    "model-status": {"current": "available", "since": "2026-12-01 18:02:11Z"}
  },
  "machines": {},
  "applications": {
    "traefik": {
      "charm": "traefik-k8s", "charm-origin": "charmhub", "charm-channel": "latest/stable", "charm-rev": 236,
      "scale": 1, "exposed": false,
      "application-status": {"current": "blocked", "message": "missing gateway address", "since": "2026-12-01 18:10:40Z"},
      "units": {
        "traefik/0": {
          "workload-status": {"current": "blocked", "since": "2026-12-01 18:10:40Z"},
          "juju-status": {"current": "idle", "since": "2026-12-01 18:10:44Z", "version": "3.6.11"}
        }
      }
    },
    "travel-flights": {
      "charm": "local:travel-flights-3",
      "base": {"name": "ubuntu", "channel": "24.04"},
      "charm-origin": "local",
      "charm-name": "travel-flights",
      "charm-rev": 3,
      "charm-version": "3f2a9c1-1764749700",
      "scale": 2,
      "provider-id": "0f1c7a3e-5d1b-4c58-9a57-7d4f0c6a2b11",
      "address": "10.152.183.41",
      "exposed": false,
      "application-status": {"current": "active", "since": "2026-12-03 09:15:02Z"},
      "relations": {"ingress": [{"related-application": "traefik", "interface": "ingress", "scope": "global"}]},
      "units": {
        "travel-flights/0": {
          "workload-status": {"current": "active", "since": "2026-12-03 09:15:02Z"},
          "juju-status": {"current": "idle", "since": "2026-12-03 09:15:05Z", "version": "3.6.11"},
          "leader": true,
          "address": "10.1.77.14",
          "provider-id": "travel-flights-0"
        },
        "travel-flights/1": {
          "workload-status": {"current": "active", "since": "2026-12-03 09:15:09Z"},
          "juju-status": {"current": "executing", "message": "running update-status hook", "since": "2026-12-03 09:19:58Z", "version": "3.6.11"},
          "address": "10.1.77.15",
          "provider-id": "travel-flights-1"
        }
      },
      "endpoint-bindings": {"": "alpha", "ingress": "alpha", "metrics-endpoint": "alpha"}
    },
    "travel-hotels": {
      "charm": "local:travel-hotels-0",
      "charm-origin": "local",
      "charm-name": "travel-hotels",
      "charm-rev": 0,
      "exposed": false,
      "application-status": {"current": "waiting", "message": "installing agent", "since": "2026-12-03 09:19:41Z"}
    }
  },
  "storage": {},
  "controller": {"timestamp": "09:20:11Z"}
}`

func TestParseStatus(t *testing.T) {
	status, err := parseStatus([]byte(sampleStatus))
	if err != nil {
		t.Fatal(err)
	}

	f := status.Applications["travel-flights"]
	if f == nil {
		t.Fatal("travel-flights is missing")
	}
	if f.CharmRev != 3 || f.CharmVersion != "3f2a9c1-1764749700" || f.Status.Current != "active" {
		t.Errorf("travel-flights = %+v, want rev 3, version 3f2a9c1-1764749700, status active", f)
	}
	if len(f.Units) != 2 {
		t.Fatalf("travel-flights has %d units, want 2", len(f.Units))
	}
	if u := f.Units["travel-flights/1"]; u.Workload.Current != "active" || u.Agent.Current != "executing" {
		t.Errorf("travel-flights/1 = %+v, want workload active, agent executing", u)
	}

	h := status.Applications["travel-hotels"]
	if h == nil {
		t.Fatal("travel-hotels is missing")
	}
	if h.CharmRev != 0 || h.CharmVersion != "" || h.Status.Current != "waiting" || len(h.Units) != 0 {
		t.Errorf("travel-hotels = %+v, want rev 0, no version, status waiting, no units", h)
	}

	for app, want := range map[string]health{
		"travel-flights": healthy,
		"travel-hotels":  settling,
		"traefik":        unhealthy,
		"travel-cars":    absent,
	} {
		if got := classify(status.Applications[app]); got != want {
			t.Errorf("classify(%s) = %s, want %s", app, got, want)
		}
	}
}

func TestParseStatusEdgeCases(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"empty model", `{"model": {"name": "travel-lab"}, "applications": {}}`, false},
		{"no applications key", `{}`, false},
		{"empty output", ``, true},
		{"error text", `ERROR model travel-lab not found`, true},
		{"truncated", `{"applications": {"travel-flights": {"charm-rev": 3`, true},
		{"wrong type", `{"applications": {"travel-flights": {"charm-rev": "three"}}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status, err := parseStatus([]byte(tt.input))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr = %v", err, tt.wantErr)
			}
			if err == nil && classify(status.Applications["travel-flights"]) != absent {
				t.Error("travel-flights should be absent")
			}
		})
	}
}

func TestClassify(t *testing.T) {
	unit := func(workload, agent string) unitStatus {
		return unitStatus{Workload: statusInfo{workload}, Agent: statusInfo{agent}}
	}
	app := func(status string, units ...unitStatus) *appStatus {
		a := &appStatus{Status: statusInfo{status}, Units: map[string]unitStatus{}}
		for i, u := range units {
			a.Units[fmt.Sprintf("app/%d", i)] = u
		}
		return a
	}
	tests := []struct {
		name string
		app  *appStatus
		want health
	}{
		{"absent", nil, absent},
		{"one active unit", app("active", unit("active", "idle")), healthy},
		{"all units active", app("active", unit("active", "idle"), unit("active", "executing")), healthy},
		{"unit in error", app("active", unit("error", "idle")), unhealthy},
		{"unit blocked", app("active", unit("blocked", "idle")), unhealthy},
		{"juju-status error", app("active", unit("active", "error")), unhealthy},
		{"application in error, units active", app("error", unit("active", "idle")), unhealthy},
		{"application blocked, no units", app("blocked"), unhealthy},
		{"waiting", app("waiting", unit("waiting", "allocating")), settling},
		{"maintenance", app("maintenance", unit("maintenance", "executing")), settling},
		{"unknown", app("unknown", unit("unknown", "idle")), settling},
		{"zero units", app("active"), settling},
		{"no statuses at all", &appStatus{}, settling},
		{"mixed active and waiting", app("active", unit("active", "idle"), unit("waiting", "allocating")), settling},
		{"mixed active and error", app("active", unit("active", "idle"), unit("error", "idle")), unhealthy},
		{"mixed waiting and blocked", app("waiting", unit("waiting", "idle"), unit("blocked", "idle")), unhealthy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classify(tt.app); got != tt.want {
				t.Errorf("classify = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestParseCharmVersion(t *testing.T) {
	tests := []struct {
		version    string
		wantCommit string
		wantUnix   int64
		wantOK     bool
	}{
		{"3f2a9c1-1764749700", "3f2a9c1", 1764749700, true},
		{"v1.4-2-g3f2a9c1-1764749700", "v1.4-2-g3f2a9c1", 1764749700, true},
		{"", "", 0, false},
		{"3f2a9c1", "", 0, false},
		{"3f2a9c1-", "", 0, false},
		{"3f2a9c1-dirty", "", 0, false},
		{"3f2a9c1-1764749700.5", "", 0, false},
		{"-1764749700", "", 0, false},
	}
	for _, tt := range tests {
		t.Run(tt.version, func(t *testing.T) {
			commit, committed, ok := parseCharmVersion(tt.version)
			if ok != tt.wantOK || commit != tt.wantCommit {
				t.Fatalf("got (%q, ok=%v), want (%q, ok=%v)", commit, ok, tt.wantCommit, tt.wantOK)
			}
			if ok && !committed.Equal(time.Unix(tt.wantUnix, 0)) {
				t.Errorf("commit time = %v, want unix %d", committed, tt.wantUnix)
			}
		})
	}
}

// TestMain lets the test binary stand in for the juju CLI, so that jujuCLI is
// tested through a real exec without juju: when FAKE_JUJU is set the process
// acts as juju instead of running the tests.
func TestMain(m *testing.M) {
	mode := os.Getenv("FAKE_JUJU")
	if mode == "" {
		os.Exit(m.Run())
	}
	if got, want := strings.Join(os.Args[1:], " "), "status -m travel-lab --format json --utc"; got != want {
		fmt.Fprintf(os.Stderr, "ERROR fake juju got arguments %q, want %q\n", got, want)
		os.Exit(2)
	}
	switch mode {
	case "ok":
		fmt.Println(sampleStatus)
	case "garbage":
		fmt.Println("this is not JSON")
	default:
		fmt.Fprintln(os.Stderr, "ERROR model travel-lab not found")
		os.Exit(1)
	}
	os.Exit(0)
}

func TestJujuCLI(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		mode    string
		wantErr string // substring; empty means success
	}{
		{"ok", ""},
		{"garbage", "parse juju status"},
		{"fail", "model travel-lab not found"},
	}
	for _, tt := range tests {
		t.Run(tt.mode, func(t *testing.T) {
			t.Setenv("FAKE_JUJU", tt.mode)
			status, err := jujuCLI(self)(context.Background(), "travel-lab")
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := status.Applications["travel-flights"]; got == nil || got.CharmRev != 3 {
				t.Errorf("travel-flights = %+v, want charm-rev 3", got)
			}
		})
	}

	t.Run("binary not found", func(t *testing.T) {
		if _, err := jujuCLI("/nonexistent/juju")(context.Background(), "travel-lab"); err == nil {
			t.Error("err = nil, want an error")
		}
	})
}
