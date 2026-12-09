package telemetry

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/semconv/v1.45.0/containerconv"
	"go.opentelemetry.io/otel/semconv/v1.45.0/goconv"
	"go.opentelemetry.io/otel/semconv/v1.45.0/processconv"

	"github.com/weaveplatform/spaceweave/internal/platform/resources"
)

// RegisterRuntime observes the server's memory, CPU and tasks on collection.
func RegisterRuntime(mp metric.MeterProvider, read func(time.Time) resources.Reading, clock func() time.Time) error {
	meter := mp.Meter("github.com/weaveplatform/spaceweave/internal/platform/telemetry")

	// The semantic convention constructors put their descriptions last,
	// overriding the plain descriptions we pass to the meter.
	inUse, inUseErr := meter.Int64ObservableUpDownCounter(
		processconv.MemoryUsageObservable{}.Name(),
		metric.WithUnit(processconv.MemoryUsageObservable{}.Unit()),
		metric.WithDescription("Bytes of the server's memory held in RAM now."),
	)
	memory, memoryErr := meter.Int64ObservableUpDownCounter(
		goconv.MemoryUsed{}.Name(),
		metric.WithUnit(goconv.MemoryUsed{}.Unit()),
		metric.WithDescription("Bytes the server has taken from the system and not handed back."),
	)
	cleanups, cleanupsErr := meter.Int64ObservableCounter(
		goconv.MemoryGCCyclesObservable{}.Name(),
		metric.WithUnit(goconv.MemoryGCCyclesObservable{}.Unit()),
		metric.WithDescription("Memory clean-ups since the server started."),
	)
	tasks, tasksErr := meter.Int64ObservableUpDownCounter(
		goconv.GoroutineCount{}.Name(),
		metric.WithUnit(goconv.GoroutineCount{}.Unit()),
		metric.WithDescription("Pieces of work the server is running at once."),
	)
	cores, coresErr := meter.Int64ObservableUpDownCounter(
		goconv.ProcessorLimit{}.Name(),
		metric.WithUnit(goconv.ProcessorLimit{}.Unit()),
		metric.WithDescription("Cores the server may use at once."),
	)
	cpu, cpuErr := meter.Float64ObservableCounter(
		processconv.CPUTime{}.Name(),
		metric.WithUnit(processconv.CPUTime{}.Unit()),
		metric.WithDescription("Seconds of CPU the server has used: its own work (user) and work the system did for it (system)."),
	)
	container, containerErr := meter.Int64ObservableUpDownCounter(
		containerconv.MemoryWorkingSetObservable{}.Name(),
		metric.WithUnit(containerconv.MemoryWorkingSetObservable{}.Unit()),
		metric.WithDescription("Bytes the server's container is using, leaving out file cache the system can take back."),
	)
	if err := errors.Join(inUseErr, memoryErr, cleanupsErr, tasksErr, coresErr, cpuErr, containerErr); err != nil {
		return fmt.Errorf("create runtime instruments: %w", err)
	}

	cpuUser := metric.WithAttributes(processconv.CPUTime{}.AttrCPUMode(processconv.CPUModeUser))
	cpuSystem := metric.WithAttributes(processconv.CPUTime{}.AttrCPUMode(processconv.CPUModeSystem))
	_, err := meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		r := read(clock())
		if r.InUse != nil {
			o.ObserveInt64(inUse, *r.InUse)
		}
		o.ObserveInt64(memory, r.FromSystem-r.Released)
		o.ObserveInt64(cleanups, r.CleanupRuns)
		o.ObserveInt64(tasks, int64(r.Tasks))
		o.ObserveInt64(cores, int64(r.Cores))
		if r.CPUTime != nil {
			o.ObserveFloat64(cpu, r.CPUTime.User.Seconds(), cpuUser)
			o.ObserveFloat64(cpu, r.CPUTime.System.Seconds(), cpuSystem)
		}
		if r.Container != nil {
			o.ObserveInt64(container, r.Container.Used)
		}
		return nil
	}, inUse, memory, cleanups, tasks, cores, cpu, container)
	if err != nil {
		return fmt.Errorf("register runtime callback: %w", err)
	}
	return nil
}
