package config

import (
	"errors"
	"net/url"
	"strings"
)

// Telemetry selects a Collector by its OTLP/HTTP base URL, such as
// http://localhost:4318. The exporters add the /v1/ paths. Empty defers
// to OTEL_EXPORTER_OTLP_* endpoints and disables export when none is set.
// Supply authorization in the standard OTLP headers. The base URL is logged.
type Telemetry struct {
	Endpoint string `yaml:"endpoint"`
}

var (
	errTelemetryEndpoint = errors.New("telemetry.endpoint must be an http:// or https:// URL with no path, such as http://localhost:4318")
	errTelemetryUserInfo = errors.New("telemetry.endpoint must be a URL without user information; use OTLP headers for authorization")
)

// Check validates the base URL before the CLI applies an explicit override.
func (t Telemetry) Check() error {
	if t.Endpoint == "" {
		return nil
	}
	u, err := url.Parse(t.Endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(t.Endpoint, "#") {
		return errTelemetryEndpoint
	}
	if u.User != nil {
		return errTelemetryUserInfo
	}
	return nil
}

func (t Telemetry) validate(bad func(string, ...any)) {
	if err := t.Check(); err != nil {
		bad("%s", err)
	}
}
