package boxchannel

import (
	"context"
	"io"
	"testing"
)

func TestSupervisorRejectsMissingChild(t *testing.T) {
	if code, err := Supervise(context.Background(), nil, io.Discard, io.Discard, nil); err == nil || code == 0 {
		t.Fatalf("missing supervised child: exit=%d err=%v, want contextual failure", code, err)
	}
}
