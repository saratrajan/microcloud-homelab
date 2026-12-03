package main

import (
	"log/slog"
	"time"
)

// tracker turns successive juju status polls into DORA metrics. It reads no
// clock and runs no command, and it is not safe for concurrent use: the poll
// loop is its only caller.
type tracker struct {
	*metrics
	log           *slog.Logger
	apps          []string
	failureWindow time.Duration
	baselined     map[string]bool // models that have had a successful poll
	states        map[[2]string]*appState
}

// appState is what the tracker remembers about one application in one model.
type appState struct {
	model, name string

	// As of the previous successful poll.
	present   bool
	rev       int
	unhealthy bool
	commit    string // label of the exported commit info series, "" if none

	// A deployment waiting for its verdict; a zero deadline means none.
	deployedAt time.Time
	deadline   time.Time
	// blamable says an unhealthy state would be this deployment's doing. It is
	// false while the application is still in the unhealthy state it was in
	// before the deployment, as when a fix is rolled out onto a failing app.
	blamable bool

	// A zero start means no incident is open.
	incidentStart time.Time
}

func newTracker(log *slog.Logger, models, apps []string, failureWindow time.Duration) *tracker {
	return &tracker{
		metrics:       newMetrics(models, apps),
		log:           log,
		apps:          apps,
		failureWindow: failureWindow,
		baselined:     make(map[string]bool),
		states:        make(map[[2]string]*appState),
	}
}

// pollFailed records a poll that produced no status. Nothing else changes, so
// the next successful poll carries on from the last one.
func (t *tracker) pollFailed(model string, err error) {
	t.pollErrors.WithLabelValues(model).Inc()
	t.log.Error("juju status failed", "model", model, "error", err)
}

// observe feeds the status of one model, as it was at now, into the tracker.
func (t *tracker) observe(model string, status *jujuStatus, now time.Time) {
	t.lastSuccess.WithLabelValues(model).Set(float64(now.Unix()))
	// The first poll only records what is running: counting it would turn
	// every exporter restart into a deployment.
	baseline := !t.baselined[model]
	t.baselined[model] = true

	for _, name := range t.apps {
		key := [2]string{model, name}
		a := t.states[key]
		if a == nil {
			a = &appState{model: model, name: name}
			t.states[key] = a
		}
		app := status.Applications[name]
		h := classify(app)

		if app != nil && !baseline && (!a.present || app.CharmRev != a.rev) {
			t.deployed(a, app, now)
		}
		a.present = app != nil
		if app != nil {
			a.rev = app.CharmRev
		}

		t.export(a, app, h)
		t.judgeDeployment(a, h, now)
		t.trackIncident(a, h, now)
		a.unhealthy = h == unhealthy
	}
}

func (t *tracker) deployed(a *appState, app *appStatus, now time.Time) {
	t.deployments.WithLabelValues(a.model, a.name).Inc()
	t.lastDeployment.WithLabelValues(a.model, a.name).Set(float64(now.Unix()))
	// This replaces any deployment still waiting for a verdict.
	a.deployedAt, a.deadline = now, now.Add(t.failureWindow)
	a.blamable = !a.unhealthy

	log := t.log.With("model", a.model, "application", a.name,
		"charm_rev", app.CharmRev, "charm_version", app.CharmVersion)
	log.Info("deployment")

	_, committed, ok := parseCharmVersion(app.CharmVersion)
	lead := now.Sub(committed)
	if !ok || lead < 0 {
		log.Warn("no lead time: charm-version does not carry a usable commit time")
		return
	}
	t.leadTime.WithLabelValues(a.model, a.name).Observe(lead.Seconds())
	t.lastLeadTime.WithLabelValues(a.model, a.name).Set(lead.Seconds())
}

// export sets the gauges that describe the application as it is right now.
func (t *tracker) export(a *appState, app *appStatus, h health) {
	isHealthy := 0.0
	if h == healthy {
		isHealthy = 1
	}
	t.appHealthy.WithLabelValues(a.model, a.name).Set(isHealthy)

	commit := ""
	if app == nil {
		t.charmRevision.DeleteLabelValues(a.model, a.name)
	} else {
		t.charmRevision.WithLabelValues(a.model, a.name).Set(float64(app.CharmRev))
		commit = "unknown"
		if sha, _, ok := parseCharmVersion(app.CharmVersion); ok {
			commit = sha
		}
	}
	if commit == a.commit {
		return
	}
	// Delete before set, so a scrape never sees two commits for one application.
	if a.commit != "" {
		t.commitInfo.DeleteLabelValues(a.model, a.name, a.commit)
	}
	if commit != "" {
		t.commitInfo.WithLabelValues(a.model, a.name, commit).Set(1)
	}
	a.commit = commit
}

// judgeDeployment gives a pending deployment its verdict. Turning unhealthy
// fails it at once, but it only passes at the deadline: right after a refresh
// Juju still reports the old, healthy units for a few seconds. An application
// that was already unhealthy before the deployment gets until the deadline
// to recover.
func (t *tracker) judgeDeployment(a *appState, h health, now time.Time) {
	if a.deadline.IsZero() {
		return
	}
	if h != unhealthy {
		a.blamable = true
	}
	log := t.log.With("model", a.model, "application", a.name, "health", h)
	switch {
	case h == unhealthy && a.blamable:
		// trackIncident opens the incident.
		t.failures.WithLabelValues(a.model, a.name).Inc()
		log.Warn("deployment failed")
	case now.Before(a.deadline):
		return
	case h == healthy:
		log.Info("deployment succeeded")
	default:
		t.failures.WithLabelValues(a.model, a.name).Inc()
		log.Warn("deployment failed: not healthy by the end of the failure window")
		// It never came up, so the outage began with the deployment.
		if a.incidentStart.IsZero() {
			t.openIncident(a, a.deployedAt)
		}
	}
	a.deadline = time.Time{}
}

func (t *tracker) trackIncident(a *appState, h health, now time.Time) {
	open := !a.incidentStart.IsZero()
	switch {
	case !open && h == unhealthy:
		t.openIncident(a, now)
	case open && h == healthy:
		restored := now.Sub(a.incidentStart)
		t.timeToRestore.WithLabelValues(a.model, a.name).Observe(restored.Seconds())
		t.incidentOpen.WithLabelValues(a.model, a.name).Set(0)
		a.incidentStart = time.Time{}
		t.log.Info("incident closed", "model", a.model, "application", a.name,
			"time_to_restore_seconds", restored.Seconds())
	}
}

func (t *tracker) openIncident(a *appState, start time.Time) {
	a.incidentStart = start
	t.incidents.WithLabelValues(a.model, a.name).Inc()
	t.incidentOpen.WithLabelValues(a.model, a.name).Set(1)
	t.log.Warn("incident opened", "model", a.model, "application", a.name, "start", start)
}
