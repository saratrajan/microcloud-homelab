package main

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// metrics is the contract with the Grafana dashboard: names, labels and
// buckets must not change without changing the dashboard too.
type metrics struct {
	registry *prometheus.Registry

	deployments    *prometheus.CounterVec
	failures       *prometheus.CounterVec
	leadTime       *prometheus.HistogramVec
	lastLeadTime   *prometheus.GaugeVec
	lastDeployment *prometheus.GaugeVec
	incidents      *prometheus.CounterVec
	timeToRestore  *prometheus.HistogramVec
	incidentOpen   *prometheus.GaugeVec
	appHealthy     *prometheus.GaugeVec
	charmRevision  *prometheus.GaugeVec
	commitInfo     *prometheus.GaugeVec
	pollErrors     *prometheus.CounterVec
	lastSuccess    *prometheus.GaugeVec
}

func newMetrics(models, apps []string) *metrics {
	perApp := []string{"model", "application"}
	perModel := []string{"model"}
	counter := func(name, help string, labels []string) *prometheus.CounterVec {
		return prometheus.NewCounterVec(prometheus.CounterOpts{Name: name, Help: help}, labels)
	}
	gauge := func(name, help string, labels []string) *prometheus.GaugeVec {
		return prometheus.NewGaugeVec(prometheus.GaugeOpts{Name: name, Help: help}, labels)
	}
	histogram := func(name, help string, buckets []float64) *prometheus.HistogramVec {
		return prometheus.NewHistogramVec(prometheus.HistogramOpts{Name: name, Help: help, Buckets: buckets}, perApp)
	}

	m := &metrics{
		registry: prometheus.NewRegistry(),

		deployments: counter("dora_deployments_total",
			"Deployments seen: a charm revision change, or the application appearing.", perApp),
		failures: counter("dora_deployment_failures_total",
			"Deployments that turned unhealthy, or were not healthy by the end of the failure window.", perApp),
		leadTime: histogram("dora_lead_time_seconds",
			"Time from commit to deployment, in seconds.",
			[]float64{60, 300, 900, 1800, 3600, 14400, 43200, 86400, 259200, 604800, 2592000}),
		lastLeadTime: gauge("dora_last_lead_time_seconds",
			"Lead time of the most recent deployment, in seconds.", perApp),
		lastDeployment: gauge("dora_last_deployment_timestamp_seconds",
			"Unix time of the most recent deployment.", perApp),
		incidents: counter("dora_incidents_total",
			"Incidents opened.", perApp),
		timeToRestore: histogram("dora_time_to_restore_seconds",
			"Time from an incident opening to the application being healthy again, in seconds.",
			[]float64{30, 60, 120, 300, 600, 1800, 3600, 14400, 86400}),
		incidentOpen: gauge("dora_incident_open",
			"1 while an incident is open, otherwise 0.", perApp),
		appHealthy: gauge("dora_application_healthy",
			"1 when every unit of the application is active, otherwise 0.", perApp),
		charmRevision: gauge("dora_charm_revision",
			"Charm revision currently deployed.", perApp),
		commitInfo: gauge("dora_deployed_commit_info",
			"Commit currently deployed. The value is always 1.", []string{"model", "application", "commit"}),
		pollErrors: counter("dora_juju_poll_errors_total",
			"Failed juju status polls.", perModel),
		lastSuccess: gauge("dora_juju_last_success_timestamp_seconds",
			"Unix time of the last successful juju status poll.", perModel),
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.deployments, m.failures, m.leadTime, m.lastLeadTime, m.lastDeployment,
		m.incidents, m.timeToRestore, m.incidentOpen, m.appHealthy,
		m.charmRevision, m.commitInfo, m.pollErrors, m.lastSuccess,
	)

	// Create the series now, at zero: increase() misses an increment on a
	// series that first appears already at 1.
	for _, model := range models {
		m.pollErrors.WithLabelValues(model)
		m.lastSuccess.WithLabelValues(model)
		for _, app := range apps {
			m.deployments.WithLabelValues(model, app)
			m.failures.WithLabelValues(model, app)
			m.leadTime.WithLabelValues(model, app)
			m.incidents.WithLabelValues(model, app)
			m.timeToRestore.WithLabelValues(model, app)
			m.incidentOpen.WithLabelValues(model, app)
			m.appHealthy.WithLabelValues(model, app)
		}
	}
	return m
}
