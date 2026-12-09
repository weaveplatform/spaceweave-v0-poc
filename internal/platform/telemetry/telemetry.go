package telemetry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.45.0"
	"go.opentelemetry.io/otel/trace"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
)

// ShutdownTimeout bounds the final flush. Exporters retry for up to a minute,
// but an unavailable Collector must not hold the server open that long.
const ShutdownTimeout = 5 * time.Second

// Options identifies the service and its Collector. An empty Endpoint defers
// to the standard exporter variables. A nil Getenv selects none of them.
type Options struct {
	Endpoint         string
	Getenv           func(string) (string, bool)
	Service, Version string
	Log              *slog.Logger
}

// Telemetry owns the providers and exporters created for one server.
type Telemetry struct {
	meters    metric.MeterProvider
	tracers   trace.TracerProvider
	enabled   bool
	shutdowns []func(context.Context) error
}

func (o Options) source(signalKey string) string {
	if o.Endpoint != "" {
		return o.Endpoint
	}
	if o.Getenv != nil {
		for _, key := range []string{signalKey, "OTEL_EXPORTER_OTLP_ENDPOINT"} {
			if v, ok := o.Getenv(key); ok && v != "" {
				return key
			}
		}
	}
	return "off"
}

// Start constructs the providers selected by the configured endpoints.
func Start(ctx context.Context, o Options) (*Telemetry, error) {
	t := &Telemetry{meters: metricnoop.NewMeterProvider(), tracers: tracenoop.NewTracerProvider()}
	m, s := o.source("OTEL_EXPORTER_OTLP_METRICS_ENDPOINT"), o.source("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
	log := o.Log
	if log == nil {
		log = slog.Default()
	}
	if m == "off" && s == "off" {
		log.Info("telemetry off")
		return t, nil
	}
	res := resource.NewWithAttributes(semconv.SchemaURL, semconv.ServiceName(o.Service), semconv.ServiceVersion(o.Version))
	var base *url.URL
	if o.Endpoint != "" {
		var err error
		base, err = url.Parse(o.Endpoint)
		if err != nil {
			return nil, fmt.Errorf("telemetry endpoint: %w", err)
		}
	}
	if m != "off" {
		var opts []otlpmetrichttp.Option
		if base != nil {
			opts = append(opts, otlpmetrichttp.WithEndpointURL(base.JoinPath("v1", "metrics").String()))
		}
		exp, err := otlpmetrichttp.New(ctx, opts...)
		if err != nil {
			return nil, fmt.Errorf("start metrics exporter: %w", err)
		}
		mp := sdkmetric.NewMeterProvider(sdkmetric.WithResource(res), sdkmetric.WithReader(sdkmetric.NewPeriodicReader(exp)))
		t.meters = mp
		t.shutdowns = append(t.shutdowns, mp.Shutdown)
	}
	if s != "off" {
		var opts []otlptracehttp.Option
		if base != nil {
			opts = append(opts, otlptracehttp.WithEndpointURL(base.JoinPath("v1", "traces").String()))
		}
		exp, err := otlptracehttp.New(ctx, opts...)
		if err != nil {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
			defer cancel()
			return nil, errors.Join(fmt.Errorf("start traces exporter: %w", err), t.Shutdown(stop))
		}
		tp := sdktrace.NewTracerProvider(sdktrace.WithResource(res), sdktrace.WithBatcher(exp))
		t.tracers = tp
		t.shutdowns = append(t.shutdowns, tp.Shutdown)
	}
	t.enabled = true
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) { log.Warn("telemetry export failed", "err", err) }))
	log.Info("telemetry export", "metrics", m, "traces", s)
	return t, nil
}

// MeterProvider returns the server's meter provider.
func (t *Telemetry) MeterProvider() metric.MeterProvider { return t.meters }

// TracerProvider returns the server's tracer provider.
func (t *Telemetry) TracerProvider() trace.TracerProvider { return t.tracers }

// Enabled reports whether either signal exports.
func (t *Telemetry) Enabled() bool { return t.enabled }

// Shutdown flushes and closes each enabled provider within ctx's deadline.
func (t *Telemetry) Shutdown(ctx context.Context) error {
	var err error
	for _, shutdown := range t.shutdowns {
		err = errors.Join(err, shutdown(ctx))
	}
	return err
}
