package boxchannel

import (
	"context"
	"testing"

	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

func channelMetricsFixture(t *testing.T) (*channelMetrics, *sdkmetric.ManualReader) {
	t.Helper()
	reader := sdkmetric.NewManualReader()
	provider := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() {
		if err := provider.Shutdown(context.Background()); err != nil {
			t.Error(err)
		}
	})
	metrics, err := newChannelMetrics(provider.Meter("gascity/runtime-channel"))
	if err != nil {
		t.Fatal(err)
	}
	return metrics, reader
}

func collectedChannelMetric(t *testing.T, reader *sdkmetric.ManualReader, name string) metricdata.Metrics {
	t.Helper()
	var resource metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &resource); err != nil {
		t.Fatal(err)
	}
	for _, scope := range resource.ScopeMetrics {
		for _, metric := range scope.Metrics {
			if metric.Name == name {
				return metric
			}
		}
	}
	t.Fatalf("operation did not move required instrument %q", name)
	return metricdata.Metrics{}
}

func channelMetricValue(t *testing.T, reader *sdkmetric.ManualReader, name string) int64 {
	t.Helper()
	metric := collectedChannelMetric(t, reader, name)
	var total int64
	switch data := metric.Data.(type) {
	case metricdata.Gauge[int64]:
		for _, point := range data.DataPoints {
			total += point.Value
		}
	case metricdata.Sum[int64]:
		for _, point := range data.DataPoints {
			total += point.Value
		}
	default:
		t.Fatalf("%s has unexpected instrument type %T", name, metric.Data)
	}
	return total
}

func TestRegistryOperationsMoveConnectionsAndSupersedesMetrics(t *testing.T) {
	metrics, reader := channelMetricsFixture(t)
	registry := &connectionRegistry{metrics: metrics}
	first := &registeredConnection{session: "session-a", launchID: "00112233445566778899aabbccddeeff", close: func(_ string) {}}
	if err := registry.add(first); err != nil {
		t.Fatal(err)
	}
	if got := channelMetricValue(t, reader, "gc.runtime_channel.connections"); got != 1 {
		t.Fatalf("live connections = %d, want 1", got)
	}
	next := &registeredConnection{session: first.session, launchID: first.launchID, close: func(_ string) {}}
	if err := registry.add(next); err != nil {
		t.Fatal(err)
	}
	if got := channelMetricValue(t, reader, "gc.runtime_channel.supersedes"); got != 1 {
		t.Fatalf("supersedes = %d, want 1", got)
	}
	registry.remove(first)
	if got := channelMetricValue(t, reader, "gc.runtime_channel.connections"); got != 1 {
		t.Fatalf("stale removal changed live connection gauge: %d", got)
	}
	registry.remove(next)
	if got := channelMetricValue(t, reader, "gc.runtime_channel.connections"); got != 0 {
		t.Fatalf("connection gauge did not return to zero: %d", got)
	}
}

func TestAuthenticationFailureMovesClassOnlyAndStaleLaunchMetrics(t *testing.T) {
	metrics, reader := channelMetricsFixture(t)
	state, message, _, _, _ := authFixture(t)
	state.metrics = metrics
	message.PodUID = "stale-uid"
	if _, err := state.acceptHello(context.Background(), message); err == nil {
		t.Fatal("stale pod was accepted")
	}
	for _, name := range []string{"gc.runtime_channel.auth_failures", "gc.runtime_channel.stale_launch"} {
		if got := channelMetricValue(t, reader, name); got != 1 {
			t.Errorf("%s = %d, want 1", name, got)
		}
	}
	metric := collectedChannelMetric(t, reader, "gc.runtime_channel.auth_failures")
	data, ok := metric.Data.(metricdata.Sum[int64])
	if !ok || len(data.DataPoints) != 1 {
		t.Fatalf("authentication failures have unexpected data: %T", metric.Data)
	}
	attributes := data.DataPoints[0].Attributes.ToSlice()
	if len(attributes) != 1 || attributes[0].Value.AsString() != "stale_launch" {
		t.Fatalf("authentication labels = %v, want only the failure class", attributes)
	}
}

func TestReconnectOperationMovesReconnectCounter(t *testing.T) {
	metrics, reader := channelMetricsFixture(t)
	dispatcher := &dispatcher{metrics: metrics, maxInflight: 1, send: func(_ controlFrame) error { return nil }}
	dispatcher.disconnected()
	dispatcher.connected(func(_ controlFrame) error { return nil })
	if got := channelMetricValue(t, reader, "gc.runtime_channel.reconnects"); got != 1 {
		t.Fatalf("reconnect count = %d, want 1", got)
	}
}

func TestExecOperationMovesLatencyAndOutputTooLargeMetrics(t *testing.T) {
	metrics, reader := channelMetricsFixture(t)
	box := &boxDispatcher{metrics: metrics, maxInflight: 1, run: func(_ context.Context, _ execArgs) (execResult, error) {
		return execResult{}, errOutputTooLarge
	}}
	if _, err := box.handle(context.Background(), request{ID: 1, Op: "exec", Args: execArgs{Argv: []string{"overflow"}}}); err == nil {
		t.Fatal("overflow did not produce an operation error")
	}
	if got := channelMetricValue(t, reader, "gc.runtime_channel.output_too_large"); got != 1 {
		t.Fatalf("output_too_large count = %d, want 1", got)
	}
	metric := collectedChannelMetric(t, reader, "gc.runtime_channel.exec_latency")
	data, ok := metric.Data.(metricdata.Histogram[float64])
	if !ok || len(data.DataPoints) != 1 || data.DataPoints[0].Count != 1 {
		t.Fatalf("exec latency histogram did not observe the operation: %T %+v", metric.Data, metric.Data)
	}
}
