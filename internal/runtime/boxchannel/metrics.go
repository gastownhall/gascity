package boxchannel

import "go.opentelemetry.io/otel/metric"

type channelMetrics struct{}

func newChannelMetrics(_ metric.Meter) (*channelMetrics, error) { return &channelMetrics{}, nil }
