package telemetry

import (
	"context"
	"errors"
	"regexp"
	"testing"
	"time"

	"go.opentelemetry.io/otel/metric"
	metricnoop "go.opentelemetry.io/otel/metric/noop"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/weaveplatform/spaceweave/internal/platform/resources"
)

func fixedRuntimeReading() resources.Reading {
	inUse := int64(158334976)
	return resources.Reading{
		InUse:       &inUse,
		FromSystem:  61000000,
		Released:    1000000,
		CleanupRuns: 212,
		Tasks:       41,
		Cores:       10,
		CPUTime:     &resources.CPUTime{User: 1500 * time.Millisecond, System: 500 * time.Millisecond},
		Container:   &resources.Container{Used: 158056960},
	}
}

func runtimeReader(t *testing.T, read func(time.Time) resources.Reading, clock func() time.Time) *sdkmetric.ManualReader {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := mp.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	if err := RegisterRuntime(mp, read, clock); err != nil {
		t.Fatal(err)
	}
	return reader
}

func collectRuntime(t *testing.T, reader *sdkmetric.ManualReader) []metricdata.Metrics {
	t.Helper()
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(t.Context(), &rm); err != nil {
		t.Fatal(err)
	}
	if len(rm.ScopeMetrics) != 1 || rm.ScopeMetrics[0].Scope.Name != "github.com/weaveplatform/spaceweave/internal/platform/telemetry" {
		t.Fatalf("runtime scopes = %+v, want only the telemetry scope", rm.ScopeMetrics)
	}
	return rm.ScopeMetrics[0].Metrics
}

func TestUnitRuntimeMetrics(t *testing.T) {
	clearOTELEnv(t)
	reader := runtimeReader(t, func(time.Time) resources.Reading { return fixedRuntimeReading() }, time.Now)
	got := collectRuntime(t, reader)
	want := map[string]struct {
		unit    string
		value   int64
		counter bool
	}{
		"process.memory.usage":         {unit: "By", value: 158334976},
		"go.memory.used":               {unit: "By", value: 60000000},
		"go.memory.gc.cycles":          {unit: "{gc_cycle}", value: 212, counter: true},
		"go.goroutine.count":           {unit: "{goroutine}", value: 41},
		"go.processor.limit":           {unit: "{thread}", value: 10},
		"container.memory.working_set": {unit: "By", value: 158056960},
	}

	if len(got) != len(want)+1 {
		t.Fatalf("collected %d runtime metrics, want 7", len(got))
	}
	sawCPU := false
	for _, m := range got {
		if m.Name == "process.cpu.time" {
			if sawCPU {
				t.Fatal("collected process.cpu.time twice")
			}
			sawCPU = true
			checkRuntimeCPUTime(t, m)
			continue
		}
		expected, ok := want[m.Name]
		if !ok {
			t.Fatalf("unexpected or duplicate metric %q", m.Name)
		}
		delete(want, m.Name)
		sum, ok := m.Data.(metricdata.Sum[int64])
		if !ok || m.Unit != expected.unit || sum.IsMonotonic != expected.counter ||
			len(sum.DataPoints) != 1 || sum.DataPoints[0].Value != expected.value {
			t.Errorf("%s has unit %q and data %+v, want unit %q and a single int64 sum of %d (monotonic: %v)",
				m.Name, m.Unit, m.Data, expected.unit, expected.value, expected.counter)
		}
	}
	if !sawCPU || len(want) != 0 {
		t.Fatalf("collected CPU time: %v, missing integer metrics: %v", sawCPU, want)
	}
}

func checkRuntimeCPUTime(t *testing.T, m metricdata.Metrics) {
	t.Helper()
	sum, ok := m.Data.(metricdata.Sum[float64])
	if !ok || m.Unit != "s" || !sum.IsMonotonic || len(sum.DataPoints) != 2 {
		t.Fatalf("%s has unit %q and data %+v, want seconds and two monotonic float64 sum points", m.Name, m.Unit, m.Data)
	}
	want := map[string]float64{"user": 1.5, "system": 0.5}
	for _, point := range sum.DataPoints {
		attr, hasMode := point.Attributes.Value("cpu.mode")
		mode := attr.AsString()
		expected, found := want[mode]
		if !hasMode || !found || point.Attributes.Len() != 1 || point.Value != expected {
			t.Fatalf("unexpected CPU time point with attributes %v and value %v", point.Attributes.ToSlice(), point.Value)
		}
		delete(want, mode)
	}
}

func TestUnitRuntimeMetricsSkipMissingFigures(t *testing.T) {
	clearOTELEnv(t)
	reading := fixedRuntimeReading()
	reading.InUse = nil
	reading.CPUTime = nil
	reading.Container = nil
	reader := runtimeReader(t, func(time.Time) resources.Reading { return reading }, time.Now)
	got := collectRuntime(t, reader)
	want := map[string]bool{
		"go.memory.used":      true,
		"go.memory.gc.cycles": true,
		"go.goroutine.count":  true,
		"go.processor.limit":  true,
	}
	if len(got) != len(want) {
		t.Fatalf("collected %d runtime metrics, want %d", len(got), len(want))
	}
	for _, m := range got {
		if !want[m.Name] {
			t.Errorf("unexpected or duplicate metric %q", m.Name)
		}
		delete(want, m.Name)
	}
}

func TestUnitRuntimeMetricsReadOncePerCollection(t *testing.T) {
	clearOTELEnv(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	var calls int
	read := func(at time.Time) resources.Reading {
		calls++
		if !at.Equal(now) {
			t.Errorf("read at %s, want %s", at, now)
		}
		return fixedRuntimeReading()
	}

	if err := RegisterRuntime(metricnoop.NewMeterProvider(), read, clock); err != nil {
		t.Fatal(err)
	}
	reader := runtimeReader(t, read, clock)
	if calls != 0 {
		t.Fatalf("read called %d times before collection, want 0", calls)
	}
	for want := 1; want <= 2; want++ {
		collectRuntime(t, reader)
		if calls != want {
			t.Fatalf("read called %d times after %d collections, want %d", calls, want, want)
		}
	}
}

func TestUnitRuntimeMetricDescriptionsArePlain(t *testing.T) {
	clearOTELEnv(t)
	reader := runtimeReader(t, func(time.Time) resources.Reading { return fixedRuntimeReading() }, time.Now)
	got := collectRuntime(t, reader)
	if len(got) != 7 {
		t.Fatalf("collected %d runtime metrics, want 7", len(got))
	}
	jargon := regexp.MustCompile(`(?i)\b(rss|gc|goroutines?)\b`)
	for _, m := range got {
		if m.Description == "" || jargon.MatchString(m.Description) {
			t.Errorf("%s description = %q, want a description in plain words", m.Name, m.Description)
		}
	}
}

var errRuntimeInstrument = errors.New("test instrument creation failure")

type runtimeErrorProvider struct{ metricnoop.MeterProvider }

func (runtimeErrorProvider) Meter(string, ...metric.MeterOption) metric.Meter {
	return runtimeErrorMeter{}
}

type runtimeErrorMeter struct{ metricnoop.Meter }

func (runtimeErrorMeter) Int64ObservableUpDownCounter(
	string,
	...metric.Int64ObservableUpDownCounterOption,
) (metric.Int64ObservableUpDownCounter, error) {
	return nil, errRuntimeInstrument
}

func TestUnitRegisterRuntimeReportsMeterErrors(t *testing.T) {
	clearOTELEnv(t)
	err := RegisterRuntime(runtimeErrorProvider{}, func(time.Time) resources.Reading { return fixedRuntimeReading() }, time.Now)
	if !errors.Is(err, errRuntimeInstrument) {
		t.Fatalf("RegisterRuntime error = %v, want %v", err, errRuntimeInstrument)
	}
}
