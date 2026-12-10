package boxchannel

import "time"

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

func decodeBoxSettings(_ []byte) (boxSettings, error) { return boxSettings{}, nil }
