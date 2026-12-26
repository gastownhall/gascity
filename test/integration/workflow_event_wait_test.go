//go:build integration && unix

package integration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
)

const (
	beadEventScanInterval       = 250 * time.Millisecond
	beadFallbackRefreshInterval = 200 * time.Millisecond
)

func waitForBeadCondition(t *testing.T, cityDir, beadID string, timeout time.Duration, predicate func(graphBead) bool) (graphBead, error) {
	t.Helper()

	deadline := time.Now().Add(timeout)
	eventLog := filepath.Join(cityDir, ".gc", "events.jsonl")
	offset := eventLogOffset(eventLog)

	if bead, err := tryShowBeadUntil(cityDir, beadID, deadline); err == nil {
		if predicate(bead) {
			return bead, nil
		}
	} else {
		t.Logf("bd show error before waiting for %s (retrying via events): %v", beadID, err)
	}

	eventTicker := time.NewTicker(beadEventScanInterval)
	defer eventTicker.Stop()
	refreshTicker := time.NewTicker(beadFallbackRefreshInterval)
	defer refreshTicker.Stop()
	timeoutTimer := time.NewTimer(timeout)
	defer timeoutTimer.Stop()

	for {
		shouldRefresh := false
		select {
		case <-timeoutTimer.C:
			return graphBead{}, context.DeadlineExceeded
		case <-refreshTicker.C:
			shouldRefresh = true
		case <-eventTicker.C:
			matched, newOffset, err := beadEventsMentionSubject(eventLog, offset, beadID)
			if err != nil {
				t.Logf("event log read error while waiting for %s (falling back to periodic refresh): %v", beadID, err)
				continue
			}
			offset = newOffset
			shouldRefresh = matched
		}
		if !shouldRefresh {
			continue
		}

		bead, err := tryShowBeadUntil(cityDir, beadID, deadline)
		if err != nil {
			t.Logf("bd show error while waiting for %s (retrying): %v", beadID, err)
			continue
		}
		if predicate(bead) {
			return bead, nil
		}
	}
}

func waitForBeadMetadataValue(t *testing.T, cityDir, beadID, key string, timeout time.Duration) (graphBead, string, error) {
	t.Helper()

	bead, err := waitForBeadCondition(t, cityDir, beadID, timeout, func(bead graphBead) bool {
		return metaValue(bead, key) != ""
	})
	if err != nil {
		return graphBead{}, "", err
	}
	return bead, metaValue(bead, key), nil
}

func beadEventsMentionSubject(path string, offset int64, subject string) (bool, int64, error) {
	evts, newOffset, err := events.ReadFrom(path, offset)
	if err != nil {
		return false, newOffset, err
	}
	for _, evt := range evts {
		if evt.Subject != subject {
			continue
		}
		switch evt.Type {
		case events.BeadCreated, events.BeadUpdated, events.BeadClosed:
			return true, newOffset, nil
		}
	}
	return false, newOffset, nil
}

func eventLogOffset(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return info.Size()
}

// TestPromptQuerySetupTimeoutCoversProductWaits pins the setup deadline to the
// product's own wait budget (ga-dqu2v4kt): gc init and gc rig add wait up to
// config.DefaultStartReadyTimeout inside, and the rig-add reload queues behind
// the default mayor session start, so a smaller deadline fails on a loaded
// host whatever the diff. The upper bound keeps the deadline a real bound: a
// setup that truly hangs must still fail the test.
//
// It is declared in the last source file on purpose: rules_go shards tests
// round-robin in source order, so a test added earlier shifts the long tests
// after it (scripts/integration_shards_test.go).
func TestPromptQuerySetupTimeoutCoversProductWaits(t *testing.T) {
	if promptQuerySetupTimeout <= config.DefaultStartReadyTimeout {
		t.Errorf("promptQuerySetupTimeout = %s, want more than the product's own wait budget %s",
			promptQuerySetupTimeout, config.DefaultStartReadyTimeout)
	}
	if limit := 2 * config.DefaultStartReadyTimeout; promptQuerySetupTimeout > limit {
		t.Errorf("promptQuerySetupTimeout = %s, want at most %s so a real hang still fails the test",
			promptQuerySetupTimeout, limit)
	}
}
