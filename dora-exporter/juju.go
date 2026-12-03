package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const statusTimeout = 30 * time.Second

// jujuStatus is the part of `juju status --format json` the exporter reads.
type jujuStatus struct {
	Applications map[string]*appStatus `json:"applications"`
}

type appStatus struct {
	CharmRev     int                   `json:"charm-rev"`
	CharmVersion string                `json:"charm-version"`
	Status       statusInfo            `json:"application-status"`
	Units        map[string]unitStatus `json:"units"`
}

type unitStatus struct {
	Workload statusInfo `json:"workload-status"`
	Agent    statusInfo `json:"juju-status"`
}

type statusInfo struct {
	Current string `json:"current"`
}

func parseStatus(data []byte) (*jujuStatus, error) {
	var s jujuStatus
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse juju status: %w", err)
	}
	return &s, nil
}

// statusFunc returns the current status of one model.
type statusFunc func(ctx context.Context, model string) (*jujuStatus, error)

// jujuCLI returns a statusFunc that runs the juju binary at bin.
func jujuCLI(bin string) statusFunc {
	return func(ctx context.Context, model string) (*jujuStatus, error) {
		ctx, cancel := context.WithTimeout(ctx, statusTimeout)
		defer cancel()

		out, err := exec.CommandContext(ctx, bin, "status", "-m", model, "--format", "json", "--utc").Output()
		if err != nil {
			// Juju explains itself on stderr; the exit status alone says nothing.
			var exit *exec.ExitError
			if errors.As(err, &exit) && len(exit.Stderr) > 0 {
				return nil, fmt.Errorf("juju status: %w: %s", err, strings.TrimSpace(string(exit.Stderr)))
			}
			return nil, fmt.Errorf("juju status: %w", err)
		}
		return parseStatus(out)
	}
}

type health string

const (
	absent    health = "absent"
	unhealthy health = "unhealthy"
	healthy   health = "healthy"
	settling  health = "settling"
)

// classify reduces an application's status to one health value. A nil app is
// one that the status output does not list.
func classify(app *appStatus) health {
	if app == nil {
		return absent
	}
	failed := func(s statusInfo) bool { return s.Current == "error" || s.Current == "blocked" }

	if failed(app.Status) {
		return unhealthy
	}
	allActive := len(app.Units) > 0
	for _, u := range app.Units {
		if failed(u.Workload) || u.Agent.Current == "error" {
			return unhealthy
		}
		if u.Workload.Current != "active" {
			allActive = false
		}
	}
	if allActive {
		return healthy
	}
	return settling
}

// parseCharmVersion splits the "<short git sha>-<commit time as unix seconds>"
// that the build stamps into the charm, on the last dash.
func parseCharmVersion(v string) (commit string, committed time.Time, ok bool) {
	i := strings.LastIndex(v, "-")
	if i <= 0 {
		return "", time.Time{}, false
	}
	secs, err := strconv.ParseInt(v[i+1:], 10, 64)
	if err != nil {
		return "", time.Time{}, false
	}
	return v[:i], time.Unix(secs, 0), true
}
