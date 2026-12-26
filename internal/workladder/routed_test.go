package workladder

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// The routed kind (#8661): an on_demand named seat's self-routed work, paced
// by the ladder's own nudge machinery and acted on by nothing else — never a
// release, never a recycle — so routed work that goes untaken keeps a durable
// retry without the pool's interruption policy entering a named seat's
// conversation.

// routed is one routed work of bead b.
func routed(b string) Work { return Work{Key: key(b), Kind: KindRouted} }

// A routed entry round-trips through the cell with the codec's "routed"
// spelling.
func TestRoutedCodecRoundTrip(t *testing.T) {
	r := Record{V: 1, Gen: 3, Entries: []Entry{{
		Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Since: t0, Attempts: 2,
		Last: t0.Add(time.Minute), Next: t0.Add(7 * time.Minute),
	}}}
	got, err := DecodeLadder(EncodeLadder(r))
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if !reflect.DeepEqual(got, r) {
		t.Fatalf("round trip:\n got %+v\nwant %+v", got, r)
	}
	if !strings.Contains(EncodeLadder(r), `"kind":"routed"`) {
		t.Fatalf("cell %s: want the routed spelling", EncodeLadder(r))
	}
}

// A due routed entry below its threshold is nudged, counted on the assigned
// rung, and paced on the same backoff as any work: the seat gets the ladder's
// durable retry while its work stays untaken.
func TestRoutedBelowThresholdNudges(t *testing.T) {
	now := t0.Add(5 * time.Hour)
	o := quiet(now, 1, routed("x"))
	prev := rec(1, Entry{Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Since: t0})
	d := Decide(prev, o, p)
	wantEffects(t, d, Nudge{Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Attempt: 1})
	if e := entry(t, d, "x"); e.Attempts != 1 || e.Rung != RungAssigned || !e.Last.Equal(now) {
		t.Fatalf("entry %+v", e)
	}
	if at := p.dueAt(d.Next.Entries[0], false); !at.Equal(now.Add(DefaultBase)) {
		t.Fatalf("a counted entry is due a base later, not %v", at.Sub(now))
	}
}

// Past its threshold a routed entry raises its one routed_unanswered alert
// with the nudge it keeps pacing at, and the next pass, the entry by then
// alerted, nudges again with no second alert: one alert per entry, like a
// continuation's, and still only ever a nudge.
func TestRoutedPastThresholdAlertsOnce(t *testing.T) {
	now := t0.Add(5 * time.Hour)
	o := quiet(now, 1, routed("x"))
	prev := rec(1, Entry{
		Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Since: t0,
		Attempts: DefaultRoutedThreshold, Last: t0.Add(4 * time.Hour),
	})
	d := Decide(prev, o, p)
	wantEffects(t, d,
		Alert{Key: key("x"), Reason: AlertRoutedUnanswered},
		Nudge{Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Attempt: DefaultRoutedThreshold + 1},
	)
	e := entry(t, d, "x")
	if !e.Escalated {
		t.Fatalf("entry %+v: want the alert's mark", e)
	}
	if at := p.dueAt(e, false); !at.Equal(now.Add(DefaultCap)) {
		t.Fatalf("a past-threshold entry paces at the cap, not %v", at.Sub(now))
	}
	// Its next due pass nudges again, with no second alert.
	next := quiet(now.Add(DefaultCap), 1, routed("x"))
	d2 := Decide(d.Next, next, p)
	wantEffects(t, d2, Nudge{Key: key("x"), Kind: KindRouted, Rung: RungAssigned, Attempt: DefaultRoutedThreshold + 2})
}

// The routed kind joins the policy's threshold table: DefaultRoutedThreshold
// counted nudges pace it below the table, and every unset policy still paces
// at the default, never at zero (WL1, WL3).
func TestRoutedPolicyThreshold(t *testing.T) {
	if got := DefaultPolicy().Threshold[KindRouted][RungAssigned]; got != DefaultRoutedThreshold {
		t.Fatalf("routed threshold %d, want DefaultRoutedThreshold (%d)", got, DefaultRoutedThreshold)
	}
	if got := (Policy{}).withDefaults().Threshold[KindRouted][RungAssigned]; got != DefaultRoutedThreshold {
		t.Fatalf("withDefaults routed threshold %d", got)
	}
	if got := (Policy{Threshold: map[Kind]map[Rung]int{}}).withDefaults().threshold(KindRouted, RungAssigned); got != DefaultRoutedThreshold {
		t.Fatalf("a policy with an empty table must pace at the default, got %d", got)
	}
	last := t0.Add(time.Hour)
	below := Entry{Kind: KindRouted, Rung: RungAssigned, Since: t0, Attempts: 2, Last: last}
	if got := p.dueAt(below, false); !got.Equal(last.Add(6 * time.Minute)) {
		t.Fatalf("below threshold backoff %v, want the doubling one", got.Sub(last))
	}
	at := Entry{Kind: KindRouted, Rung: RungAssigned, Since: t0, Attempts: 3, Last: last}
	if got := p.dueAt(at, false); !got.Equal(last.Add(12 * time.Minute)) {
		t.Fatalf("at-threshold backoff %v, want the doubling one", got.Sub(last))
	}
	past := Entry{Kind: KindRouted, Rung: RungAssigned, Since: t0, Attempts: 4, Last: last}
	if got := p.dueAt(past, false); !got.Equal(last.Add(DefaultCap)) {
		t.Fatalf("past-threshold backoff %v, want the cap", got.Sub(last))
	}
}
