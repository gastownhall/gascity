package boxchannel

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// channelMetrics holds the runtime-channel instruments. Every method is safe
// on a nil receiver so tests and tools without a meter pay nothing. Labels
// are low-cardinality classes only; sessions, pods and keys are never labels.
type channelMetrics struct {
	connections    metric.Int64UpDownCounter
	supersedes     metric.Int64Counter
	authFailures   metric.Int64Counter
	staleLaunch    metric.Int64Counter
	reconnects     metric.Int64Counter
	outputTooLarge metric.Int64Counter
	frames         metric.Int64Counter
	execLatency    metric.Float64Histogram
}

// newChannelMetrics registers the runtime-channel instruments on meter.
func newChannelMetrics(meter metric.Meter) (*channelMetrics, error) {
	var m channelMetrics
	var err error
	counter := func(dst *metric.Int64Counter, name, description string) {
		if err != nil {
			return
		}
		*dst, err = meter.Int64Counter(name, metric.WithDescription(description))
	}
	m.connections, err = meter.Int64UpDownCounter("gc.runtime_channel.connections",
		metric.WithDescription("Authenticated box connections currently registered."))
	counter(&m.supersedes, "gc.runtime_channel.supersedes", "Connections replaced by a newer connection for the same session.")
	counter(&m.authFailures, "gc.runtime_channel.auth_failures", "Authentication refusals, labeled by failure class only.")
	counter(&m.staleLaunch, "gc.runtime_channel.stale_launch", "Hellos refused because the launch or pod identity is stale.")
	counter(&m.reconnects, "gc.runtime_channel.reconnects", "Connections re-established after a loss.")
	counter(&m.outputTooLarge, "gc.runtime_channel.output_too_large", "Exec operations that exceeded the output cap.")
	counter(&m.frames, "gc.runtime_channel.frames", "Frames carried on authenticated connections, labeled by frame type.")
	if err != nil {
		return nil, fmt.Errorf("creating runtime-channel instruments: %w", err)
	}
	m.execLatency, err = meter.Float64Histogram("gc.runtime_channel.exec_latency",
		metric.WithDescription("Exec operation latency."), metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("creating runtime-channel instruments: %w", err)
	}
	return &m, nil
}

func (m *channelMetrics) addConnections(delta int64) {
	if m != nil {
		m.connections.Add(context.Background(), delta)
	}
}

func (m *channelMetrics) addSupersede() {
	if m != nil {
		m.supersedes.Add(context.Background(), 1)
	}
}

func (m *channelMetrics) addAuthFailure(class string) {
	if m == nil {
		return
	}
	m.authFailures.Add(context.Background(), 1, metric.WithAttributes(attribute.String("class", class)))
	if class == failureClassStale {
		m.staleLaunch.Add(context.Background(), 1)
	}
}

func (m *channelMetrics) addReconnect() {
	if m != nil {
		m.reconnects.Add(context.Background(), 1)
	}
}

func (m *channelMetrics) addOutputTooLarge() {
	if m != nil {
		m.outputTooLarge.Add(context.Background(), 1)
	}
}

func (m *channelMetrics) addFrame(kind string) {
	if m != nil {
		m.frames.Add(context.Background(), 1, metric.WithAttributes(attribute.String("type", kind)))
	}
}

func (m *channelMetrics) observeExec(seconds float64) {
	if m != nil {
		m.execLatency.Record(context.Background(), seconds)
	}
}
