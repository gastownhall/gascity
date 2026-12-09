package doctor

import (
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// latestDeclaration builds the orderDeclaration classifyOrderOutcome takes for
// an order whose newest outcome event is an order.skipped with message.
func latestDeclaration(message string) orderDeclaration {
	return orderDeclaration{present: true, message: message}
}

func TestClassifyOrderOutcomeExposesLatestSkipDeclaration(t *testing.T) {
	order := orders.Order{Name: "jsonl-export"}

	status, detail := classifyOrderOutcome(order, 0, 3, "", true, 0,
		latestDeclaration("partial: some scopes or steps did not run; not run: city (export failed)"))

	if status != StatusWarning {
		t.Fatalf("status = %v, want StatusWarning — a declared skip is not success", status)
	}
	if !strings.Contains(detail, `"partial: some scopes or steps did not run; not run: city (export failed)"`) {
		t.Fatalf("detail = %q, want it to quote the declaration verbatim", detail)
	}
	if strings.Contains(detail, "last run succeeded") {
		t.Fatalf("detail = %q, must not claim success while a declaration is present", detail)
	}
}

func TestClassifyOrderOutcomeLatestSkipWithoutMessageNeverClaimsSuccess(t *testing.T) {
	order := orders.Order{Name: "some-order"}

	status, detail := classifyOrderOutcome(order, 0, 3, "", true, 0, latestDeclaration(""))

	if status != StatusWarning {
		t.Fatalf("status = %v, want StatusWarning — presence, not message text, makes the declaration", status)
	}
	if strings.Contains(detail, "last run succeeded") {
		t.Fatalf("detail = %q, an empty declaration must never read as success", detail)
	}
	if !strings.Contains(detail, "no declaration message recorded") {
		t.Fatalf("detail = %q, want it to say the declaration message is missing", detail)
	}
}

// TestConsecutiveOrderFailuresSkipEndsFailureStreak pins the design's
// skip semantics: the skip following a completion ends a failure streak the
// same way the completion already did, and never counts as a failure itself.
func TestConsecutiveOrderFailuresSkipEndsFailureStreak(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	outcomes := []events.Event{
		outcomeEvent(1, "jsonl-export", events.OrderFailed, base, "exit status 1"),
		outcomeEvent(2, "jsonl-export", events.OrderFailed, base.Add(15*time.Minute), "exit status 1"),
		outcomeEvent(3, "jsonl-export", events.OrderCompleted, base.Add(30*time.Minute), ""),
		outcomeEvent(4, "jsonl-export", events.OrderSkipped, base.Add(30*time.Minute), "partial: not run: city"),
	}

	streak, _, sawOutcome, _ := consecutiveOrderFailures(outcomes, "jsonl-export", nil, 10*time.Minute)

	if streak != 0 {
		t.Fatalf("streak = %d, want 0 — a skip is a non-failure boundary, not a failure", streak)
	}
	if !sawOutcome {
		t.Fatal("sawOutcome = false, want true — a skip is an outcome")
	}
}

func TestOrderOutcomeHealthyNewerCompletionSupersedesSkipDeclaration(t *testing.T) {
	base := time.Now().UTC()
	cityPath, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrder(t, cityPath, "jsonl-export", "cooldown", "15m")

	scoped := "jsonl-export"
	writeOrderFiringTestEvents(t, cityPath,
		events.Event{Type: events.OrderCompleted, Ts: base.Add(-45 * time.Minute), Subject: scoped},
		events.Event{Type: events.OrderSkipped, Ts: base.Add(-30 * time.Minute), Subject: scoped, Message: "partial: not run: city"},
		events.Event{Type: events.OrderCompleted, Ts: base.Add(-15 * time.Minute), Subject: scoped},
	)

	result := NewOrderOutcomeHealthyCheck(cfg, cityPath).Run(&CheckContext{CityPath: cityPath})

	if result.Status != StatusOK {
		t.Fatalf("status = %v, want StatusOK — a newer completion supersedes the older declaration; msg=%q details=%v", result.Status, result.Message, result.Details)
	}
	joined := strings.Join(result.Details, "\n")
	if !strings.Contains(joined, "last run succeeded") {
		t.Fatalf("details = %v, want the clean-history success detail", result.Details)
	}
	if strings.Contains(joined, "partial: not run: city") {
		t.Fatalf("details = %v, an older declaration must not outlive a newer completion", result.Details)
	}
}

func TestOrderOutcomeHealthyGraceFailureAfterSkipRetainsGraceDiagnostic(t *testing.T) {
	start := time.Now().UTC()
	cityPath, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrder(t, cityPath, "jsonl-export", "cooldown", "15m")

	scoped := "jsonl-export"
	writeOrderFiringTestEvents(t, cityPath,
		events.Event{Type: events.ControllerStarted, Ts: start, Subject: "controller"},
		events.Event{Type: events.OrderCompleted, Ts: start.Add(-time.Hour), Subject: scoped},
		events.Event{Type: events.OrderSkipped, Ts: start.Add(-30 * time.Minute), Subject: scoped, Message: "partial: not run: city"},
		events.Event{Type: events.OrderFailed, Ts: start.Add(2 * time.Minute), Subject: scoped, Message: "exit status 1"},
	)

	result := NewOrderOutcomeHealthyCheck(cfg, cityPath).Run(&CheckContext{CityPath: cityPath})

	joined := strings.Join(result.Details, "\n")
	if !strings.Contains(joined, "controller-start grace window") {
		t.Fatalf("details = %v, want the grace diagnostic — a newer grace-suppressed failure retains it", result.Details)
	}
	if strings.Contains(joined, "partial: not run: city") {
		t.Fatalf("details = %v, the older declaration is superseded by the newer failure", result.Details)
	}
}

func TestOrderOutcomeHealthyDeclaredOutcomeAggregateMessage(t *testing.T) {
	now := time.Now().UTC()
	cityPath, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrder(t, cityPath, "jsonl-export", "cooldown", "15m")

	scoped := "jsonl-export"
	writeOrderFiringTestEvents(t, cityPath,
		events.Event{Type: events.OrderCompleted, Ts: now.Add(-30 * time.Minute), Subject: scoped},
		events.Event{
			Type: events.OrderSkipped, Ts: now.Add(-30 * time.Minute), Subject: scoped,
			Message: "partial: some scopes or steps did not run; not run: city (export failed)",
		},
	)

	result := NewOrderOutcomeHealthyCheck(cfg, cityPath).Run(&CheckContext{CityPath: cityPath})

	if result.Status != StatusWarning {
		t.Fatalf("status = %v, want StatusWarning; msg=%q details=%v", result.Status, result.Message, result.Details)
	}
	if result.Message != "no repeated scheduled-order execution failures; declared outcomes present" {
		t.Fatalf("message = %q, want the neutral declared-outcomes aggregate", result.Message)
	}
	// Skips are not failures: no failure hint belongs on a declared-only result.
	if result.FixHint != "" {
		t.Fatalf("FixHint = %q, want none — hints ride the real-failure aggregate only", result.FixHint)
	}
}
