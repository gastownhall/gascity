package boxchannel

import (
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

type preAuthBudget struct {
	clock          clock.Clock
	deadline       time.Duration
	helloCap       int
	maxConnections int
}

func (*preAuthBudget) admit() (uint64, error)           { return 0, nil }
func (*preAuthBudget) release(_ uint64)                 {}
func (*preAuthBudget) checkHello(_ uint64, _ int) error { return nil }
