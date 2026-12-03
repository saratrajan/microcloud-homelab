package main

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
)

const (
	lab     = "travel-lab"
	prod    = "travel-prod"
	flights = "travel-flights"
	hotels  = "travel-hotels"
	window  = 5 * time.Minute
)

var t0 = time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)

func newTestTracker() *tracker {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return newTracker(log, []string{lab, prod}, []string{flights, hotels}, window)
}

// stamp is the charm-version the build writes for a commit made at t.
func stamp(sha string, t time.Time) string {
	return fmt.Sprintf("%s-%d", sha, t.Unix())
}

// flightsAt is a model that runs only travel-flights, at the given charm
// revision and with one unit in the given workload status.
func flightsAt(rev int, workload string) *jujuStatus {
	return flightsVersion(rev, stamp("3f2a9c1", t0.Add(-time.Hour)), workload)
}

func flightsVersion(rev int, charmVersion, workload string) *jujuStatus {
	return &jujuStatus{Applications: map[string]*appStatus{flights: {
		CharmRev:     rev,
		CharmVersion: charmVersion,
		Status:       statusInfo{workload},
		Units: map[string]unitStatus{
			flights + "/0": {Workload: statusInfo{workload}, Agent: statusInfo{"idle"}},
		},
	}}}
}

func emptyModel() *jujuStatus { return &jujuStatus{} }

// histogram returns the sample count and sum of one series. It goes through
// Gather because testutil.ToFloat64 only reads counters and gauges.
func histogram(t *testing.T, tr *tracker, name, model, app string) (count uint64, sum float64) {
	t.Helper()
	families, err := tr.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["model"] == model && labels["application"] == app {
				return m.GetHistogram().GetSampleCount(), m.GetHistogram().GetSampleSum()
			}
		}
	}
	t.Fatalf("no %s series for %s in %s", name, app, model)
	return 0, 0
}

// totals is everything the tracker counts for one application in one model.
type totals struct {
	deployments, failures, incidents, incidentOpen float64
	leadTimes, restores                            uint64
	restoreSeconds                                 float64
}

func totalsOf(t *testing.T, tr *tracker, model, app string) totals {
	t.Helper()
	leadTimes, _ := histogram(t, tr, "dora_lead_time_seconds", model, app)
	restores, restoreSeconds := histogram(t, tr, "dora_time_to_restore_seconds", model, app)
	return totals{
		deployments:    testutil.ToFloat64(tr.deployments.WithLabelValues(model, app)),
		failures:       testutil.ToFloat64(tr.failures.WithLabelValues(model, app)),
		incidents:      testutil.ToFloat64(tr.incidents.WithLabelValues(model, app)),
		incidentOpen:   testutil.ToFloat64(tr.incidentOpen.WithLabelValues(model, app)),
		leadTimes:      leadTimes,
		restores:       restores,
		restoreSeconds: restoreSeconds,
	}
}

func TestSeriesExistAtZeroBeforeAnyPoll(t *testing.T) {
	tr := newTestTracker()
	// Two models and two applications. The gauges that are missing here have
	// no meaningful zero, so they must not exist yet.
	want := map[string]int{
		"dora_deployments_total":                   4,
		"dora_deployment_failures_total":           4,
		"dora_lead_time_seconds":                   4,
		"dora_incidents_total":                     4,
		"dora_time_to_restore_seconds":             4,
		"dora_incident_open":                       4,
		"dora_application_healthy":                 4,
		"dora_juju_poll_errors_total":              2,
		"dora_juju_last_success_timestamp_seconds": 2,
	}

	families, err := tr.registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, f := range families {
		if !strings.HasPrefix(f.GetName(), "dora_") {
			continue
		}
		got[f.GetName()] = len(f.GetMetric())
		for _, m := range f.GetMetric() {
			v := m.GetCounter().GetValue() + m.GetGauge().GetValue() + float64(m.GetHistogram().GetSampleCount())
			if v != 0 {
				t.Errorf("%s%v = %v, want 0", f.GetName(), m.GetLabel(), v)
			}
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("series per metric = %v, want %v", got, want)
	}
}

// step is one poll of travel-lab. A nil status is a poll that failed.
type step struct {
	at     time.Duration // after t0
	status *jujuStatus
}

func TestTracker(t *testing.T) {
	const minute = time.Minute
	tests := []struct {
		name  string
		steps []step
		want  totals
	}{
		{
			"baseline counts nothing",
			[]step{{0, flightsAt(1, "active")}},
			totals{},
		},
		{
			"same revision is not a deployment",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, flightsAt(1, "active")}},
			totals{},
		},
		{
			"charm-rev change is a deployment",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, flightsAt(2, "active")}},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"absent at baseline then appearing is a deployment",
			[]step{{0, emptyModel()}, {1 * minute, flightsAt(1, "active")}},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"disappearing is not a deployment, coming back is",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, emptyModel()}, {2 * minute, flightsAt(1, "active")}},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"unhealthy inside the window fails the deployment and opens an incident",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "maintenance")},
				{2 * minute, flightsAt(2, "error")},
				{3 * minute, flightsAt(2, "error")},
			},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, incidentOpen: 1},
		},
		{
			"healthy closes the incident, restore time runs from when it opened",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "maintenance")},
				{2 * minute, flightsAt(2, "blocked")},
				{4 * minute, flightsAt(2, "waiting")},
				{5 * minute, flightsAt(2, "active")},
				{10 * minute, flightsAt(2, "active")},
			},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, restores: 1, restoreSeconds: 180},
		},
		{
			"a fix rolled out onto a failing app is not blamed for the failure it inherits",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "active")},
				{2 * minute, flightsAt(2, "error")},
				{3 * minute, flightsAt(3, "error")},
				{4 * minute, flightsAt(3, "maintenance")},
				{5 * minute, flightsAt(3, "active")},
				{9 * minute, flightsAt(3, "active")},
			},
			totals{deployments: 2, leadTimes: 2, failures: 1, incidents: 1, restores: 1, restoreSeconds: 180},
		},
		{
			"a fix that never recovers fails at its deadline, in the same incident",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "active")},
				{2 * minute, flightsAt(2, "error")},
				{3 * minute, flightsAt(3, "error")},
				{7 * minute, flightsAt(3, "error")},
				{8 * minute, flightsAt(3, "error")},
			},
			totals{deployments: 2, leadTimes: 2, failures: 2, incidents: 1, incidentOpen: 1},
		},
		{
			"a fix that recovers and then breaks again is blamed",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "active")},
				{2 * minute, flightsAt(2, "error")},
				{3 * minute, flightsAt(3, "error")},
				{4 * minute, flightsAt(3, "active")},
				{5 * minute, flightsAt(3, "error")},
			},
			totals{deployments: 2, leadTimes: 2, failures: 2, incidents: 2, incidentOpen: 1, restores: 1, restoreSeconds: 120},
		},
		{
			"settling at the deadline fails, incident backdated to the deployment",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "waiting")},
				{5*minute + 59*time.Second, flightsAt(2, "waiting")},
				{6 * minute, flightsAt(2, "waiting")},
				{6*minute + 15*time.Second, flightsAt(2, "waiting")},
				{8 * minute, flightsAt(2, "active")},
			},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, restores: 1, restoreSeconds: 420},
		},
		{
			"no verdict one second before the deadline",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "waiting")},
				{5*minute + 59*time.Second, flightsAt(2, "waiting")},
			},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"absent at the deadline fails",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, flightsAt(2, "active")}, {2 * minute, emptyModel()}, {6 * minute, emptyModel()}},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, incidentOpen: 1},
		},
		{
			"healthy at the deadline succeeds, a later incident is not a deployment failure",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "waiting")},
				{6 * minute, flightsAt(2, "active")},
				{7 * minute, flightsAt(2, "error")},
			},
			totals{deployments: 1, leadTimes: 1, incidents: 1, incidentOpen: 1},
		},
		{
			"healthy before the deadline is not a verdict",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "active")},
				{2 * minute, flightsAt(2, "active")},
				{3 * minute, flightsAt(2, "error")},
				{6 * minute, flightsAt(2, "error")},
			},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, incidentOpen: 1},
		},
		{
			"a newer deployment replaces the pending one without a verdict",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "waiting")},
				{4 * minute, flightsAt(3, "waiting")},
				{6 * minute, flightsAt(3, "waiting")},
				{9 * minute, flightsAt(3, "active")},
			},
			totals{deployments: 2, leadTimes: 2},
		},
		{
			"unhealthy with no recent deployment opens an incident only",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, flightsAt(1, "blocked")}, {2 * minute, flightsAt(1, "blocked")}},
			totals{incidents: 1, incidentOpen: 1},
		},
		{
			"an open incident is not reopened by a failed deployment",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(1, "error")},
				{2 * minute, flightsAt(1, "waiting")},
				{3 * minute, flightsAt(2, "waiting")},
				{8 * minute, flightsAt(2, "waiting")},
				{9 * minute, flightsAt(2, "active")},
			},
			totals{deployments: 1, leadTimes: 1, failures: 1, incidents: 1, restores: 1, restoreSeconds: 480},
		},
		{
			"a failed poll changes nothing",
			[]step{{0, flightsAt(1, "active")}, {1 * minute, nil}, {2 * minute, flightsAt(2, "active")}},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"a failed first poll is not the baseline",
			[]step{{0, nil}, {1 * minute, flightsAt(1, "active")}, {2 * minute, flightsAt(2, "active")}},
			totals{deployments: 1, leadTimes: 1},
		},
		{
			"a failed poll at the deadline only delays the verdict",
			[]step{
				{0, flightsAt(1, "active")},
				{1 * minute, flightsAt(2, "waiting")},
				{6 * minute, nil},
				{7 * minute, flightsAt(2, "active")},
			},
			totals{deployments: 1, leadTimes: 1},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTestTracker()
			for _, s := range tt.steps {
				if s.status == nil {
					tr.pollFailed(lab, errors.New("juju is down"))
					continue
				}
				tr.observe(lab, s.status, t0.Add(s.at))
			}
			if got := totalsOf(t, tr, lab, flights); got != tt.want {
				t.Errorf("travel-lab travel-flights:\n got %+v\nwant %+v", got, tt.want)
			}
			// Nothing leaks into the other application or the other model.
			for _, other := range [][2]string{{lab, hotels}, {prod, flights}} {
				if got := totalsOf(t, tr, other[0], other[1]); got != (totals{}) {
					t.Errorf("%s %s: got %+v, want all zero", other[0], other[1], got)
				}
			}
		})
	}
}

func TestDeploymentRecordsLeadTime(t *testing.T) {
	tr := newTestTracker()
	deployedAt := t0.Add(10 * time.Minute)
	committed := deployedAt.Add(-42 * time.Minute)

	tr.observe(lab, flightsAt(1, "active"), t0)
	tr.observe(lab, flightsVersion(2, stamp("b7d41e0", committed), "active"), deployedAt)

	count, sum := histogram(t, tr, "dora_lead_time_seconds", lab, flights)
	if count != 1 || sum != 2520 {
		t.Errorf("lead time histogram: count = %d, sum = %v, want 1 and 2520", count, sum)
	}
	if got := testutil.ToFloat64(tr.lastLeadTime.WithLabelValues(lab, flights)); got != 2520 {
		t.Errorf("dora_last_lead_time_seconds = %v, want 2520", got)
	}
	if got, want := testutil.ToFloat64(tr.lastDeployment.WithLabelValues(lab, flights)), float64(deployedAt.Unix()); got != want {
		t.Errorf("dora_last_deployment_timestamp_seconds = %v, want %v", got, want)
	}
}

func TestDeploymentWithoutUsableCharmVersion(t *testing.T) {
	tests := []struct {
		name         string
		charmVersion string
		wantCommit   string
	}{
		{"missing", "", "unknown"},
		{"sha only", "3f2a9c1", "unknown"},
		{"time is not a number", "3f2a9c1-dirty", "unknown"},
		{"empty time", "3f2a9c1-", "unknown"},
		{"empty sha", "-1764749700", "unknown"},
		{"commit time after the deployment", stamp("3f2a9c1", t0.Add(time.Hour)), "3f2a9c1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := newTestTracker()
			tr.observe(lab, flightsAt(1, "active"), t0)
			tr.observe(lab, flightsVersion(2, tt.charmVersion, "active"), t0.Add(time.Minute))

			if got := testutil.ToFloat64(tr.deployments.WithLabelValues(lab, flights)); got != 1 {
				t.Errorf("dora_deployments_total = %v, want 1", got)
			}
			if count, _ := histogram(t, tr, "dora_lead_time_seconds", lab, flights); count != 0 {
				t.Errorf("lead time observations = %d, want 0", count)
			}
			if got := testutil.CollectAndCount(tr.lastLeadTime); got != 0 {
				t.Errorf("dora_last_lead_time_seconds has %d series, want none", got)
			}
			if got := testutil.ToFloat64(tr.commitInfo.WithLabelValues(lab, flights, tt.wantCommit)); got != 1 {
				t.Errorf("dora_deployed_commit_info{commit=%q} = %v, want 1", tt.wantCommit, got)
			}
			if got := testutil.CollectAndCount(tr.commitInfo); got != 1 {
				t.Errorf("dora_deployed_commit_info has %d series, want 1", got)
			}
		})
	}
}

func TestPollFailureChangesNothingElse(t *testing.T) {
	tr := newTestTracker()
	tr.observe(lab, flightsAt(1, "active"), t0)
	tr.pollFailed(lab, errors.New("juju is down"))
	tr.pollFailed(lab, errors.New("juju is down"))

	if got := testutil.ToFloat64(tr.pollErrors.WithLabelValues(lab)); got != 2 {
		t.Errorf("dora_juju_poll_errors_total{model=travel-lab} = %v, want 2", got)
	}
	if got := testutil.ToFloat64(tr.pollErrors.WithLabelValues(prod)); got != 0 {
		t.Errorf("dora_juju_poll_errors_total{model=travel-prod} = %v, want 0", got)
	}
	if got, want := testutil.ToFloat64(tr.lastSuccess.WithLabelValues(lab)), float64(t0.Unix()); got != want {
		t.Errorf("dora_juju_last_success_timestamp_seconds = %v, want %v", got, want)
	}
	if got := testutil.ToFloat64(tr.appHealthy.WithLabelValues(lab, flights)); got != 1 {
		t.Errorf("dora_application_healthy = %v, want it to stay 1", got)
	}
	if got := testutil.ToFloat64(tr.charmRevision.WithLabelValues(lab, flights)); got != 1 {
		t.Errorf("dora_charm_revision = %v, want it to stay 1", got)
	}
	if got := totalsOf(t, tr, lab, flights); got != (totals{}) {
		t.Errorf("got %+v, want all zero", got)
	}
}

func TestCurrentStateGauges(t *testing.T) {
	tr := newTestTracker()
	sha1, sha2 := "3f2a9c1", "b7d41e0"
	commitInfo := func(commit string) float64 {
		return testutil.ToFloat64(tr.commitInfo.WithLabelValues(lab, flights, commit))
	}

	tr.observe(lab, flightsVersion(1, stamp(sha1, t0), "active"), t0)
	if got := commitInfo(sha1); got != 1 {
		t.Errorf("after baseline: dora_deployed_commit_info{commit=%q} = %v, want 1", sha1, got)
	}
	if got := testutil.ToFloat64(tr.appHealthy.WithLabelValues(lab, flights)); got != 1 {
		t.Errorf("after baseline: dora_application_healthy = %v, want 1", got)
	}

	tr.observe(lab, flightsVersion(2, stamp(sha2, t0), "maintenance"), t0.Add(time.Minute))
	if got := commitInfo(sha2); got != 1 {
		t.Errorf("after refresh: dora_deployed_commit_info{commit=%q} = %v, want 1", sha2, got)
	}
	if got := testutil.CollectAndCount(tr.commitInfo); got != 1 {
		t.Errorf("after refresh: dora_deployed_commit_info has %d series, want 1", got)
	}
	if got := testutil.ToFloat64(tr.charmRevision.WithLabelValues(lab, flights)); got != 2 {
		t.Errorf("after refresh: dora_charm_revision = %v, want 2", got)
	}
	if got := testutil.ToFloat64(tr.appHealthy.WithLabelValues(lab, flights)); got != 0 {
		t.Errorf("while settling: dora_application_healthy = %v, want 0", got)
	}

	tr.observe(lab, emptyModel(), t0.Add(2*time.Minute))
	if got := testutil.CollectAndCount(tr.commitInfo); got != 0 {
		t.Errorf("after removal: dora_deployed_commit_info has %d series, want none", got)
	}
	if got := testutil.CollectAndCount(tr.charmRevision); got != 0 {
		t.Errorf("after removal: dora_charm_revision has %d series, want none", got)
	}
	if got := testutil.ToFloat64(tr.appHealthy.WithLabelValues(lab, flights)); got != 0 {
		t.Errorf("after removal: dora_application_healthy = %v, want 0", got)
	}
}
