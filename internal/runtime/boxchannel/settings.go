package boxchannel

import (
	"errors"
	"fmt"
	"time"
)

// boxSettings are the operator-tunable box parameters delivered in the box's
// Secret. Durations are nanosecond integers. Hub-only knobs and protocol size
// limits are deliberately not here.
type boxSettings struct {
	PingInterval time.Duration `json:"ping_interval"`
	MissedPings  int           `json:"missed_pings"`
	ExecDeadline time.Duration `json:"exec_deadline"`
	CancelGrace  time.Duration `json:"cancel_grace"`
	ReconnectMin time.Duration `json:"reconnect_min"`
	ReconnectMax time.Duration `json:"reconnect_max"`
	MaxInflight  int           `json:"max_inflight"`
	OutputCap    int           `json:"output_cap"`
}

// Defaults for a value that is not positive, and ceilings for a value that is
// too large to be a resource bound.
const (
	defaultPingInterval     = 5 * time.Second
	defaultMissedPings      = 3
	defaultExecDeadline     = 30 * time.Second
	defaultCancelGrace      = 2 * time.Second
	defaultReconnectFloor   = time.Second
	defaultReconnectCeiling = 30 * time.Second
	defaultMaxInflight      = 4
	defaultOutputCap        = 512 << 10

	maxPingInterval = time.Minute
	maxMissedPings  = 10
	maxExecDeadline = time.Hour
	maxCancelGrace  = time.Minute
	maxReconnect    = 10 * time.Minute
	maxInflightCap  = 64
	maxOutputCap    = 1 << 20
)

func clampDuration(v, def, ceiling time.Duration) time.Duration {
	switch {
	case v <= 0:
		return def
	case v > ceiling:
		return ceiling
	}
	return v
}

func clampInt(v, def, ceiling int) int {
	switch {
	case v <= 0:
		return def
	case v > ceiling:
		return ceiling
	}
	return v
}

// decodeBoxSettings parses the typed settings record. Every field must be
// present and of the right type; a value outside its safe range is clamped
// to a bounded positive value, not rejected.
func decodeBoxSettings(data []byte) (boxSettings, error) {
	var raw struct {
		PingInterval *time.Duration `json:"ping_interval"`
		MissedPings  *int           `json:"missed_pings"`
		ExecDeadline *time.Duration `json:"exec_deadline"`
		CancelGrace  *time.Duration `json:"cancel_grace"`
		ReconnectMin *time.Duration `json:"reconnect_min"`
		ReconnectMax *time.Duration `json:"reconnect_max"`
		MaxInflight  *int           `json:"max_inflight"`
		OutputCap    *int           `json:"output_cap"`
	}
	if err := strictUnmarshalFields(data, &raw); err != nil {
		return boxSettings{}, fmt.Errorf("decoding box settings: %w", err)
	}
	if raw.PingInterval == nil || raw.MissedPings == nil || raw.ExecDeadline == nil || raw.CancelGrace == nil ||
		raw.ReconnectMin == nil || raw.ReconnectMax == nil || raw.MaxInflight == nil || raw.OutputCap == nil {
		return boxSettings{}, errors.New("decoding box settings: every field is required")
	}
	settings := boxSettings{
		PingInterval: clampDuration(*raw.PingInterval, defaultPingInterval, maxPingInterval),
		MissedPings:  clampInt(*raw.MissedPings, defaultMissedPings, maxMissedPings),
		ExecDeadline: clampDuration(*raw.ExecDeadline, defaultExecDeadline, maxExecDeadline),
		CancelGrace:  clampDuration(*raw.CancelGrace, defaultCancelGrace, maxCancelGrace),
		ReconnectMin: clampDuration(*raw.ReconnectMin, defaultReconnectFloor, maxReconnect),
		ReconnectMax: clampDuration(*raw.ReconnectMax, defaultReconnectCeiling, maxReconnect),
		MaxInflight:  clampInt(*raw.MaxInflight, defaultMaxInflight, maxInflightCap),
		OutputCap:    clampInt(*raw.OutputCap, defaultOutputCap, maxOutputCap),
	}
	if settings.ReconnectMax < settings.ReconnectMin {
		settings.ReconnectMax = settings.ReconnectMin
	}
	return settings, nil
}
