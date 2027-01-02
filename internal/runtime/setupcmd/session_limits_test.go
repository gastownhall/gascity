package setupcmd

import (
	"context"
	"testing"
	"time"
)

func TestSessionLimitsPinnedAcrossLaunch(t *testing.T) {
	var limits Timeouts
	initial := Options{Timeout: time.Second, FallbackDir: "dir"}
	before := limits.Pin(context.Background())
	limits.Store(time.Minute, 2*time.Minute)
	during := limits.Pin(context.Background())
	limits.Store(time.Second, 0)
	if got := limits.Options(limits.Pin(before), initial); got.Timeout != initial.Timeout || got.MaxTimeout != 0 {
		t.Fatalf("construction budget changed: %+v", got)
	}
	if got := limits.Options(limits.Pin(during), initial); got.Timeout != time.Minute || got.MaxTimeout != 2*time.Minute || got.FallbackDir != "dir" {
		t.Fatalf("nested start lost budget: %+v", got)
	}
	if got := limits.Options(limits.Pin(context.Background()), initial); got.Timeout != time.Second || got.MaxTimeout != 0 {
		t.Fatalf("next start missed reset: %+v", got)
	}
}
