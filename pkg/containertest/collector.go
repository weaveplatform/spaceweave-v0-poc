package containertest

import (
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

// Checked both registries against the manifest digest from
// docker buildx imagetools inspect otel/opentelemetry-collector:0.166.0.
const collectorDigest = "sha256:5dfb40297a8da893e4e9b6b98d3ddbdd9082f73611170d6381e355e08b235334"

// CollectorImage pins the core distribution that supplies OTLP and debug.
const CollectorImage = "otel/opentelemetry-collector:0.166.0@" + collectorDigest

var collectorSources = []string{
	CollectorImage, "ghcr.io/open-telemetry/opentelemetry-collector-releases/opentelemetry-collector@" + collectorDigest,
}

// CollectorEndpoint exposes an OTLP/HTTP receiver and its log so far.
type CollectorEndpoint struct {
	URL  string
	Logs func(context.Context) (string, error)
}

// Collector starts a Collector for t or skips where Docker cannot run Linux containers.
func Collector(t *testing.T, configPath string) CollectorEndpoint {
	t.Helper()
	RequireLinux(t)
	ep, stop, err := RunCollector(context.Background(), configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return ep
}

// RunCollector starts a Collector with the given config and returns its stop function.
func RunCollector(ctx context.Context, configPath string) (CollectorEndpoint, func(), error) {
	image, err := requireImage(ctx, collectorSources...)
	if err != nil {
		return CollectorEndpoint{}, nil, fmt.Errorf("collector image: %w", err)
	}
	ctr, err := started(ctx, func() (testcontainers.Container, error) {
		return testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
			ContainerRequest: testcontainers.ContainerRequest{
				Image:        image,
				ExposedPorts: []string{"4318/tcp"},
				Files: []testcontainers.ContainerFile{{
					HostFilePath: configPath, ContainerFilePath: "/etc/otelcol/config.yaml", FileMode: 0o644,
				}},
				WaitingFor: wait.ForLog("Everything is ready"),
			},
			Started: true,
		})
	})
	stop := func() { _ = testcontainers.TerminateContainer(ctr) }
	if err != nil {
		stop()
		return CollectorEndpoint{}, nil, fmt.Errorf("start collector: %w", err)
	}
	port, err := ctr.MappedPort(ctx, "4318/tcp")
	if err != nil {
		stop()
		return CollectorEndpoint{}, nil, fmt.Errorf("collector port: %w", err)
	}
	logs := func(ctx context.Context) (string, error) {
		r, err := ctr.Logs(ctx)
		if err != nil {
			return "", fmt.Errorf("collector logs: %w", err)
		}
		defer r.Close()
		b, err := io.ReadAll(r)
		if err != nil {
			return "", fmt.Errorf("read collector logs: %w", err)
		}
		return string(b), nil
	}
	return CollectorEndpoint{URL: "http://127.0.0.1:" + port.Port(), Logs: logs}, stop, nil
}
