package boxchannel

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
)

func TestHeartbeatDropsAtThirdMissAndPongResetsMisses(t *testing.T) {
	for _, reset := range []bool{false, true} {
		fake := &clock.Fake{Time: time.Unix(100, 0)}
		monitor := &heartbeat{clock: fake, interval: 5 * time.Second, maxMisses: 3}
		if monitor.tick() {
			t.Fatal("new connection was declared dead")
		}
		for i := 1; i <= 2; i++ {
			fake.Advance(5 * time.Second)
			if monitor.tick() {
				t.Fatalf("connection died after only %d misses", i)
			}
		}
		if reset {
			monitor.pong()
			for range 2 {
				fake.Advance(5 * time.Second)
				if monitor.tick() {
					t.Fatal("on-time pong did not reset missed-ping state")
				}
			}
		}
		fake.Advance(5 * time.Second)
		if !monitor.tick() {
			t.Fatalf("three missed ping intervals did not drop connection (pong reset=%t)", reset)
		}
	}
}

func TestHeartbeatUsesConfiguredIntervalAndMissCount(t *testing.T) {
	fake := &clock.Fake{Time: time.Unix(100, 0)}
	monitor := &heartbeat{clock: fake, interval: 2 * time.Second, maxMisses: 1}
	if monitor.tick() {
		t.Fatal("new connection was declared dead")
	}
	fake.Advance(2*time.Second - time.Nanosecond)
	if monitor.tick() {
		t.Fatal("heartbeat expired before the configured interval")
	}
	fake.Advance(time.Nanosecond)
	if !monitor.tick() {
		t.Fatal("configured one-miss limit was ignored")
	}
}

func TestReconnectJitterStaysWithinConfiguredBounds(t *testing.T) {
	const minimum, maximum = time.Second, 30 * time.Second
	var changedByRandomness bool
	for _, attempt := range []int{0, 1, 2, 10, 100} {
		low, err := reconnectDelay(attempt, minimum, maximum, func() float64 { return 0 })
		if err != nil {
			t.Fatal(err)
		}
		high, err := reconnectDelay(attempt, minimum, maximum, func() float64 { return 0.999999 })
		if err != nil {
			t.Fatal(err)
		}
		if low < minimum || low > maximum || high < minimum || high > maximum {
			t.Errorf("attempt %d: jitter %v/%v outside [%v,%v]", attempt, low, high, minimum, maximum)
		}
		changedByRandomness = changedByRandomness || low != high
	}
	if !changedByRandomness {
		t.Error("reconnect delay ignored injected randomness")
	}
}
