package tmux

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

func TestStartupDiagnosticDeliveryClassification(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cause error
		want  string
	}{
		{"busy", runtime.ErrSessionBusy, "not-delivered"},
		{"held", errNudgeSubmitHeld, "not-delivered"},
		{"blocked", errStartupNudgeBlocked, "not-delivered"},
		{"unobserved", ErrNudgeSubmitDeliveredUnobserved, "delivered"},
		{"unconfirmed", ErrNudgeSubmitUnconfirmed, "delivered"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ops := &tmuxStartOps{runtimeDir: t.TempDir()}
			path := ops.recordUnconfirmedNudge("worker", "prompt", fmt.Errorf("wrapped: %w", tc.cause))
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(b), "\ndelivery: "+tc.want+"\n") {
				t.Fatalf("diagnostic = %q, want delivery %q", b, tc.want)
			}
		})
	}
}
