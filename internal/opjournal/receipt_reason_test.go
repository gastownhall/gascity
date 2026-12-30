package opjournal

import "testing"

// A reader acts on the two reasons a typed delivery ends with, not on
// failed{other}.
func TestDeliveryReceiptFailureReasonsAreKnown(t *testing.T) {
	for _, reason := range []string{"delivery_lost", "delivery_unconfirmed"} {
		arm, got := Outcome{Arm: ArmFailed, Reason: reason}.Effective()
		if arm != ArmFailed || got != reason {
			t.Errorf("Effective() of failed{%s} = %s{%s}, want it unchanged", reason, arm, got)
		}
	}
}
