package main

import (
	"fmt"
	"strconv"
	"strings"
)

// config holds the listen settings.
//
// The names follow the Go 12-factor (go-framework) charm contract on the
// Ubuntu 24.04 track: the charm injects APP_PORT, APP_METRICS_PORT and
// APP_METRICS_PATH. The unprefixed names are what the 26.04 track injects,
// so they are accepted as a fallback.
type config struct {
	port        string
	metricsPort string
	metricsPath string
}

func loadConfig(getenv func(string) string) (config, error) {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := strings.TrimSpace(getenv(k)); v != "" {
				return v
			}
		}
		return ""
	}

	cfg := config{
		port:        first("APP_PORT", "PORT"),
		metricsPort: first("APP_METRICS_PORT", "METRICS_PORT"),
		metricsPath: first("APP_METRICS_PATH", "METRICS_PATH"),
	}
	if cfg.port == "" {
		cfg.port = "8080"
	}
	if cfg.metricsPort == "" {
		cfg.metricsPort = cfg.port
	}
	if cfg.metricsPath == "" {
		cfg.metricsPath = "/metrics"
	}

	for name, p := range map[string]string{"port": cfg.port, "metrics port": cfg.metricsPort} {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return config{}, fmt.Errorf("invalid %s %q: want a number between 1 and 65535", name, p)
		}
	}
	if !strings.HasPrefix(cfg.metricsPath, "/") {
		return config{}, fmt.Errorf("invalid metrics path %q: must start with /", cfg.metricsPath)
	}
	return cfg, nil
}
